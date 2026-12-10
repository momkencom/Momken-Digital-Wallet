// Package reconciliation contains deterministic, read-only matching logic for
// application posting records and Blnk ledger transactions.
package reconciliation

import (
	"math/big"
	"sort"
	"strings"
	"time"
)

type Finding string

const (
	FindingMissingLedger        Finding = "missing_ledger_transaction"
	FindingInvalidReference     Finding = "invalid_reference"
	FindingInvalidAmount        Finding = "invalid_amount"
	FindingMissingApplication   Finding = "missing_application_record"
	FindingDuplicateLedger      Finding = "duplicate_ledger_reference"
	FindingDuplicateApplication Finding = "duplicate_application_reference"
	FindingAmountMismatch       Finding = "amount_mismatch"
	FindingPrecisionMismatch    Finding = "precision_mismatch"
	FindingCurrencyMismatch     Finding = "currency_mismatch"
	FindingSourceMismatch       Finding = "source_mismatch"
	FindingDestinationMismatch  Finding = "destination_mismatch"
	FindingStatusMismatch       Finding = "status_mismatch"
)

type Record struct {
	Reference         string
	Amount            string
	Precision         int
	Currency          string
	Source            string
	Destination       string
	Status            string
	FeeAmount         string
	MerchantNetAmount string
	FeeBalanceID      string
	FeeSplitSide      string
}

type DestinationLeg struct {
	BalanceID     string
	PreciseAmount string
}

type LedgerRecord struct {
	Reference    string
	Amount       string
	Precision    int
	Currency     string
	Source       string
	Destination  string
	Destinations []DestinationLeg
	Sources      []DestinationLeg
	Status       string
	CreatedAt    time.Time
}

type Result struct {
	Reference string  `json:"reference"`
	Finding   Finding `json:"finding"`
	Currency  string  `json:"currency,omitempty"`
	Status    string  `json:"status,omitempty"`
}

// Match compares one complete application extract with one complete ledger
// extract. Callers must not label a run complete unless both extracts cover the
// same ledger, time window, and posting classes.
func Match(application []Record, ledger []LedgerRecord) []Result {
	appByRef := make(map[string][]Record)
	ledgerByRef := make(map[string][]LedgerRecord)
	invalid := make([]Result, 0)
	for _, item := range application {
		ref := strings.TrimSpace(item.Reference)
		if ref == "" {
			invalid = append(invalid, Result{Finding: FindingInvalidReference})
			continue
		}
		appByRef[ref] = append(appByRef[ref], item)
	}
	for _, item := range ledger {
		ref := strings.TrimSpace(item.Reference)
		if ref == "" {
			invalid = append(invalid, Result{Finding: FindingInvalidReference})
			continue
		}
		ledgerByRef[ref] = append(ledgerByRef[ref], item)
	}
	refs := make(map[string]struct{}, len(appByRef)+len(ledgerByRef))
	for ref := range appByRef {
		refs[ref] = struct{}{}
	}
	for ref := range ledgerByRef {
		refs[ref] = struct{}{}
	}
	ordered := make([]string, 0, len(refs))
	for ref := range refs {
		ordered = append(ordered, ref)
	}
	sort.Strings(ordered)

	results := append([]Result(nil), invalid...)
	add := func(ref string, finding Finding, currency, status string) {
		results = append(results, Result{Reference: ref, Finding: finding, Currency: strings.ToUpper(strings.TrimSpace(currency)), Status: strings.ToLower(strings.TrimSpace(status))})
	}
	for _, ref := range ordered {
		apps, ledgers := appByRef[ref], ledgerByRef[ref]
		switch {
		case len(apps) > 1:
			add(ref, FindingDuplicateApplication, apps[0].Currency, apps[0].Status)
			continue
		case len(ledgers) > 1:
			add(ref, FindingDuplicateLedger, ledgers[0].Currency, ledgers[0].Status)
			continue
		case len(apps) == 0:
			add(ref, FindingMissingApplication, ledgers[0].Currency, ledgers[0].Status)
			continue
		case len(ledgers) == 0:
			add(ref, FindingMissingLedger, apps[0].Currency, apps[0].Status)
			continue
		}
		a, b := apps[0], ledgers[0]
		if !validInteger(a.Amount) || !validInteger(b.Amount) {
			add(ref, FindingInvalidAmount, a.Currency, a.Status)
		}
		if !sameInteger(a.Amount, b.Amount) {
			add(ref, FindingAmountMismatch, a.Currency, a.Status)
		}
		if a.Precision != b.Precision {
			add(ref, FindingPrecisionMismatch, a.Currency, a.Status)
		}
		if !strings.EqualFold(strings.TrimSpace(a.Currency), strings.TrimSpace(b.Currency)) {
			add(ref, FindingCurrencyMismatch, a.Currency, a.Status)
		}
		if a.FeeSplitSide == "source" {
			if !sourceLegsMatch(a, b) {
				add(ref, FindingSourceMismatch, a.Currency, a.Status)
			}
		} else if a.Source != b.Source {
			add(ref, FindingSourceMismatch, a.Currency, a.Status)
		}
		if a.FeeSplitSide == "source" {
			if a.Destination != b.Destination {
				add(ref, FindingDestinationMismatch, a.Currency, a.Status)
			}
		} else if !destinationsMatch(a, b) {
			add(ref, FindingDestinationMismatch, a.Currency, a.Status)
		}
		if !strings.EqualFold(strings.TrimSpace(a.Status), strings.TrimSpace(b.Status)) {
			add(ref, FindingStatusMismatch, a.Currency, a.Status)
		}
	}
	return results
}

