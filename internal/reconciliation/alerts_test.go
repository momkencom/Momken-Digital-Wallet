package reconciliation

import "testing"

func TestAlertPolicyAssignsSeverityToEveryFinding(t *testing.T) {
	findings := []Finding{FindingMissingLedger, FindingInvalidReference, FindingInvalidAmount, FindingMissingApplication, FindingDuplicateLedger, FindingDuplicateApplication, FindingAmountMismatch, FindingPrecisionMismatch, FindingCurrencyMismatch, FindingSourceMismatch, FindingDestinationMismatch, FindingStatusMismatch}
	for _, finding := range findings {
		policy, ok := defaultAlertPolicy[finding]
		if !ok || (policy.Severity != AlertCritical && policy.Severity != AlertHigh && policy.Severity != AlertMedium) {
			t.Fatalf("finding %q has no valid alert policy", finding)
		}
	}
}

func TestBuildAlertsUsesStableIDsAndPreservesFindingDimensions(t *testing.T) {
	run := SavedRun{ID: "run-1", Findings: []Result{{Reference: "transfer-1", Finding: FindingAmountMismatch, Currency: "YER", Status: "applied"}}}
	first := BuildAlerts(run)
	second := BuildAlerts(run)
	if len(first) != 1 || first[0].ID == "" || first[0].ID != second[0].ID {
		t.Fatalf("alert ID is not deterministic: %#v %#v", first, second)
	}
	if first[0].Severity != AlertCritical || first[0].Currency != "YER" || first[0].Status != "applied" || first[0].State != AlertOpen || first[0].DeliveryStatus != "not_configured" {
		t.Fatalf("unexpected alert: %#v", first[0])
	}
}

func TestAlertListFilterRejectsUnknownSeverityAndState(t *testing.T) {
	if _, err := NormalizeAlertFilter("urgent", "open"); err == nil {
		t.Fatal("unknown severity accepted")
	}
	if _, err := NormalizeAlertFilter("critical", "closed"); err == nil {
		t.Fatal("unknown state accepted")
	}
	filter, err := NormalizeAlertFilter("CRITICAL", "OPEN")
	if err != nil || filter.Severity != AlertCritical || filter.State != AlertOpen {
		t.Fatalf("filter normalization failed: %#v %v", filter, err)
	}
}

func TestBuildAlertsDeduplicatesRepeatedFindingIdentity(t *testing.T) {
	run := SavedRun{ID: "run-2", Findings: []Result{{Reference: "x", Finding: FindingMissingLedger}, {Reference: "x", Finding: FindingMissingLedger}}}
	if got := BuildAlerts(run); len(got) != 1 {
		t.Fatalf("expected one alert for a repeated finding identity, got %d", len(got))
	}
}
