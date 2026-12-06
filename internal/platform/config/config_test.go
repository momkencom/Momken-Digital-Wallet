package config

import "testing"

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
