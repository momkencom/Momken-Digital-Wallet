package config

import (
	"strings"
	"testing"
)

func TestLoadAllowsBlnkProvisioningToRemainDisabled(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("REDIS_DB", "1")
	t.Setenv("BLNK_BASE_URL", "")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "")
	t.Setenv("BLNK_TRANSFER_API_KEY", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BlnkProvisioningAPIKey != "" {
		t.Fatal("provisioning must remain disabled without an explicit scoped key")
	}
}

func TestLoadRejectsPartialBlnkProvisioningConfiguration(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("BLNK_BASE_URL", "http://blnk.local:5001")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "scoped-key")
	if _, err := Load(); err == nil {
		t.Fatal("expected incomplete Blnk provisioning configuration to fail")
	}
}

func TestLoadAcceptsCompleteBlnkProvisioningConfiguration(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("BLNK_BASE_URL", "https://blnk.example.test")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ldg_customer_wallets")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "scoped-provisioning-key")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BlnkBaseURL != "https://blnk.example.test" || cfg.BlnkCustomerLedgerID != "ldg_customer_wallets" || cfg.BlnkProvisioningAPIKey != "scoped-provisioning-key" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadRejectsTransferKeyReuse(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("BLNK_BASE_URL", "https://blnk.example.test")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ldg_customer_wallets")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "same-key")
	t.Setenv("BLNK_TRANSFER_API_KEY", "same-key")
	if _, err := Load(); err == nil {
		t.Fatal("transfer key must be distinct from provisioning key")
	}
}

func TestLoadAcceptsDedicatedTransferKey(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("BLNK_BASE_URL", "https://blnk.example.test")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ldg_customer_wallets")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "provision-key")
	t.Setenv("BLNK_TRANSFER_API_KEY", "transfer-key")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BlnkTransferAPIKey != "transfer-key" {
		t.Fatalf("unexpected transfer key config: %q", cfg.BlnkTransferAPIKey)
	}
}

func TestLoadRejectsIncompleteWAMomkenOTPConfiguration(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("WA_MOMKEN_API_KEY", "momken_live_test")
	t.Setenv("PHONE_OTP_HASH_SECRET", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected missing OTP HMAC secret to be rejected")
	}
}

func TestLoadAcceptsWAMomkenOTPConfiguration(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("WA_MOMKEN_BASE_URL", "https://wa.momken.com")
	t.Setenv("WA_MOMKEN_API_KEY", "momken_live_test")
	t.Setenv("PHONE_OTP_HASH_SECRET", "0123456789abcdef0123456789abcdef")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WAMomkenBaseURL != "https://wa.momken.com" || cfg.WAMomkenAPIKey != "momken_live_test" {
		t.Fatalf("unexpected WhatsApp config: %+v", cfg)
	}
}

func TestLoadRejectsSchedulerWithoutSystemAdminActor(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("RECONCILIATION_SCHEDULER_ENABLED", "true")
	t.Setenv("RECONCILIATION_SCHEDULER_ACTOR_ID", "")
	if _, err := Load(); err == nil {
		t.Fatal("enabled scheduler must require an admin actor ID")
	}
}

