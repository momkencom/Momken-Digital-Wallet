package config

import (
	"fmt"
	"os"
	"strconv"
)

type Config struct {
	HTTPAddress    string
	AppDatabaseURL string
	RedisAddress   string
	RedisPassword  string
	RedisDB        int
}

func Load() (Config, error) {
	redisDB, err := strconv.Atoi(env("REDIS_DB", "1"))
	if err != nil || redisDB < 0 {
		return Config{}, fmt.Errorf("REDIS_DB must be a non-negative integer")
	}
	cfg := Config{HTTPAddress: env("HTTP_ADDRESS", ":8080"), AppDatabaseURL: os.Getenv("APP_DATABASE_URL"), RedisAddress: env("REDIS_ADDRESS", "redis:6379"), RedisPassword: os.Getenv("REDIS_PASSWORD"), RedisDB: redisDB}
	if cfg.AppDatabaseURL == "" {
		return Config{}, fmt.Errorf("APP_DATABASE_URL is required")
	}
	return cfg, nil
}
func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
