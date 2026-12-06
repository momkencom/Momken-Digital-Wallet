package reconciliation

import (
	"testing"
	"time"
)

func TestBuildDailyReportGroupsFindingsByCurrencyAndType(t *testing.T) {
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	runs := []SavedRun{{ID: "r1", CreatedAt: day.Add(time.Hour), Complete: false, Findings: []Result{
		{Reference: "a", Finding: FindingMissingLedger, Currency: "YER", Status: "applied"},
		{Reference: "b", Finding: FindingAmountMismatch, Currency: "SAR", Status: "applied"},
		{Reference: "c", Finding: FindingAmountMismatch, Currency: "SAR", Status: "pending"},
	}}}
	got := BuildDailyReport(runs, day)
	if got.RunCount != 1 || got.FindingCount != 3 || got.Complete {
		t.Fatalf("unexpected daily report metadata: %#v", got)
	}
	if len(got.Groups) != 3 || got.Groups[0].Currency != "SAR" || got.Groups[0].Finding != FindingAmountMismatch || got.Groups[0].Status != "applied" || got.Groups[0].Count != 1 {
		t.Fatalf("unexpected sorted groups: %#v", got.Groups)
	}
}

func TestCompareRunsReportsNewAndResolvedFindings(t *testing.T) {
	before := SavedRun{ID: "before", Findings: []Result{{Reference: "a", Finding: FindingAmountMismatch, Currency: "YER"}, {Reference: "b", Finding: FindingMissingLedger, Currency: "SAR"}}}
	after := SavedRun{ID: "after", Findings: []Result{{Reference: "a", Finding: FindingAmountMismatch, Currency: "YER"}, {Reference: "c", Finding: FindingMissingLedger, Currency: "USD"}}}
	got := CompareRuns(before, after)
	if got.AddedCount != 1 || got.ResolvedCount != 1 || got.UnchangedCount != 1 {
		t.Fatalf("unexpected comparison: %#v", got)
	}
}
