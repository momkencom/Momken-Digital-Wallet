package reconciliation

import (
	"bytes"
	"testing"
)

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

func TestMatchFindingsAreDeterministicallySorted(t *testing.T) {
	app := []Record{{Reference: "z", Amount: "10", Precision: 2, Currency: "YER", Source: "s", Destination: "d", Status: "applied"}, {Reference: "a", Amount: "10", Precision: 2, Currency: "YER", Source: "s", Destination: "d", Status: "applied"}}
	got := Match(app, nil)
	if len(got) != 2 || got[0].Reference != "a" || got[1].Reference != "z" {
		t.Fatalf("findings not sorted: %#v", got)
	}
}

func TestWriteCSVContainsOnlyReferenceAndFinding(t *testing.T) {
	var out bytes.Buffer
	preview := Preview{Findings: []Result{{Reference: "synthetic_abc", Finding: FindingAmountMismatch}}}
	if err := WriteCSV(&out, preview); err != nil {
		t.Fatal(err)
	}
	want := "reference,finding\nsynthetic_abc,amount_mismatch\n"
	if out.String() != want {
		t.Fatalf("unexpected CSV: %q", out.String())
	}
}

func TestMatchCarriesCurrencyAndStatusIntoFinding(t *testing.T) {
	result := Match([]Record{{Reference: "wallet-a", Amount: "1", Precision: 2, Currency: "yer", Status: "APPLIED"}}, nil)
	if len(result) != 1 || result[0].Currency != "YER" || result[0].Status != "applied" {
		t.Fatalf("finding dimensions missing or not normalized: %#v", result)
	}
}

func TestMatchAcceptsExactMerchantFeeSplitPosting(t *testing.T) {
	app := Record{
		Reference: "purchase-fee-1", Amount: "10000", Precision: 2, Currency: "YER",
		Source: "bln-customer", Destination: "bln-merchant", Status: "applied",
		FeeAmount: "267", MerchantNetAmount: "9733", FeeBalanceID: "bln-platform-fees", FeeSplitSide: "destination",
	}
	ledger := LedgerRecord{
		Reference: app.Reference, Amount: "10000", Precision: 2, Currency: "YER",
		Source: "bln-customer", Status: "APPLIED",
		Destinations: []DestinationLeg{
			{BalanceID: "bln-merchant", PreciseAmount: "9733"},
			{BalanceID: "bln-platform-fees", PreciseAmount: "267"},
		},
	}
	if got := Match([]Record{app}, []LedgerRecord{ledger}); len(got) != 0 {
		t.Fatalf("exact merchant fee split should reconcile: %#v", got)
	}
}

func TestMatchDetectsMerchantFeeSplitDestinationOrAllocationMismatch(t *testing.T) {
	app := Record{
		Reference: "purchase-fee-2", Amount: "10000", Precision: 2, Currency: "YER",
		Source: "bln-customer", Destination: "bln-merchant", Status: "applied",
		FeeAmount: "267", MerchantNetAmount: "9733", FeeBalanceID: "bln-platform-fees",
	}
	ledger := LedgerRecord{
		Reference: app.Reference, Amount: "10000", Precision: 2, Currency: "YER",
		Source: "bln-customer", Status: "APPLIED",
		Destinations: []DestinationLeg{
			{BalanceID: "bln-merchant", PreciseAmount: "9700"},
			{BalanceID: "bln-platform-fees", PreciseAmount: "300"},
		},
	}
	got := Match([]Record{app}, []LedgerRecord{ledger})
	if len(got) != 1 || got[0].Finding != FindingDestinationMismatch {
		t.Fatalf("fee allocation mismatch must be detected: %#v", got)
	}
}

func TestMatchAcceptsExactRefundFeeSourceSplitPosting(t *testing.T) {
	app := Record{
		Reference: "purchase_refund_fee", Amount: "6000", Precision: 2, Currency: "YER",
		Source: "bln-merchant", Destination: "bln-customer", Status: "applied",
		FeeAmount: "160", MerchantNetAmount: "5840", FeeBalanceID: "bln-platform-fees", FeeSplitSide: "source",
	}
	ledger := LedgerRecord{
		Reference: app.Reference, Amount: "6000", Precision: 2, Currency: "YER",
		Destination: "bln-customer", Status: "APPLIED",
		Sources: []DestinationLeg{
			{BalanceID: "bln-merchant", PreciseAmount: "5840"},
			{BalanceID: "bln-platform-fees", PreciseAmount: "160"},
		},
	}
	if got := Match([]Record{app}, []LedgerRecord{ledger}); len(got) != 0 {
		t.Fatalf("exact refund fee source split should reconcile: %#v", got)
	}
}
