package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddress                    string
	AppDatabaseURL                 string
	RedisAddress                   string
	RedisPassword                  string
	RedisDB                        int
	BlnkBaseURL                    string
	BlnkCustomerLedgerID           string
	BlnkProvisioningAPIKey         string
	BlnkTransferAPIKey             string
	WAMomkenBaseURL                string
	WAMomkenAPIKey                 string
	PhoneOTPHashSecret             string
	AppEnvironment                 string
	SyntheticFundingEnabled        bool
	ReconciliationSchedulerEnabled bool
	ReconciliationSchedulerTime    string
	ReconciliationSchedulerActorID string
	BlnkSyntheticFundingAPIKey     string
	BlnkSyntheticLedgerID          string
	BlnkSyntheticSourceBalances    map[string]string
}

func Load() (Config, error) {
	redisDB, err := strconv.Atoi(env("REDIS_DB", "1"))
	if err != nil || redisDB < 0 {
		return Config{}, fmt.Errorf("REDIS_DB must be a non-negative integer")
	}
	syntheticEnabled, err := strconv.ParseBool(env("SYNTHETIC_FUNDING_ENABLED", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("SYNTHETIC_FUNDING_ENABLED must be a boolean")
	}
	schedulerEnabled, err := strconv.ParseBool(env("RECONCILIATION_SCHEDULER_ENABLED", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("RECONCILIATION_SCHEDULER_ENABLED must be a boolean")
	}
	schedulerTime := env("RECONCILIATION_SCHEDULER_UTC_TIME", "02:00")
	if _, err := time.Parse("15:04", schedulerTime); err != nil {
		return Config{}, fmt.Errorf("RECONCILIATION_SCHEDULER_UTC_TIME must use HH:MM UTC")
	}
	cfg := Config{
		HTTPAddress:                    env("HTTP_ADDRESS", ":8080"),
		AppDatabaseURL:                 os.Getenv("APP_DATABASE_URL"),
		RedisAddress:                   env("REDIS_ADDRESS", "redis:6379"),
		RedisPassword:                  os.Getenv("REDIS_PASSWORD"),
		RedisDB:                        redisDB,
		BlnkBaseURL:                    os.Getenv("BLNK_BASE_URL"),
		BlnkCustomerLedgerID:           os.Getenv("BLNK_CUSTOMER_LEDGER_ID"),
		BlnkProvisioningAPIKey:         os.Getenv("BLNK_PROVISIONING_API_KEY"),
		BlnkTransferAPIKey:             os.Getenv("BLNK_TRANSFER_API_KEY"),
		WAMomkenBaseURL:                env("WA_MOMKEN_BASE_URL", "https://wa.momken.com"),
		WAMomkenAPIKey:                 os.Getenv("WA_MOMKEN_API_KEY"),
		PhoneOTPHashSecret:             os.Getenv("PHONE_OTP_HASH_SECRET"),
		AppEnvironment:                 env("APP_ENV", "production"),
		SyntheticFundingEnabled:        syntheticEnabled,
		ReconciliationSchedulerEnabled: schedulerEnabled,
		ReconciliationSchedulerTime:    schedulerTime,
		ReconciliationSchedulerActorID: strings.TrimSpace(os.Getenv("RECONCILIATION_SCHEDULER_ACTOR_ID")),
		BlnkSyntheticFundingAPIKey:     os.Getenv("BLNK_SYNTHETIC_FUNDING_API_KEY"),
		BlnkSyntheticLedgerID:          os.Getenv("BLNK_SYNTHETIC_LEDGER_ID"),
		BlnkSyntheticSourceBalances:    map[string]string{"YER": os.Getenv("BLNK_SYNTHETIC_SOURCE_YER"), "SAR": os.Getenv("BLNK_SYNTHETIC_SOURCE_SAR"), "USD": os.Getenv("BLNK_SYNTHETIC_SOURCE_USD")},
	}
	if cfg.ReconciliationSchedulerEnabled {
		if cfg.ReconciliationSchedulerActorID == "" {
			return Config{}, fmt.Errorf("RECONCILIATION_SCHEDULER_ACTOR_ID is required when scheduler is enabled")
		}
		if cfg.BlnkTransferAPIKey == "" {
			return Config{}, fmt.Errorf("daily reconciliation scheduler requires BLNK_TRANSFER_API_KEY")
		}
	}
	if cfg.AppDatabaseURL == "" {
		return Config{}, fmt.Errorf("APP_DATABASE_URL is required")
	}
	if (cfg.BlnkBaseURL == "") != (cfg.BlnkCustomerLedgerID == "") {
		return Config{}, fmt.Errorf("BLNK_BASE_URL and BLNK_CUSTOMER_LEDGER_ID must be configured together")
	}
	if (cfg.BlnkProvisioningAPIKey != "" || cfg.BlnkTransferAPIKey != "") && cfg.BlnkBaseURL == "" {
		return Config{}, fmt.Errorf("Blnk API keys require BLNK_BASE_URL and BLNK_CUSTOMER_LEDGER_ID")
	}
	if cfg.BlnkTransferAPIKey != "" && (cfg.BlnkTransferAPIKey == cfg.BlnkProvisioningAPIKey || cfg.BlnkTransferAPIKey == cfg.BlnkSyntheticFundingAPIKey) {
		return Config{}, fmt.Errorf("wallet transfers require a dedicated Blnk API key")
	}
	if (cfg.WAMomkenAPIKey == "") != (cfg.PhoneOTPHashSecret == "") {
		return Config{}, fmt.Errorf("WA_MOMKEN_API_KEY and PHONE_OTP_HASH_SECRET must be configured together")
	}
	if cfg.WAMomkenAPIKey != "" && len(cfg.PhoneOTPHashSecret) < 32 {
		return Config{}, fmt.Errorf("PHONE_OTP_HASH_SECRET must contain at least 32 characters")
	}
	if cfg.AppEnvironment != "development" && cfg.AppEnvironment != "test" && cfg.AppEnvironment != "production" {
		return Config{}, fmt.Errorf("APP_ENV must be development, test, or production")
	}
	if cfg.SyntheticFundingEnabled {
		if cfg.AppEnvironment != "development" {
			return Config{}, fmt.Errorf("synthetic funding is permitted only when APP_ENV=development")
		}
		if cfg.BlnkBaseURL == "" || cfg.BlnkCustomerLedgerID == "" || cfg.BlnkSyntheticFundingAPIKey == "" || cfg.BlnkSyntheticLedgerID == "" {
			return Config{}, fmt.Errorf("synthetic funding requires Blnk URL, customer ledger, synthetic ledger, and a separate scoped funding key")
		}
		if cfg.BlnkSyntheticFundingAPIKey == cfg.BlnkProvisioningAPIKey {
			return Config{}, fmt.Errorf("synthetic funding requires a separate Blnk API key from provisioning")
		}
		if cfg.BlnkSyntheticLedgerID != cfg.BlnkCustomerLedgerID {
			return Config{}, fmt.Errorf("synthetic funding ledger must match the development customer ledger")
		}
		for currency, balanceID := range cfg.BlnkSyntheticSourceBalances {
			if strings.TrimSpace(balanceID) == "" || balanceID != strings.TrimSpace(balanceID) {
				return Config{}, fmt.Errorf("synthetic source balance for %s is required", currency)
			}
		}
	}
	return cfg, nil
}
func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
