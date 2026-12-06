package reconciliation

import "testing"

func TestMatchDetectsMissingLedgerTransaction(t *testing.T) {
	result := Match([]Record{{Reference: "wallet-transfer-1", Amount: "1250", Precision: 2, Currency: "YER", Source: "src", Destination: "dst", Status: "applied"}}, nil)
	if len(result) != 1 || result[0].Finding != FindingMissingLedger {
		t.Fatalf("expected missing ledger finding, got %#v", result)
	}
}

func TestMatchDetectsDuplicateLedgerReferences(t *testing.T) {
	record := Record{Reference: "wallet-transfer-2", Amount: "500", Precision: 2, Currency: "USD", Source: "src", Destination: "dst", Status: "applied"}
	ledger := []LedgerRecord{{Reference: record.Reference, Amount: "500", Precision: 2, Currency: "USD", Source: "src", Destination: "dst", Status: "APPLIED"}, {Reference: record.Reference, Amount: "500", Precision: 2, Currency: "USD", Source: "src", Destination: "dst", Status: "APPLIED"}}
	result := Match([]Record{record}, ledger)
	if len(result) != 1 || result[0].Finding != FindingDuplicateLedger {
		t.Fatalf("expected duplicate ledger finding, got %#v", result)
	}
}

func TestMatchDetectsAmountAndCurrencyMismatch(t *testing.T) {
	record := Record{Reference: "wallet-transfer-3", Amount: "500", Precision: 2, Currency: "USD", Source: "src", Destination: "dst", Status: "applied"}
	ledger := []LedgerRecord{{Reference: record.Reference, Amount: "501", Precision: 2, Currency: "SAR", Source: "src", Destination: "dst", Status: "APPLIED"}}
	result := Match([]Record{record}, ledger)
	if len(result) != 2 || result[0].Finding != FindingAmountMismatch || result[1].Finding != FindingCurrencyMismatch {
		t.Fatalf("expected amount and currency mismatch, got %#v", result)
	}
}

func TestMatchDetectsMissingApplicationRecord(t *testing.T) {
	ledger := []LedgerRecord{{Reference: "wallet-transfer-4", Amount: "99", Precision: 2, Currency: "SAR", Source: "src", Destination: "dst", Status: "APPLIED"}}
	result := Match(nil, ledger)
	if len(result) != 1 || result[0].Finding != FindingMissingApplication {
		t.Fatalf("expected missing application finding, got %#v", result)
	}
}

func TestMatchRejectsAmbiguousDuplicateApplicationReferences(t *testing.T) {
	record := Record{Reference: "same-ref", Amount: "1", Precision: 2, Currency: "YER", Source: "a", Destination: "b", Status: "applied"}
	result := Match([]Record{record, record}, nil)
	if len(result) != 1 || result[0].Finding != FindingDuplicateApplication {
		t.Fatalf("expected duplicate application finding, got %#v", result)
	}
}

func TestMatchReportsInvalidReferencesInsteadOfSilentlyDroppingRows(t *testing.T) {
	result := Match([]Record{{Amount: "10", Precision: 2, Currency: "YER"}}, nil)
	if len(result) != 1 || result[0].Finding != FindingInvalidReference {
		t.Fatalf("expected invalid reference finding, got %#v", result)
	}
}

func TestMatchReportsPrecisionMismatch(t *testing.T) {
	a := Record{Reference: "wallet-transfer-5", Amount: "1000", Precision: 2, Currency: "YER", Source: "src", Destination: "dst", Status: "applied"}
	b := LedgerRecord{Reference: a.Reference, Amount: "1000", Precision: 3, Currency: "YER", Source: "src", Destination: "dst", Status: "APPLIED"}
	result := Match([]Record{a}, []LedgerRecord{b})
	if len(result) != 1 || result[0].Finding != FindingPrecisionMismatch {
		t.Fatalf("expected precision mismatch, got %#v", result)
	}
}
