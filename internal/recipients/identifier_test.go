package recipients

import "testing"

func TestNormalizeYemenMobileFormats(t *testing.T) {
	for _, input := range []string{"712345678", "+967712345678", "967712345678", "00967712345678", "٧١٢٣٤٥٦٧٨", "۷۱۲۳۴۵۶۷۸"} {
		got, err := NormalizeIdentifier(input)
		if err != nil {
			t.Fatalf("NormalizeIdentifier(%q): %v", input, err)
		}
		if got.Type != IdentifierMobile || got.Value != "+967712345678" {
			t.Fatalf("unexpected normalized identifier for %q: %+v", input, got)
		}
	}
}

func TestNormalizeAccountNumber(t *testing.T) {
	got, err := NormalizeIdentifier(" 1234-5678-9012 ")
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != IdentifierAccount || got.Value != "123456789012" {
		t.Fatalf("unexpected account identifier: %+v", got)
	}
}

func TestNormalizeTenDigitAlternateNumber(t *testing.T) {
	got, err := NormalizeIdentifier("1234567890")
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != IdentifierAlias || got.Value != "1234567890" {
		t.Fatalf("unexpected alias identifier: %+v", got)
	}
}

func TestNormalizeWalletID(t *testing.T) {
	got, err := NormalizeIdentifier("wlt_Abcdefghijklmnop")
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != IdentifierWallet || got.Value != "wlt_Abcdefghijklmnop" {
		t.Fatalf("unexpected wallet identifier: %+v", got)
	}
}

func TestNormalizeRejectsInvalidOrAmbiguousNumbers(t *testing.T) {
	for _, input := range []string{"123456789", "612345678", "+967612345678", "12345", "123456789012345678901", ""} {
		if _, err := NormalizeIdentifier(input); err == nil {
			t.Errorf("expected %q to be rejected", input)
		}
	}
}

func TestNormalizeYemenLoginPhone(t *testing.T) {
	got, err := NormalizeYemenLoginPhone("777454765")
	if err != nil {
		t.Fatalf("valid local phone rejected: %v", err)
	}
	if got != "+967777454765" {
		t.Fatalf("got %q, want %q", got, "+967777454765")
	}
}

func TestNormalizeYemenLoginPhoneRejectsNonLocalInput(t *testing.T) {
	for _, input := range []string{
		"77745476",
		"7774547650",
		"677454765",
		"+967777454765",
		"967777454765",
		"777 454765",
		"٧٧٧٤٥٤٧٦٥",
	} {
		if _, err := NormalizeYemenLoginPhone(input); err == nil {
			t.Errorf("expected %q to be rejected", input)
		}
	}
}