func validInteger(value string) bool {
	_, ok := new(big.Int).SetString(strings.TrimSpace(value), 10)
	return ok
}

func sameInteger(a, b string) bool {
	x, okX := new(big.Int).SetString(strings.TrimSpace(a), 10)
	y, okY := new(big.Int).SetString(strings.TrimSpace(b), 10)
	return okX && okY && x.Cmp(y) == 0
}

func destinationsMatch(application Record, ledger LedgerRecord) bool {
	fee := new(big.Int)
	if application.FeeAmount != "" {
		parsed, ok := new(big.Int).SetString(strings.TrimSpace(application.FeeAmount), 10)
		if !ok || parsed.Sign() < 0 {
			return false
		}
		fee.Set(parsed)
	}
	net := new(big.Int)
	if application.MerchantNetAmount != "" {
		parsed, ok := new(big.Int).SetString(strings.TrimSpace(application.MerchantNetAmount), 10)
		if !ok || parsed.Sign() < 0 {
			return false
		}
		net.Set(parsed)
	} else {
		amount, ok := new(big.Int).SetString(strings.TrimSpace(application.Amount), 10)
		if !ok {
			return false
		}
		net.Set(amount)
	}
	if len(ledger.Destinations) == 0 {
		return fee.Sign() == 0 && application.Destination == ledger.Destination
	}
	expected := map[string]string{application.Destination: net.String()}
	if fee.Sign() > 0 {
		if strings.TrimSpace(application.FeeBalanceID) == "" || application.FeeBalanceID == application.Destination {
			return false
		}
		expected[application.FeeBalanceID] = fee.String()
	}
	if len(expected) != len(ledger.Destinations) {
		return false
	}
	seen := make(map[string]struct{}, len(ledger.Destinations))
	for _, leg := range ledger.Destinations {
		if leg.BalanceID == "" || leg.PreciseAmount == "" {
			return false
		}
		if _, duplicate := seen[leg.BalanceID]; duplicate {
			return false
		}
		seen[leg.BalanceID] = struct{}{}
		expectedAmount, exists := expected[leg.BalanceID]
		if !exists || !sameInteger(expectedAmount, leg.PreciseAmount) {
			return false
		}
	}
	if ledger.Destination != "" && ledger.Destination != application.Destination {
		return false
	}
	return true
}

func sourceLegsMatch(application Record, ledger LedgerRecord) bool {
	fee, ok := new(big.Int).SetString(strings.TrimSpace(application.FeeAmount), 10)
	if !ok || fee.Sign() < 0 {
		return false
	}
	net, ok := new(big.Int).SetString(strings.TrimSpace(application.MerchantNetAmount), 10)
	if !ok || net.Sign() < 0 {
		return false
	}
	if len(ledger.Sources) == 0 {
		return fee.Sign() == 0 && application.Source == ledger.Source
	}
	expected := map[string]string{application.Source: net.String()}
	if fee.Sign() > 0 {
		if strings.TrimSpace(application.FeeBalanceID) == "" || application.FeeBalanceID == application.Source {
			return false
		}
		expected[application.FeeBalanceID] = fee.String()
	}
	if len(expected) != len(ledger.Sources) {
		return false
	}
	seen := make(map[string]struct{}, len(ledger.Sources))
	for _, leg := range ledger.Sources {
		if leg.BalanceID == "" || leg.PreciseAmount == "" {
			return false
		}
		if _, duplicate := seen[leg.BalanceID]; duplicate {
			return false
		}
		seen[leg.BalanceID] = struct{}{}
		expectedAmount, exists := expected[leg.BalanceID]
		if !exists || !sameInteger(expectedAmount, leg.PreciseAmount) {
			return false
		}
	}
	if ledger.Source != "" && ledger.Source != application.Source {
		return false
	}
	return true
}
