package auth

import (
	"testing"
	"time"
)

type phoneRegistrationScanRow struct{}

func (phoneRegistrationScanRow) Scan(dest ...any) error {
	*dest[0].(*string) = "100000000001"
	*dest[1].(**string) = ptrString("+967777454765")
	*dest[2].(**time.Time) = nil
	*dest[3].(**string) = nil
	return nil
}

func ptrString(value string) *string { return &value }

func TestScanPhoneRegistrationResultAllowsNullOptionalColumns(t *testing.T) {
	user, err := scanPhoneRegistrationResult(phoneRegistrationScanRow{}, User{})
	if err != nil {
		t.Fatalf("scan phone registration result: %v", err)
	}
	if user.AccountNumber != "100000000001" || user.PhoneE164 != "+967777454765" {
		t.Fatalf("unexpected required fields: %#v", user)
	}
	if user.PhoneVerifiedAt != nil || user.AlternateNumber != "" {
		t.Fatalf("nullable fields should remain empty before verification: %#v", user)
	}
}
