package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddress                       string
	AppDatabaseURL                    string
	RedisAddress                      string
	RedisPassword                     string
	RedisDB                           int
	BlnkBaseURL                       string
	BlnkCustomerLedgerID              string
	BlnkProvisioningAPIKey            string
	BlnkTransferAPIKey                string
	BlnkBalanceReadAPIKey             string
	BlnkStatementReadAPIKey           string
	WAMomkenBaseURL                   string
	WAMomkenAPIKey                    string
	PhoneOTPHashSecret                string
	AppEnvironment                    string
	SyntheticFundingEnabled           bool
	ReconciliationSchedulerEnabled    bool
	ReconciliationSchedulerTime       string
	ReconciliationSchedulerActorID    string
	BlnkSyntheticFundingAPIKey        string
	BlnkSyntheticLedgerID             string
	BlnkSyntheticSourceBalances       map[string]string
	ReconciliationDeliveryEnabled     bool
	ReconciliationDeliveryWorkers     int
	ReconciliationDeliveryMaxAttempts int
	SMTPHost                          string
	SMTPPort                          int
	SMTPUsername                      string
	SMTPPassword                      string
	SMTPFrom                          string
	WebhookHMACSecret                 string
	KYCDataEncryptionKey              string
	KYCIdentityHMACSecret             string
	EvidenceStorageEnabled            bool
	EvidenceS3Endpoint                string
	EvidenceS3Region                  string
	EvidenceS3Bucket                  string
	EvidenceS3AccessKeyID             string
	EvidenceS3SecretAccessKey         string
	EvidenceS3PathStyle               bool
	EvidenceS3KMSKeyID                string
	EvidenceUploadURLTTL              time.Duration
	EvidenceDownloadURLTTL            time.Duration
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
	evidenceEnabled, err := strconv.ParseBool(env("KYC_EVIDENCE_S3_ENABLED", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("KYC_EVIDENCE_S3_ENABLED must be a boolean")
	}
	evidencePathStyle, err := strconv.ParseBool(env("KYC_EVIDENCE_S3_PATH_STYLE", "true"))
	if err != nil {
		return Config{}, fmt.Errorf("KYC_EVIDENCE_S3_PATH_STYLE must be a boolean")
	}
	evidenceUploadTTL, err := strconv.Atoi(env("KYC_EVIDENCE_UPLOAD_URL_TTL_SECONDS", "600"))
	if err != nil || evidenceUploadTTL < 60 || evidenceUploadTTL > 900 {
		return Config{}, fmt.Errorf("KYC_EVIDENCE_UPLOAD_URL_TTL_SECONDS must be between 60 and 900")
	}
	evidenceDownloadTTL, err := strconv.Atoi(env("KYC_EVIDENCE_DOWNLOAD_URL_TTL_SECONDS", "300"))
	if err != nil || evidenceDownloadTTL < 60 || evidenceDownloadTTL > 600 {
		return Config{}, fmt.Errorf("KYC_EVIDENCE_DOWNLOAD_URL_TTL_SECONDS must be between 60 and 600")
	}
	deliveryEnabled, err := strconv.ParseBool(env("RECONCILIATION_DELIVERY_ENABLED", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("RECONCILIATION_DELIVERY_ENABLED must be a boolean")
	}
	deliveryWorkers, err := strconv.Atoi(env("RECONCILIATION_DELIVERY_WORKERS", "2"))
	if err != nil || deliveryWorkers < 1 || deliveryWorkers > 16 {
		return Config{}, fmt.Errorf("RECONCILIATION_DELIVERY_WORKERS must be between 1 and 16")
	}
	deliveryAttempts, err := strconv.Atoi(env("RECONCILIATION_DELIVERY_MAX_ATTEMPTS", "5"))
	if err != nil || deliveryAttempts < 1 || deliveryAttempts > 20 {
		return Config{}, fmt.Errorf("RECONCILIATION_DELIVERY_MAX_ATTEMPTS must be between 1 and 20")
	}
	smtpPort, err := strconv.Atoi(env("SMTP_PORT", "587"))
	if err != nil || smtpPort < 1 || smtpPort > 65535 {
		return Config{}, fmt.Errorf("SMTP_PORT must be between 1 and 65535")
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
		BlnkProvisioningAPIKey:         strings.TrimSpace(os.Getenv("BLNK_PROVISIONING_API_KEY")),
		BlnkTransferAPIKey:             strings.TrimSpace(os.Getenv("BLNK_TRANSFER_API_KEY")),
		BlnkBalanceReadAPIKey:          strings.TrimSpace(os.Getenv("BLNK_BALANCE_READ_API_KEY")),
		BlnkStatementReadAPIKey:        strings.TrimSpace(os.Getenv("BLNK_STATEMENT_READ_API_KEY")),
		WAMomkenBaseURL:                env("WA_MOMKEN_BASE_URL", "https://wa.momken.com"),
		WAMomkenAPIKey:                 strings.TrimSpace(os.Getenv("WA_MOMKEN_API_KEY")),
		PhoneOTPHashSecret:             os.Getenv("PHONE_OTP_HASH_SECRET"),
		AppEnvironment:                 env("APP_ENV", "production"),
		SyntheticFundingEnabled:        syntheticEnabled,
		ReconciliationSchedulerEnabled: schedulerEnabled,
		ReconciliationSchedulerTime:    schedulerTime,
		ReconciliationSchedulerActorID: strings.TrimSpace(os.Getenv("RECONCILIATION_SCHEDULER_ACTOR_ID")),
		BlnkSyntheticFundingAPIKey:     strings.TrimSpace(os.Getenv("BLNK_SYNTHETIC_FUNDING_API_KEY")),
		BlnkSyntheticLedgerID:          os.Getenv("BLNK_SYNTHETIC_LEDGER_ID"),
		BlnkSyntheticSourceBalances:    map[string]string{"YER": os.Getenv("BLNK_SYNTHETIC_SOURCE_YER"), "SAR": os.Getenv("BLNK_SYNTHETIC_SOURCE_SAR"), "USD": os.Getenv("BLNK_SYNTHETIC_SOURCE_USD")},
		ReconciliationDeliveryEnabled:  deliveryEnabled, ReconciliationDeliveryWorkers: deliveryWorkers, ReconciliationDeliveryMaxAttempts: deliveryAttempts,
		SMTPHost: strings.TrimSpace(os.Getenv("SMTP_HOST")), SMTPPort: smtpPort, SMTPUsername: os.Getenv("SMTP_USERNAME"), SMTPPassword: os.Getenv("SMTP_PASSWORD"), SMTPFrom: strings.TrimSpace(os.Getenv("SMTP_FROM")), WebhookHMACSecret: os.Getenv("WEBHOOK_HMAC_SECRET"),
		KYCDataEncryptionKey: strings.TrimSpace(os.Getenv("KYC_DATA_ENCRYPTION_KEY")),
		KYCIdentityHMACSecret: strings.TrimSpace(os.Getenv("KYC_IDENTITY_HMAC_SECRET")),
		EvidenceStorageEnabled: evidenceEnabled,
		EvidenceS3Endpoint: strings.TrimSpace(os.Getenv("KYC_EVIDENCE_S3_ENDPOINT")),
		EvidenceS3Region: strings.TrimSpace(os.Getenv("KYC_EVIDENCE_S3_REGION")),
		EvidenceS3Bucket: strings.TrimSpace(os.Getenv("KYC_EVIDENCE_S3_BUCKET")),
		EvidenceS3AccessKeyID: strings.TrimSpace(os.Getenv("KYC_EVIDENCE_S3_ACCESS_KEY_ID")),
		EvidenceS3SecretAccessKey: os.Getenv("KYC_EVIDENCE_S3_SECRET_ACCESS_KEY"),
		EvidenceS3PathStyle: evidencePathStyle,
		EvidenceS3KMSKeyID: strings.TrimSpace(os.Getenv("KYC_EVIDENCE_S3_KMS_KEY_ID")),
		EvidenceUploadURLTTL: time.Duration(evidenceUploadTTL) * time.Second,
		EvidenceDownloadURLTTL: time.Duration(evidenceDownloadTTL) * time.Second,
	}
	if cfg.ReconciliationSchedulerEnabled {
		if cfg.ReconciliationSchedulerActorID == "" {
			return Config{}, fmt.Errorf("RECONCILIATION_SCHEDULER_ACTOR_ID is required when scheduler is enabled")
		}
		if cfg.BlnkTransferAPIKey == "" {
			return Config{}, fmt.Errorf("daily reconciliation scheduler requires BLNK_TRANSFER_API_KEY")
		}
	}
	smtpAny := cfg.SMTPHost != "" || cfg.SMTPUsername != "" || cfg.SMTPPassword != "" || cfg.SMTPFrom != ""
	if smtpAny && (cfg.SMTPHost == "" || cfg.SMTPUsername == "" || cfg.SMTPPassword == "" || cfg.SMTPFrom == "") {
		return Config{}, fmt.Errorf("SMTP_HOST, SMTP_USERNAME, SMTP_PASSWORD, and SMTP_FROM must be configured together")
	}
	if (cfg.KYCDataEncryptionKey == "") != (cfg.KYCIdentityHMACSecret == "") {
		return Config{}, fmt.Errorf("KYC_DATA_ENCRYPTION_KEY and KYC_IDENTITY_HMAC_SECRET must be configured together")
	}
	if cfg.KYCDataEncryptionKey != "" && (len(cfg.KYCDataEncryptionKey) < 32 || len(cfg.KYCIdentityHMACSecret) < 32) {
		return Config{}, fmt.Errorf("KYC secrets must contain at least 32 characters")
	}
	evidenceConfigValues := []string{cfg.EvidenceS3Endpoint, cfg.EvidenceS3Region, cfg.EvidenceS3Bucket, cfg.EvidenceS3AccessKeyID, cfg.EvidenceS3SecretAccessKey}
	evidenceAny := false
	evidenceComplete := true
	for _, value := range evidenceConfigValues {
		if value != "" { evidenceAny = true } else { evidenceComplete = false }
	}
	if evidenceAny && !evidenceComplete {
		return Config{}, fmt.Errorf("KYC evidence S3 endpoint, region, bucket, access key, and secret key must be configured together")
	}
	if cfg.EvidenceStorageEnabled && !evidenceComplete {
		return Config{}, fmt.Errorf("KYC_EVIDENCE_S3_ENABLED requires complete S3 storage configuration")
	}
	if cfg.EvidenceStorageEnabled {
		if cfg.AppEnvironment == "production" && !strings.HasPrefix(strings.ToLower(cfg.EvidenceS3Endpoint), "https://") {
			return Config{}, fmt.Errorf("KYC evidence S3 endpoint must use HTTPS in production")
		}
		if cfg.EvidenceUploadURLTTL <= 0 || cfg.EvidenceDownloadURLTTL <= 0 {
			return Config{}, fmt.Errorf("KYC evidence presigned URL TTL configuration is invalid")
		}
	}
	if cfg.WebhookHMACSecret != "" && len(cfg.WebhookHMACSecret) < 32 {
		return Config{}, fmt.Errorf("WEBHOOK_HMAC_SECRET must contain at least 32 characters")
	}
	if cfg.ReconciliationDeliveryEnabled && cfg.WAMomkenAPIKey == "" && !smtpAny && cfg.WebhookHMACSecret == "" {
		return Config{}, fmt.Errorf("reconciliation delivery requires at least one configured provider")
	}
	if cfg.ReconciliationDeliveryEnabled && cfg.BlnkTransferAPIKey == "" {
		return Config{}, fmt.Errorf("reconciliation delivery requires BLNK_TRANSFER_API_KEY")
	}
	if cfg.AppDatabaseURL == "" {
		return Config{}, fmt.Errorf("APP_DATABASE_URL is required")
	}
	if (cfg.BlnkBaseURL == "") != (cfg.BlnkCustomerLedgerID == "") {
		return Config{}, fmt.Errorf("BLNK_BASE_URL and BLNK_CUSTOMER_LEDGER_ID must be configured together")
	}
	if (cfg.BlnkProvisioningAPIKey != "" || cfg.BlnkTransferAPIKey != "" || cfg.BlnkBalanceReadAPIKey != "" || cfg.BlnkStatementReadAPIKey != "") && cfg.BlnkBaseURL == "" {
		return Config{}, fmt.Errorf("Blnk API keys require BLNK_BASE_URL and BLNK_CUSTOMER_LEDGER_ID")
	}
	if cfg.BlnkTransferAPIKey != "" && (cfg.BlnkTransferAPIKey == cfg.BlnkProvisioningAPIKey || cfg.BlnkTransferAPIKey == cfg.BlnkSyntheticFundingAPIKey || cfg.BlnkTransferAPIKey == cfg.BlnkBalanceReadAPIKey) {
		return Config{}, fmt.Errorf("wallet transfers require a dedicated Blnk API key")
	}
	if cfg.BlnkBalanceReadAPIKey != "" && (cfg.BlnkBalanceReadAPIKey == cfg.BlnkProvisioningAPIKey || cfg.BlnkBalanceReadAPIKey == cfg.BlnkSyntheticFundingAPIKey || cfg.BlnkBalanceReadAPIKey == cfg.BlnkTransferAPIKey) {
		return Config{}, fmt.Errorf("wallet balance reads require a dedicated read-only Blnk API key")
	}
	if cfg.BlnkStatementReadAPIKey != "" && (cfg.BlnkStatementReadAPIKey == cfg.BlnkProvisioningAPIKey || cfg.BlnkStatementReadAPIKey == cfg.BlnkSyntheticFundingAPIKey || cfg.BlnkStatementReadAPIKey == cfg.BlnkTransferAPIKey || cfg.BlnkStatementReadAPIKey == cfg.BlnkBalanceReadAPIKey) {
		return Config{}, fmt.Errorf("wallet statement transaction reads require a dedicated read-only Blnk API key")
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

