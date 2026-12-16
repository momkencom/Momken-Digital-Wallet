package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/currencypolicies"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/fees"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/kyc"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/limits"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/partners"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/paylinks"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/phoneverification"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/platform/apidocs"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/platform/config"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/platform/httpserver"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/platform/ratelimit"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/purchases"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/reconciliation"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/settlements"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/statements"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/syntheticfunding"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/transfers"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/wallets"
)

type securityAlertSender interface {
	SendSecurityAlert(context.Context, string, string, string) (string, error)
}
type walletNewDeviceNotifier struct{ sender securityAlertSender }

func (n walletNewDeviceNotifier) NotifyNewDevice(ctx context.Context, user auth.User, metadata auth.SessionMetadata, sessionID string) error {
	if n.sender == nil || user.PhoneE164 == "" {
		return errors.New("security alert recipient is unavailable")
	}
	phone := strings.TrimPrefix(user.PhoneE164, "+")
	device := strings.TrimSpace(metadata.UserAgent)
	if device == "" {
		device = "جهاز غير معروف"
	}
	if len(device) > 300 {
		device = device[:300]
	}
	ip := metadata.IPAddress
	if ip == "" {
		ip = "غير متاح"
	}
	message := "تنبيه أمني من محفظة ممكن\nتم تسجيل الدخول إلى حسابك من جهاز جديد.\nالجهاز: " + device + "\nعنوان الشبكة: " + ip + "\nإذا لم تكن أنت، افتح التطبيق وأنهِ الجلسات الأخرى فوراً أو تواصل مع الدعم."
	_, err := n.sender.SendSecurityAlert(ctx, phone, message, sessionID)
	if err != nil {
		log.Printf("new-device security notification failed for user %s: %v", user.ID, err)
	}
	return err
}
func registerAdminReconciliationReadRoutes(mux *http.ServeMux, authService *auth.Service, db *pgxpool.Pool) {
	scheduleStore := reconciliation.NewPostgresScheduleStore(db)
	alertStore := reconciliation.NewPostgresAlertStore(db)
	notificationStore := reconciliation.NewPostgresNotificationStore(db)
	runStore := reconciliation.NewPostgresRunStore(db)
	// Database-backed admin read endpoints remain available when Blnk transfer
	// integration is not configured. Preview/run creation stay unavailable then.
	runs := reconciliation.NewRunService(nil, runStore)
	mux.Handle("/v1/admin/reconciliation/", reconciliation.NewHandlerWithNotificationsAndAuthorization(
		authService, nil, runs, scheduleStore, alertStore, notificationStore, wallets.NewPostgresProvisioningStore(db),
	))
}

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	log.Printf("Momken WhatsApp OTP provider configured=%t", cfg.WAMomkenAPIKey != "" && len(cfg.PhoneOTPHashSecret) >= 32)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := pgxpool.New(ctx, cfg.AppDatabaseURL)
	if err != nil {
		log.Fatalf("connect application database: %v", err)
	}
	defer db.Close()
	var purchaseRefundSchemaReady bool
	if err := db.QueryRow(ctx, "SELECT to_regclass('wallet_purchase_refunds') IS NOT NULL AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_purchase_refunds') AND tgname='wallet_purchase_refunds_immutable_trigger' AND NOT tgisinternal) AND position('NEW.fee_amount' IN pg_get_functiondef('prevent_wallet_purchase_refund_financial_mutation()'::regprocedure)) > 0 AND (SELECT count(*)=4 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='wallet_purchase_refunds' AND column_name IN ('fee_amount','merchant_net_amount','fee_policy_version','fee_balance_id'))").Scan(&purchaseRefundSchemaReady); err != nil {
		log.Fatalf("validate purchase refund schema (apply migrations 0035 and 0037): %v", err)
	}
	if !purchaseRefundSchemaReady {
		log.Fatalf("purchase refund and statement history require migrations 0035 and 0037")
	}
	var merchantFeePolicySchemaReady bool
	if err := db.QueryRow(ctx, "SELECT to_regclass('wallet_merchant_fee_policies') IS NOT NULL AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_fee_policies') AND tgname='wallet_merchant_fee_policy_immutable_trigger' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_purchases') AND tgname='wallet_purchase_fee_allocation_immutable_trigger' AND NOT tgisinternal) AND (SELECT count(*)=4 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='wallet_purchases' AND column_name IN ('fee_amount','merchant_net_amount','fee_policy_version','fee_balance_id'))").Scan(&merchantFeePolicySchemaReady); err != nil {
		log.Fatalf("validate merchant fee policy schema (apply migration 0036): %v", err)
	}
	if !merchantFeePolicySchemaReady {
		log.Fatalf("merchant fee policy module requires migration 0036")
	}
	var transactionLimitSchemaReady bool
	if err := db.QueryRow(ctx, "SELECT to_regclass('wallet_transaction_limit_policies') IS NOT NULL AND to_regclass('wallet_transaction_limit_reservations') IS NOT NULL AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_transaction_limit_policies') AND tgname='wallet_transaction_limit_policy_immutable_trigger' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_transaction_limit_reservations') AND tgname='wallet_transaction_limit_reservation_immutable_trigger' AND NOT tgisinternal)").Scan(&transactionLimitSchemaReady); err != nil {
		log.Fatalf("validate transaction limit schema (apply migration 0039): %v", err)
	}
	if !transactionLimitSchemaReady {
		log.Fatalf("transaction velocity controls require migration 0039")
	}
	var merchantSettlementSchemaReady bool
	if err := db.QueryRow(ctx, "SELECT to_regclass('wallet_merchant_settlement_batches') IS NOT NULL AND to_regclass('wallet_merchant_settlement_items') IS NOT NULL AND to_regclass('wallet_merchant_settlement_reconciliation_runs') IS NOT NULL AND to_regclass('wallet_merchant_settlement_reconciliation_items') IS NOT NULL AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_batches') AND tgname='wallet_merchant_settlement_batch_guard_trigger' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_items') AND tgname='wallet_merchant_settlement_item_guard_trigger' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_batches') AND tgname='wallet_merchant_settlement_batch_totals_batch_trigger' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_items') AND tgname='wallet_merchant_settlement_batch_totals_item_trigger' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_reconciliation_runs') AND tgname='wallet_msr_runs_immutable' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_reconciliation_items') AND tgname='wallet_msr_items_immutable' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_reconciliation_runs') AND tgname='wallet_msr_run_guard' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_reconciliation_items') AND tgname='wallet_msr_item_guard' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_reconciliation_runs') AND tgname='wallet_msr_run_complete' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_reconciliation_items') AND tgname='wallet_msr_items_complete' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_reconciliation_runs') AND tgname='wallet_msr_runs_no_truncate' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_settlement_reconciliation_items') AND tgname='wallet_msr_items_no_truncate' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM wallet_permissions WHERE permission_key='admin.merchant_settlements.reconcile') AND EXISTS (SELECT 1 FROM wallet_role_permissions WHERE role_key='admin' AND permission_key='admin.merchant_settlements.reconcile') AND to_regclass('wallet_merchant_payout_beneficiaries') IS NOT NULL AND to_regclass('wallet_merchant_payouts') IS NOT NULL AND to_regclass('wallet_merchant_payout_events') IS NOT NULL AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_payouts') AND tgname='wallet_payout_guard' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_payout_events') AND tgname='wallet_payout_events_immutable' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_payout_events') AND tgname='wallet_payout_events_no_truncate' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM wallet_permissions WHERE permission_key='admin.merchant_payouts.approve') AND EXISTS (SELECT 1 FROM wallet_role_permissions WHERE role_key='admin' AND permission_key='admin.merchant_payouts.approve') AND to_regclass('wallet_merchant_beneficiary_events') IS NOT NULL AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_payout_beneficiaries') AND tgname='wallet_beneficiary_guard' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_beneficiary_events') AND tgname='wallet_beneficiary_events_immutable' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_merchant_beneficiary_events') AND tgname='wallet_beneficiary_events_no_truncate' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM wallet_role_permissions WHERE role_key='admin' AND permission_key='admin.merchant_beneficiaries.verify') AND EXISTS (SELECT 1 FROM wallet_role_permissions WHERE role_key='admin' AND permission_key='admin.merchant_beneficiaries.read') AND EXISTS (SELECT 1 FROM wallet_role_permissions WHERE role_key='admin' AND permission_key='admin.merchant_beneficiaries.manage')").Scan(&merchantSettlementSchemaReady); err != nil {
		log.Fatalf("validate merchant settlement schema (apply migrations 0038, 0041, 0042, and 0043): %v", err)
	}
	if !merchantSettlementSchemaReady {
		log.Fatalf("merchant settlement, reconciliation, and payout modules require migrations 0038, 0041, 0042, and 0043")
	}
	var kycSchemaReady bool
	if err := db.QueryRow(ctx, "SELECT to_regclass('wallet_kyc_cases') IS NOT NULL AND to_regclass('wallet_kyc_reviews') IS NOT NULL AND to_regclass('wallet_phone_pre_auth_challenges') IS NOT NULL AND to_regclass('wallet_onboarding_continuations') IS NOT NULL AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_kyc_cases') AND tgname='wallet_kyc_case_guard_trigger' AND NOT tgisinternal) AND EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=to_regclass('wallet_kyc_reviews') AND tgname='wallet_kyc_review_immutable_trigger' AND NOT tgisinternal) AND position('momken.onboarding_continuation_id' IN pg_get_functiondef('protect_wallet_kyc_case()'::regprocedure))>0 AND EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='wallet_users'::regclass AND conname='wallet_users_status_check' AND position('pending_activation' IN pg_get_constraintdef(oid))>0)").Scan(&kycSchemaReady); err != nil {
		log.Fatalf("validate KYC and phone onboarding schema (apply migrations 0040, 0046, 0047, 0048, and 0049): %v", err)
	}
	if !kycSchemaReady {
		log.Fatalf("KYC phone onboarding and gated activation require migrations 0040, 0046, 0047, 0048, and 0049")
	}
	cache := redis.NewClient(&redis.Options{Addr: cfg.RedisAddress, Password: cfg.RedisPassword, DB: cfg.RedisDB})
	defer cache.Close()

	authService := auth.NewService(auth.NewPostgresStore(db), nil)
	walletStore := wallets.NewPostgresProvisioningStore(db)
	var ledgerClient *ledger.Client
	if cfg.BlnkProvisioningAPIKey != "" {
		baseURL, parseErr := url.Parse(cfg.BlnkBaseURL)
		if parseErr != nil {
			log.Fatalf("parse BLNK_BASE_URL: %v", parseErr)
		}
		ledgerClient, err = ledger.NewClient(baseURL, cfg.BlnkProvisioningAPIKey)
		if err != nil {
			log.Fatalf("configure Blnk provisioning client: %v", err)
		}
	}
	provisioningService := wallets.NewProvisioningService(walletStore, ledgerClient, cfg.BlnkCustomerLedgerID)
	var feeBalanceVerifier fees.BalanceVerifier
	var statementService *statements.Service
	if cfg.BlnkBalanceReadAPIKey != "" {
		balanceURL, parseErr := url.Parse(cfg.BlnkBaseURL)
		if parseErr != nil {
			log.Fatalf("parse Blnk balance URL: %v", parseErr)
		}
		balanceClient, clientErr := ledger.NewClient(balanceURL, cfg.BlnkBalanceReadAPIKey)
		if clientErr != nil {
			log.Fatalf("configure Blnk balance-read client: %v", clientErr)
		}
		feeBalanceVerifier = fees.NewBlnkBalanceVerifier(balanceClient, cfg.BlnkCustomerLedgerID)
		var statementLedger statements.Ledger = statements.NewBlnkLedger(balanceClient)
		if cfg.BlnkStatementReadAPIKey != "" {
			statementClient, clientErr := ledger.NewClient(balanceURL, cfg.BlnkStatementReadAPIKey)
			if clientErr != nil {
				log.Fatalf("configure Blnk statement-read client: %v", clientErr)
			}
			statementLedger = statements.NewBlnkStatementLedger(balanceClient, statementClient)
		}
		statementService = statements.NewService(statements.NewPostgresStore(db), statementLedger)
	}
	feePolicyService := fees.NewService(fees.NewPostgresStore(db), feeBalanceVerifier, nil)
	limitPolicyService := limits.NewService(limits.NewPostgresStore(db), nil)
	walletAuthorizer := wallets.NewWalletAuthorizer(db)
	transferStore := transfers.NewPostgresStore(db)
	var transferService *transfers.Service
	var purchaseService *transfers.Service
	var purchaseStore *purchases.PostgresStore
	var purchaseRefundExecutor purchases.Executor
	var purchaseRefundStore *purchases.RefundStore
	var settlementLedger settlements.ReconciliationLedger
	var transferReconciliationService *transfers.ReconciliationService
	var purchaseReconciliationService *transfers.ReconciliationService
	var purchaseRefundReconciliationService *transfers.ReconciliationService

	mux := http.NewServeMux()
	docsHandler := apidocs.NewHandler()
	mux.Handle("/docs/", docsHandler)
	mux.Handle("/openapi.yaml", docsHandler)
	mux.Handle("/health/", httpserver.NewHealthHandler(db, cache))
	merchantHandler := wallets.NewMerchantHandler(authService, wallets.NewPostgresMerchantStore(db))
	mux.Handle("/v1/partner/", partners.NewHandler(authService, partners.NewPostgresStore(db)))
	kycService := kyc.NewService(kyc.NewPostgresStore(db), cfg.KYCDataEncryptionKey, cfg.KYCIdentityHMACSecret)
	customerActivation := wallets.NewCustomerActivationService(walletStore, authService, provisioningService)
	kycHandler := kyc.NewHandlerWithActivation(authService, kycService, walletStore, customerActivation)
	mux.Handle("/v1/kyc/", kycHandler)
	mux.Handle("/v1/admin/kyc/", kycHandler)
	mux.Handle("/v1/merchant/", merchantHandler)
	mux.Handle("/v1/admin/merchant-applications", merchantHandler)
	mux.Handle("/v1/admin/merchant-applications/", merchantHandler)
	mux.Handle("/v1/wallets", wallets.NewProvisioningHandler(authService, provisioningService))
	mux.Handle("/v1/wallets/", wallets.NewProvisioningHandler(authService, provisioningService))
	mux.Handle("/v1/admin/wallets", wallets.NewAdminWalletHandler(authService, walletStore))
	mux.Handle("/v1/admin/customers", wallets.NewAdminCustomersHandler(authService, walletStore))
	mux.Handle("/v1/admin/customers/", wallets.NewAdminCustomersHandler(authService, walletStore))
	adminStaffHandler := wallets.NewAdminStaffHandler(authService, walletStore)
	mux.Handle("/v1/admin/staff", adminStaffHandler)
	mux.Handle("/v1/admin/staff/", adminStaffHandler)
	mux.Handle("POST /v1/auth/accept-invitation", adminStaffHandler)
	adminAccessHandler := wallets.NewAdminAccessHandler(authService, walletStore)
	mux.Handle("/v1/admin/roles", adminAccessHandler)
	mux.Handle("/v1/admin/roles/", adminAccessHandler)
	mux.Handle("/v1/admin/permissions", adminAccessHandler)
	mux.Handle("/v1/admin/audit-events", wallets.NewAdminAuditHandler(authService, walletStore))
	mux.Handle("/v1/admin/transfers", transfers.NewAdminTransferHandlerWithAuthorization(authService, transfers.NewPostgresStore(db), walletStore))
	feePolicyHandler := fees.NewHandlerWithAuthorization(authService, feePolicyService, walletStore)
	limitPolicyHandler := limits.NewHandlerWithAuthorization(authService, limitPolicyService, walletStore)
	mux.Handle("/v1/admin/transaction-limit-policies", limitPolicyHandler)
	mux.Handle("/v1/admin/transaction-limit-policies/", limitPolicyHandler)
	mux.Handle("/v1/admin/merchant-fee-policies", feePolicyHandler)
	mux.Handle("/v1/admin/merchant-fee-policies/", feePolicyHandler)
	registerAdminReconciliationReadRoutes(mux, authService, db)
	if cfg.BlnkTransferAPIKey != "" {
		transferURL, parseErr := url.Parse(cfg.BlnkBaseURL)
		if parseErr != nil {
			log.Fatalf("parse transfer Blnk URL: %v", parseErr)
		}
		transferLedger, clientErr := ledger.NewClient(transferURL, cfg.BlnkTransferAPIKey)
		if clientErr != nil {
			log.Fatalf("configure transfer ledger client: %v", clientErr)
		}
		transferService = transfers.NewServiceWithControls(transferStore, transferLedger, walletAuthorizer, transfers.NewPostgresPolicyProvider(db), nil, limitPolicyService)
		purchaseStore = purchases.NewPostgresStore(db)
		purchaseService = transfers.NewServiceWithControls(purchaseStore, transferLedger, purchases.NewPostgresAuthorizer(db), transfers.NewPostgresPolicyProvider(db), feePolicyService, limitPolicyService)
		purchaseRefundStore = purchases.NewRefundStore(db)
		purchaseRefundExecutor = transfers.NewServiceWithControls(purchaseRefundStore, transferLedger, purchases.NewRefundAuthorizer(db), purchases.NewRefundPolicyProvider(transfers.NewPostgresPolicyProvider(db)), nil, limitPolicyService)
		reconciliationService := reconciliation.NewPreviewService(reconciliation.NewPostgresSource(db), reconciliation.NewBlnkSource(transferLedger))
		reconciliationRunStore := reconciliation.NewPostgresRunStore(db)
		reconciliationRuns := reconciliation.NewRunService(reconciliationService, reconciliationRunStore)
		scheduleStore := reconciliation.NewPostgresScheduleStore(db)
		if cfg.ReconciliationDeliveryEnabled {
			var alertsReady, recipientsReady, outboxReady, attemptsReady bool
			if err := db.QueryRow(context.Background(), `SELECT to_regclass('wallet_reconciliation_alerts') IS NOT NULL, to_regclass('wallet_reconciliation_notification_recipients') IS NOT NULL, to_regclass('wallet_reconciliation_notification_outbox') IS NOT NULL, to_regclass('wallet_reconciliation_notification_attempts') IS NOT NULL`).Scan(&alertsReady, &recipientsReady, &outboxReady, &attemptsReady); err != nil {
				log.Fatalf("validate notification delivery prerequisites (apply migrations 0010 through 0014): %v", err)
			}
			if !alertsReady || !recipientsReady || !outboxReady || !attemptsReady {
				log.Fatalf("notification delivery requires migrations 0010 through 0014")
			}
			var whatsappSender reconciliation.NotificationSender
			if cfg.WAMomkenAPIKey != "" {
				whatsappSender, err = reconciliation.NewWhatsAppNotificationSender(cfg.WAMomkenBaseURL, cfg.WAMomkenAPIKey, nil)
				if err != nil {
					log.Fatalf("configure reconciliation WhatsApp provider: %v", err)
				}
			}
			var emailSender reconciliation.NotificationSender
			if cfg.SMTPHost != "" {
				emailSender, err = reconciliation.NewSMTPNotificationSender(reconciliation.SMTPConfig{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.SMTPFrom})
				if err != nil {
					log.Fatalf("configure reconciliation SMTP provider: %v", err)
				}
			}
			var webhookSender reconciliation.NotificationSender
			if cfg.WebhookHMACSecret != "" {
				webhookSender, err = reconciliation.NewWebhookNotificationSender(cfg.WebhookHMACSecret, nil)
				if err != nil {
					log.Fatalf("configure reconciliation webhook provider: %v", err)
				}
			}
			worker := reconciliation.DeliveryWorker{Queue: reconciliation.NewPostgresDeliveryQueue(db), Sender: reconciliation.CompositeNotificationSender{WhatsApp: whatsappSender, Email: emailSender, Webhook: webhookSender}, Lease: 2 * time.Minute, MaxAttempts: cfg.ReconciliationDeliveryMaxAttempts}
			workerCtx, workerCancel := context.WithCancel(context.Background())
			defer workerCancel()
			go func() {
				if err := worker.Run(workerCtx, cfg.ReconciliationDeliveryWorkers, 2*time.Second, func(err error) { log.Printf("reconciliation notification worker error: %v", err) }); err != nil {
					log.Printf("reconciliation notification worker stopped: %v", err)
				}
			}()
			log.Printf("reconciliation notification delivery worker enabled (workers=%d)", cfg.ReconciliationDeliveryWorkers)
		}
		if cfg.ReconciliationSchedulerEnabled {
			var actorValid, scheduleTableReady, alertsTableReady, findingsDimensionsReady, notificationTablesReady bool
			if err := db.QueryRow(context.Background(), `SELECT EXISTS(SELECT 1 FROM wallet_users WHERE id=$1 AND role='admin' AND status='active'), to_regclass('wallet_reconciliation_schedule_runs') IS NOT NULL, to_regclass('wallet_reconciliation_alerts') IS NOT NULL, (SELECT count(*)=2 FROM information_schema.columns WHERE table_name='wallet_reconciliation_findings' AND column_name IN ('currency','status')), to_regclass('wallet_reconciliation_notification_recipients') IS NOT NULL AND to_regclass('wallet_reconciliation_notification_outbox') IS NOT NULL`, cfg.ReconciliationSchedulerActorID).Scan(&actorValid, &scheduleTableReady, &alertsTableReady, &findingsDimensionsReady, &notificationTablesReady); err != nil {
				log.Fatalf("validate reconciliation scheduler prerequisites (apply migrations 0010 through 0014): %v", err)
			}
			if !actorValid || !scheduleTableReady || !alertsTableReady || !findingsDimensionsReady || !notificationTablesReady {
				log.Fatalf("reconciliation scheduler requires an active admin actor and migrations 0010/0011/0012/0013/0014")
			}
			scheduler := reconciliation.NewDailyScheduler(scheduleStore, reconciliationRuns, cfg.ReconciliationSchedulerActorID, 15*time.Minute)
			schedulerCtx, schedulerCancel := context.WithCancel(context.Background())
			defer schedulerCancel()
			go func() {
				if err := scheduler.Start(schedulerCtx, cfg.ReconciliationSchedulerTime); err != nil && !errors.Is(err, context.Canceled) {
					log.Printf("reconciliation scheduler stopped: %v", err)
				}
			}()
		}
		transferReconciliationService = transfers.NewReconciliationService(transferStore, transferLedger)
		purchaseReconciliationService = transfers.NewReconciliationService(purchaseStore, transferLedger)
		purchaseRefundReconciliationService = transfers.NewReconciliationService(purchaseRefundStore, transferLedger)
	}
	settlementService := settlements.NewServiceWithLedger(settlements.NewPostgresStore(db), settlementLedger, nil)
	settlementHandler := settlements.NewHandlerWithAuthorization(authService, settlementService, walletStore)
	mux.Handle("/v1/admin/merchant-settlements", settlementHandler)
	mux.Handle("/v1/admin/merchant-settlements/", settlementHandler)
	mux.Handle("/v1/admin/merchant-payouts", settlementHandler)
	mux.Handle("/v1/admin/merchant-payouts/", settlementHandler)
	mux.Handle("/v1/admin/merchant-beneficiaries", settlementHandler)
	mux.Handle("/v1/admin/merchant-beneficiaries/", settlementHandler)
	// Register protected reconciliation routes even when the Blnk transfer
	// executor is disabled. Unauthenticated callers still receive 401; an
	// authorized operator receives 503 until the ledger dependency is ready.
	transferReconciliationHandler := transfers.NewReconciliationHandlerWithAuthorization(authService, transferReconciliationService, walletStore)
	mux.Handle("/v1/admin/transfers/reconciliation", transferReconciliationHandler)
	mux.Handle("/v1/admin/transfers/reconciliation/", transferReconciliationHandler)
	purchaseReconciliationHandler := transfers.NewReconciliationHandlerAtPath(authService, purchaseReconciliationService, walletStore, "/v1/admin/purchases/reconciliation")
	mux.Handle("/v1/admin/purchases/reconciliation", purchaseReconciliationHandler)
	mux.Handle("/v1/admin/purchases/reconciliation/", purchaseReconciliationHandler)
	purchaseRefundReconciliationHandler := transfers.NewReconciliationHandlerAtPath(authService, purchaseRefundReconciliationService, walletStore, "/v1/admin/purchase-refunds/reconciliation")
	mux.Handle("/v1/admin/purchase-refunds/reconciliation", purchaseRefundReconciliationHandler)
	mux.Handle("/v1/admin/purchase-refunds/reconciliation/", purchaseRefundReconciliationHandler)
	// Customer history is a database read and stays available when Blnk money
	// movement is disabled. POST returns service unavailable until configured.
	var purchaseExecutor purchases.Executor
	if purchaseService != nil {
		purchaseExecutor = purchaseService
	}
	mux.Handle("/v1/purchases", purchases.NewHandler(authService, purchaseExecutor))
	mux.Handle("/v1/merchant/purchases/", purchases.NewRefundHandler(authService, purchaseRefundExecutor))
	paylinkHandler := paylinks.NewHandler(authService, paylinks.NewService(paylinks.NewPostgresStore(db)))
	mux.Handle("/v1/paylinks", paylinkHandler)
	mux.Handle("/v1/paylinks/", paylinkHandler)
	mux.Handle("/pay/", paylinkHandler)
	transferHandler := transfers.NewHandler(authService, transferService, walletAuthorizer, transferStore)
	mux.Handle("/v1/transfers", transferHandler)
	mux.Handle("/v1/transfers/", transferHandler)
	mux.Handle("POST /v1/recipients/lookup", transferHandler)

	// Keep customer statement routes registered even without the read-only
	// ledger credential so clients receive 503 rather than a misleading 404.
	statementHandler := statements.NewHandler(authService, statementService)
	mux.Handle("GET /v1/wallets/{id}/statement", statementHandler)
	mux.Handle("GET /v1/wallets/balances", statementHandler)
	mux.Handle("GET /v1/admin/wallets/{id}/statement", statements.NewAdminHandlerWithAuthorization(authService, statementService, walletStore))
	if cfg.WAMomkenAPIKey == "" || len(cfg.PhoneOTPHashSecret) < 32 {
		log.Fatal("Momken WhatsApp OTP requires WA_MOMKEN_API_KEY and PHONE_OTP_HASH_SECRET (32+ characters)")
	}
	waClient, clientErr := phoneverification.NewWAClient(cfg.WAMomkenBaseURL, cfg.WAMomkenAPIKey)
	if clientErr != nil {
		log.Fatalf("configure Momken WhatsApp provider: %v", clientErr)
	}
	var phoneSender phoneverification.Sender = waClient
	authService.SetNewDeviceNotifier(walletNewDeviceNotifier{sender: waClient})
	log.Printf("phone OTP delivery mode=whatsapp")
	log.Printf("new-device WhatsApp security alerts configured=true")
	phoneService := phoneverification.NewService(phoneverification.NewPostgresStore(db), phoneSender, []byte(cfg.PhoneOTPHashSecret), nil)
	authService.SetPhoneLoginChallengeIssuer(phoneService)
	registerAuthRoutes(mux, authService, phoneService)
	mux.Handle("/v1/admin/currency-policies", currencypolicies.NewHandlerWithAuthorization(authService, currencypolicies.NewService(currencypolicies.NewPostgresStore(db), nil), walletStore))
	mux.Handle("/v1/admin/currency-policies/", currencypolicies.NewHandlerWithAuthorization(authService, currencypolicies.NewService(currencypolicies.NewPostgresStore(db), nil), walletStore))
	var fundingService *syntheticfunding.Service
	if cfg.SyntheticFundingEnabled {
		fundingURL, parseErr := url.Parse(cfg.BlnkBaseURL)
		if parseErr != nil {
			log.Fatalf("parse synthetic Blnk URL: %v", parseErr)
		}
		fundingLedger, clientErr := ledger.NewClient(fundingURL, cfg.BlnkSyntheticFundingAPIKey)
		if clientErr != nil {
			log.Fatalf("configure synthetic funding ledger client: %v", clientErr)
		}
		fundingService = syntheticfunding.NewService(
			syntheticfunding.NewPostgresStore(db), fundingLedger,
			syntheticfunding.NewPostgresWalletResolver(db, cfg.BlnkSyntheticLedgerID),
			transfers.NewPostgresPolicyProvider(db),
			syntheticfunding.Settings{Enabled: true, LedgerID: cfg.BlnkSyntheticLedgerID, SourceBalances: cfg.BlnkSyntheticSourceBalances},
		)
	}
	mux.Handle("/v1/admin/synthetic-fundings", syntheticfunding.NewHandlerWithAuthorization(authService, fundingService, walletStore))
	rateLimiter := ratelimit.NewWithIdentitySecret(ratelimit.NewRedisCounter(cache), ratelimit.DefaultRules(), []byte(cfg.PhoneOTPHashSecret))
	server := &http.Server{Addr: cfg.HTTPAddress, Handler: rateLimiter.Wrap(mux), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		log.Printf("API listening on %s", cfg.HTTPAddress)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("serve API: %v", err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown: %v", err)
	}
}
