package reconciliation

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"time"
)

type AlertSeverity string
type AlertState string

const (
	AlertCritical     AlertSeverity = "critical"
	AlertHigh         AlertSeverity = "high"
	AlertMedium       AlertSeverity = "medium"
	AlertOpen         AlertState    = "open"
	AlertAcknowledged AlertState    = "acknowledged"
)

type AlertPolicy struct {
	Finding     Finding       `json:"finding"`
	Severity    AlertSeverity `json:"severity"`
	Enabled     bool          `json:"enabled"`
	Description string        `json:"description"`
}

var defaultAlertPolicy = map[Finding]AlertPolicy{
	FindingMissingLedger:        {Finding: FindingMissingLedger, Severity: AlertCritical, Enabled: true, Description: "Application transfer has no matching ledger transaction."},
	FindingInvalidReference:     {Finding: FindingInvalidReference, Severity: AlertCritical, Enabled: true, Description: "A reconciliation record has no valid reference."},
	FindingInvalidAmount:        {Finding: FindingInvalidAmount, Severity: AlertCritical, Enabled: true, Description: "A reconciliation amount is not a valid integer."},
	FindingDuplicateLedger:      {Finding: FindingDuplicateLedger, Severity: AlertCritical, Enabled: true, Description: "Multiple ledger records share a reference."},
	FindingDuplicateApplication: {Finding: FindingDuplicateApplication, Severity: AlertCritical, Enabled: true, Description: "Multiple application records share a reference."},
	FindingAmountMismatch:       {Finding: FindingAmountMismatch, Severity: AlertCritical, Enabled: true, Description: "Application and ledger amounts differ."},
	FindingCurrencyMismatch:     {Finding: FindingCurrencyMismatch, Severity: AlertCritical, Enabled: true, Description: "Application and ledger currencies differ."},
	FindingPrecisionMismatch:    {Finding: FindingPrecisionMismatch, Severity: AlertHigh, Enabled: true, Description: "Application and ledger currency precision differ."},
	FindingSourceMismatch:       {Finding: FindingSourceMismatch, Severity: AlertHigh, Enabled: true, Description: "Application and ledger source accounts differ."},
	FindingDestinationMismatch:  {Finding: FindingDestinationMismatch, Severity: AlertHigh, Enabled: true, Description: "Application and ledger destination accounts differ."},
	FindingStatusMismatch:       {Finding: FindingStatusMismatch, Severity: AlertHigh, Enabled: true, Description: "Application and ledger statuses differ."},
	FindingMissingApplication:   {Finding: FindingMissingApplication, Severity: AlertMedium, Enabled: true, Description: "Ledger transaction has no matching application record."},
}

type Alert struct {
	ID             string        `json:"id"`
	RunID          string        `json:"run_id"`
	Reference      string        `json:"reference"`
	Finding        Finding       `json:"finding"`
	Currency       string        `json:"currency,omitempty"`
	Status         string        `json:"status,omitempty"`
	Severity       AlertSeverity `json:"severity"`
	State          AlertState    `json:"state"`
	DeliveryStatus string        `json:"delivery_status"`
	CreatedAt      time.Time     `json:"created_at"`
	AcknowledgedBy string        `json:"acknowledged_by,omitempty"`
	AcknowledgedAt *time.Time    `json:"acknowledged_at,omitempty"`
}
type AlertFilter struct {
	Severity AlertSeverity
	State    AlertState
}

func NormalizeAlertFilter(severity, state string) (AlertFilter, error) {
	f := AlertFilter{Severity: AlertSeverity(strings.ToLower(strings.TrimSpace(severity))), State: AlertState(strings.ToLower(strings.TrimSpace(state)))}
	if f.Severity != "" && f.Severity != AlertCritical && f.Severity != AlertHigh && f.Severity != AlertMedium {
		return AlertFilter{}, errors.New("invalid alert severity")
	}
	if f.State != "" && f.State != AlertOpen && f.State != AlertAcknowledged {
		return AlertFilter{}, errors.New("invalid alert state")
	}
	return f, nil
}
func BuildAlerts(run SavedRun) []Alert {
	out := make([]Alert, 0, len(run.Findings))
	seen := make(map[string]bool)
	for _, finding := range run.Findings {
		policy, ok := defaultAlertPolicy[finding.Finding]
		if !ok || !policy.Enabled {
			continue
		}
		key := finding.Reference + "\x00" + string(finding.Finding)
		if seen[key] {
			continue
		}
		seen[key] = true
		sum := sha256.Sum256([]byte(run.ID + "\x00" + finding.Reference + "\x00" + string(finding.Finding)))
		out = append(out, Alert{ID: hex.EncodeToString(sum[:16]), RunID: run.ID, Reference: finding.Reference, Finding: finding.Finding, Currency: finding.Currency, Status: finding.Status, Severity: policy.Severity, State: AlertOpen, DeliveryStatus: "not_configured", CreatedAt: run.CreatedAt})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func AlertPolicies() []AlertPolicy {
	out := make([]AlertPolicy, 0, len(defaultAlertPolicy))
	for _, p := range defaultAlertPolicy {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Finding < out[j].Finding })
	return out
}
