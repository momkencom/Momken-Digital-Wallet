package config

import (
	"fmt"
	"os"
	"strconv"
)

type Config struct {
	HTTPAddress            string
	AppDatabaseURL         string
	RedisAddress           string
	RedisPassword          string
	RedisDB                int
	BlnkBaseURL            string
	BlnkCustomerLedgerID   string
	BlnkProvisioningAPIKey string
}

func Load() (Config, error) {
	redisDB, err := strconv.Atoi(env("REDIS_DB", "1"))
	if err != nil || redisDB < 0 {
		return Config{}, fmt.Errorf("REDIS_DB must be a non-negative integer")
	}
	cfg := Config{
		HTTPAddress:            env("HTTP_ADDRESS", ":8080"),
		AppDatabaseURL:         os.Getenv("APP_DATABASE_URL"),
		RedisAddress:           env("REDIS_ADDRESS", "redis:6379"),
		RedisPassword:          os.Getenv("REDIS_PASSWORD"),
		RedisDB:                redisDB,
		BlnkBaseURL:            os.Getenv("BLNK_BASE_URL"),
		BlnkCustomerLedgerID:   os.Getenv("BLNK_CUSTOMER_LEDGER_ID"),
		BlnkProvisioningAPIKey: os.Getenv("BLNK_PROVISIONING_API_KEY"),
	}
	if cfg.AppDatabaseURL == "" {
		return Config{}, fmt.Errorf("APP_DATABASE_URL is required")
	}
	blnkValues := []string{cfg.BlnkBaseURL, cfg.BlnkCustomerLedgerID, cfg.BlnkProvisioningAPIKey}
	present := 0
	for _, value := range blnkValues {
		if value != "" {
			present++
		}
	}
	if present != 0 && present != len(blnkValues) {
		return Config{}, fmt.Errorf("BLNK_BASE_URL, BLNK_CUSTOMER_LEDGER_ID, and BLNK_PROVISIONING_API_KEY must be configured together")
	}
	return cfg, nil
}
func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
