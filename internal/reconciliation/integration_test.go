package reconciliation

import (
	"context"
	"testing"
)

type fakeSource struct {
	records []Record
	err     error
}

func (f fakeSource) ListApplicationRecords(context.Context, int) ([]Record, error) {
	return f.records, f.err
}

type fakeLedger struct {
	records  []LedgerRecord
	complete bool
	err      error
}

func (f fakeLedger) ListLedgerRecords(context.Context, int, int) ([]LedgerRecord, bool, error) {
	return f.records, f.complete, f.err
}

func TestPreviewIsExplicitlyIncompleteForPartialLedgerExtract(t *testing.T) {
	svc := NewPreviewService(fakeSource{records: []Record{{Reference: "r1", Amount: "100", Precision: 2, Currency: "YER", Source: "s", Destination: "d", Status: "applied"}}}, fakeLedger{complete: false})
	preview, err := svc.Preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if preview.Complete {
		t.Fatal("partial ledger extract must not be marked complete")
	}
	if len(preview.Findings) != 0 {
		t.Fatalf("partial extract must not assert missing ledger records: %#v", preview.Findings)
	}
}

func TestPreviewMatchesExtractsWithoutMutatingSource(t *testing.T) {
	app := []Record{{Reference: "r1", Amount: "100", Precision: 2, Currency: "YER", Source: "s", Destination: "d", Status: "applied"}}
	blnk := []LedgerRecord{{Reference: "r1", Amount: "100", Precision: 2, Currency: "YER", Source: "s", Destination: "d", Status: "APPLIED"}}
	svc := NewPreviewService(fakeSource{records: app}, fakeLedger{records: blnk, complete: true})
	preview, err := svc.Preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if preview.Complete || len(preview.Findings) != 0 {
		t.Fatalf("unexpected preview: %#v", preview)
	}
	if app[0].Status != "applied" {
		t.Fatal("preview mutated source records")
	}
}

func TestPreviewSuppressesBothMissingSidesWhenLedgerExtractIsPartial(t *testing.T) {
	app := []Record{{Reference: "wallet_a", Amount: "100", Precision: 2, Currency: "YER", Source: "s", Destination: "d", Status: "applied"}}
	ledger := []LedgerRecord{{Reference: "wallet_b", Amount: "200", Precision: 2, Currency: "YER", Source: "s", Destination: "d", Status: "APPLIED"}}
	svc := NewPreviewService(fakeSource{records: app}, fakeLedger{records: ledger, complete: false})
	preview, err := svc.Preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range preview.Findings {
		if finding.Finding == FindingMissingLedger || finding.Finding == FindingMissingApplication {
			t.Fatalf("partial extract produced unsupported missing-side conclusion: %#v", finding)
		}
	}
}
