package phoneverification

import (
	"context"
	"errors"
)

// DevelopmentDemoSender never contacts an external provider. Its use is gated
// by config.Load, which permits demo mode only in APP_ENV=development.
type DevelopmentDemoSender struct {
	code string
}

func NewDevelopmentDemoSender(code string) *DevelopmentDemoSender {
	return &DevelopmentDemoSender{code: code}
}

func (s *DevelopmentDemoSender) DevelopmentOTPCode() string {
	if s == nil {
		return ""
	}
	return s.code
}

func (s *DevelopmentDemoSender) SendOTP(_ context.Context, _ string, _ string) (string, error) {
	if s == nil || !isSixDigitCode(s.code) {
		return "", errors.New("development demo OTP is not configured")
	}
	return "development-demo", nil
}