func TestLoadAcceptsDisabledSchedulerWithoutActor(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("RECONCILIATION_SCHEDULER_ENABLED", "false")
	t.Setenv("RECONCILIATION_SCHEDULER_ACTOR_ID", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ReconciliationSchedulerEnabled {
		t.Fatal("scheduler must default to disabled")
	}
}

func TestLoadDeliveryWorkerDefaultsDisabled(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("RECONCILIATION_DELIVERY_ENABLED", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ReconciliationDeliveryEnabled {
		t.Fatal("delivery worker must default to disabled")
	}
}
func TestLoadRejectsDeliveryWithoutProvider(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("RECONCILIATION_DELIVERY_ENABLED", "true")
	t.Setenv("WA_MOMKEN_API_KEY", "")
	t.Setenv("PHONE_OTP_HASH_SECRET", "")
	t.Setenv("SMTP_HOST", "")
	t.Setenv("SMTP_USERNAME", "")
	t.Setenv("SMTP_PASSWORD", "")
	t.Setenv("SMTP_FROM", "")
	t.Setenv("WEBHOOK_HMAC_SECRET", "")
	if _, err := Load(); err == nil {
		t.Fatal("enabled delivery must require at least one provider")
	}
}
func TestLoadAcceptsDeliveryWorkerWithWhatsAppProvider(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("RECONCILIATION_DELIVERY_ENABLED", "true")
	t.Setenv("WA_MOMKEN_API_KEY", "wa-test-key")
	t.Setenv("PHONE_OTP_HASH_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("BLNK_BASE_URL", "https://blnk.example.test")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ledger")
	t.Setenv("BLNK_TRANSFER_API_KEY", "transfer-key")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ReconciliationDeliveryEnabled || cfg.ReconciliationDeliveryWorkers < 1 || cfg.ReconciliationDeliveryMaxAttempts < 1 {
		t.Fatalf("unexpected delivery config: %+v", cfg)
	}
}
func TestLoadRejectsPartialSMTPConfiguration(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("SMTP_HOST", "smtp.example.com")
	t.Setenv("SMTP_USERNAME", "user")
	t.Setenv("SMTP_PASSWORD", "")
	t.Setenv("SMTP_FROM", "alerts@example.com")
	if _, err := Load(); err == nil {
		t.Fatal("partial SMTP configuration must be rejected")
	}
}
func TestLoadRejectsShortWebhookSecret(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("WEBHOOK_HMAC_SECRET", "too-short")
	if _, err := Load(); err == nil {
		t.Fatal("short webhook secret must be rejected")
	}
}

func TestLoadAcceptsDedicatedBalanceReadKey(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("BLNK_BASE_URL", "https://blnk.example.test")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ldg_customer_wallets")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "provision-key")
	t.Setenv("BLNK_TRANSFER_API_KEY", "transfer-key")
	t.Setenv("BLNK_BALANCE_READ_API_KEY", "read-only-key")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BlnkBalanceReadAPIKey != "read-only-key" {
		t.Fatal("dedicated balance read key was not loaded")
	}
}

func TestLoadRejectsBalanceReadKeyReuse(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("BLNK_BASE_URL", "https://blnk.example.test")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ldg_customer_wallets")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "provision-key")
	t.Setenv("BLNK_BALANCE_READ_API_KEY", "provision-key")
	if _, err := Load(); err == nil {
		t.Fatal("balance read key must be distinct from provisioning key")
	}
}

func TestLoadAcceptsDedicatedStatementReadKey(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("BLNK_BASE_URL", "https://blnk.example.test")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ldg_customer_wallets")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "provision-key")
	t.Setenv("BLNK_TRANSFER_API_KEY", "transfer-key")
	t.Setenv("BLNK_BALANCE_READ_API_KEY", "balance-read-key")
	t.Setenv("BLNK_STATEMENT_READ_API_KEY", "statement-read-key")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BlnkStatementReadAPIKey != "statement-read-key" {
		t.Fatal("dedicated statement read key was not loaded")
	}
}

func TestLoadRejectsStatementReadKeyReuse(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("BLNK_BASE_URL", "https://blnk.example.test")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ldg_customer_wallets")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "provision-key")
	t.Setenv("BLNK_STATEMENT_READ_API_KEY", "provision-key")
	if _, err := Load(); err == nil {
		t.Fatal("statement transaction reads must use a dedicated read-only key")
	}
}

func TestLoadRejectsStatementReadKeyReuseWithBalanceReadKey(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("BLNK_BASE_URL", "https://blnk.example.test")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ldg_customer_wallets")
	t.Setenv("BLNK_BALANCE_READ_API_KEY", "shared-read-key")
	t.Setenv("BLNK_STATEMENT_READ_API_KEY", "shared-read-key")
	if _, err := Load(); err == nil {
		t.Fatal("balance and statement transaction reads must use separately scoped keys")
	}
}

func TestLoadNormalizesBlnkKeysBeforeCheckingSeparation(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("BLNK_BASE_URL", "https://blnk.example.test")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ldg_customer_wallets")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "shared-key ")
	t.Setenv("BLNK_STATEMENT_READ_API_KEY", "shared-key")
	if _, err := Load(); err == nil {
		t.Fatal("whitespace must not bypass Blnk API key separation")
	}
}

func TestLoadRequiresKYCSecretsTogetherAndWithMinimumLength(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("KYC_DATA_ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("KYC_IDENTITY_HMAC_SECRET", "")
	if _, err := Load(); err == nil {
		t.Fatal("KYC encryption and HMAC secrets must be configured together")
	}
	t.Setenv("KYC_IDENTITY_HMAC_SECRET", "short")
	if _, err := Load(); err == nil {
		t.Fatal("short KYC secrets must be rejected")
	}
	t.Setenv("KYC_DATA_ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("KYC_IDENTITY_HMAC_SECRET", strings.Repeat("h", 32))
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.KYCDataEncryptionKey != strings.Repeat("e", 32) || cfg.KYCIdentityHMACSecret != strings.Repeat("h", 32) {
		t.Fatal("dedicated KYC secrets were not loaded")
	}
}


func TestLoadRejectsPartialEvidenceS3Configuration(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("KYC_EVIDENCE_S3_ENABLED", "true")
	t.Setenv("KYC_EVIDENCE_S3_ENDPOINT", "https://s3.example.test")
	t.Setenv("KYC_EVIDENCE_S3_REGION", "us-east-1")
	t.Setenv("KYC_EVIDENCE_S3_BUCKET", "private-kyc")
	t.Setenv("KYC_EVIDENCE_S3_ACCESS_KEY_ID", "access")
	t.Setenv("KYC_EVIDENCE_S3_SECRET_ACCESS_KEY", "")
	if _, err := Load(); err == nil {
		t.Fatal("partial S3 credentials must fail closed")
	}
}

func TestLoadAcceptsCompleteProductionEvidenceS3Configuration(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("APP_ENV", "production")
	t.Setenv("KYC_EVIDENCE_S3_ENABLED", "true")
	t.Setenv("KYC_EVIDENCE_S3_ENDPOINT", "https://s3.example.test")
	t.Setenv("KYC_EVIDENCE_S3_REGION", "us-east-1")
	t.Setenv("KYC_EVIDENCE_S3_BUCKET", "private-kyc")
	t.Setenv("KYC_EVIDENCE_S3_ACCESS_KEY_ID", "access")
	t.Setenv("KYC_EVIDENCE_S3_SECRET_ACCESS_KEY", "secret")
	cfg, err := Load()
	if err != nil { t.Fatal(err) }
	if !cfg.EvidenceStorageEnabled || cfg.EvidenceS3Bucket != "private-kyc" || cfg.EvidenceUploadURLTTL.Seconds() != 600 {
		t.Fatalf("unexpected evidence storage config: %+v", cfg)
	}
}

func TestLoadRejectsHTTPProductionEvidenceEndpoint(t *testing.T) {
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("APP_ENV", "production")
	t.Setenv("KYC_EVIDENCE_S3_ENABLED", "true")
	t.Setenv("KYC_EVIDENCE_S3_ENDPOINT", "http://s3.example.test")
	t.Setenv("KYC_EVIDENCE_S3_REGION", "us-east-1")
	t.Setenv("KYC_EVIDENCE_S3_BUCKET", "private-kyc")
	t.Setenv("KYC_EVIDENCE_S3_ACCESS_KEY_ID", "access")
	t.Setenv("KYC_EVIDENCE_S3_SECRET_ACCESS_KEY", "secret")
	if _, err := Load(); err == nil {
		t.Fatal("production evidence endpoint must require HTTPS")
	}
}
