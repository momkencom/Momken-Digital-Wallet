package config

import "testing"

func setTestingAPIEnvironment(t *testing.T, environment string) {
 t.Helper()
 t.Setenv("APP_DATABASE_URL", "postgres://wallet:secret@localhost/wallet?sslmode=disable")
 t.Setenv("APP_ENV", environment)
 t.Setenv("PHONE_OTP_DEMO_ENABLED", "true")
 t.Setenv("PHONE_OTP_HASH_SECRET", "0123456789abcdef0123456789abcdef")
 t.Setenv("PHONE_OTP_DEMO_CODE", "246810")
 t.Setenv("TESTING_API_ENABLED", "true")
 t.Setenv("TESTING_API_TOKEN", "0123456789abcdef0123456789abcdef")
}

func TestTestingAPIRequiresDevelopmentAndDemoOTP(t *testing.T) {
 setTestingAPIEnvironment(t, "production")
 if _, err := Load(); err == nil { t.Fatal("testing API must be rejected outside development") }
}

func TestTestingAPIAcceptsProtectedDevelopmentConfiguration(t *testing.T) {
 setTestingAPIEnvironment(t, "development")
 cfg, err := Load()
 if err != nil { t.Fatal(err) }
 if !cfg.TestingAPIEnabled || len(cfg.TestingAPIToken) < 32 { t.Fatal("testing API configuration was not loaded") }
}

func TestTestingAPITokenCannotBeSetWhenFeatureIsDisabled(t *testing.T) {
 setTestingAPIEnvironment(t, "development")
 t.Setenv("TESTING_API_ENABLED", "false")
 if _, err := Load(); err == nil { t.Fatal("unused testing token must be rejected") }
}
