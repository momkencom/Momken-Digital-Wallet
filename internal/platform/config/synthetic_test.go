package config

import "testing"

func setBaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
	t.Setenv("REDIS_DB", "1")
	t.Setenv("BLNK_BASE_URL", "https://blnk.dev.internal")
	t.Setenv("BLNK_CUSTOMER_LEDGER_ID", "ldg_dev")
	t.Setenv("BLNK_PROVISIONING_API_KEY", "")
	t.Setenv("APP_ENV", "development")
	t.Setenv("SYNTHETIC_FUNDING_ENABLED", "true")
	t.Setenv("BLNK_SYNTHETIC_FUNDING_API_KEY", "transactions-write-balances-read")
	t.Setenv("BLNK_SYNTHETIC_LEDGER_ID", "ldg_dev")
	t.Setenv("BLNK_SYNTHETIC_SOURCE_YER", "bal_yer")
	t.Setenv("BLNK_SYNTHETIC_SOURCE_SAR", "bal_sar")
	t.Setenv("BLNK_SYNTHETIC_SOURCE_USD", "bal_usd")
}
func TestSyntheticFundingRequiresDevelopmentEnvironment(t *testing.T) {
	setBaseEnv(t)
	t.Setenv("APP_ENV", "production")
	if _, err := Load(); err == nil {
		t.Fatal("production must reject synthetic funding")
	}
}
func TestSyntheticFundingRequiresAllDedicatedSourceBalances(t *testing.T) {
	setBaseEnv(t)
	t.Setenv("BLNK_SYNTHETIC_SOURCE_USD", "")
	if _, err := Load(); err == nil {
		t.Fatal("all three synthetic source balances must be configured")
	}
}
func TestSyntheticFundingRequiresDedicatedLedgerToMatchCustomerDevelopmentLedger(t *testing.T) {
	setBaseEnv(t)
	t.Setenv("BLNK_SYNTHETIC_LEDGER_ID", "ldg_other")
	if _, err := Load(); err == nil {
		t.Fatal("source ledger must match dev customer ledger")
	}
}
func TestSyntheticFundingCanUseSeparateScopedKeyWithoutProvisioningKey(t *testing.T) {
	setBaseEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.SyntheticFundingEnabled || cfg.BlnkProvisioningAPIKey != "" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestSyntheticFundingRequiresSeparateBlnkCredential(t *testing.T) {
	setBaseEnv(t)
	t.Setenv("BLNK_PROVISIONING_API_KEY", "transactions-write-balances-read")
	if _, err := Load(); err == nil {
		t.Fatal("funding and provisioning must not share a credential")
	}
}
