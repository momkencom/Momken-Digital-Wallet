// Package reconciliation contains deterministic, read-only matching logic for
// application posting records and Blnk ledger transactions.
package reconciliation

import (
	"math/big"
	"sort"
	"strings"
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
	Reference   string
	Amount      string
	Precision   int
	Currency    string
	Source      string
	Destination string
	Status      string
}

type LedgerRecord struct {
	Reference   string
	Amount      string
	Precision   int
	Currency    string
	Source      string
	Destination string
	Status      string
}

type Result struct {
	Reference string  `json:"reference"`
	Finding   Finding `json:"finding"`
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
	add := func(ref string, finding Finding) { results = append(results, Result{Reference: ref, Finding: finding}) }
	for _, ref := range ordered {
		apps, ledgers := appByRef[ref], ledgerByRef[ref]
		switch {
		case len(apps) > 1:
			add(ref, FindingDuplicateApplication)
			continue
		case len(ledgers) > 1:
			add(ref, FindingDuplicateLedger)
			continue
		case len(apps) == 0:
			add(ref, FindingMissingApplication)
			continue
		case len(ledgers) == 0:
			add(ref, FindingMissingLedger)
			continue
		}
		a, b := apps[0], ledgers[0]
		if !validInteger(a.Amount) || !validInteger(b.Amount) {
			add(ref, FindingInvalidAmount)
		}
		if !sameInteger(a.Amount, b.Amount) {
			add(ref, FindingAmountMismatch)
		}
		if a.Precision != b.Precision {
			add(ref, FindingPrecisionMismatch)
		}
		if !strings.EqualFold(strings.TrimSpace(a.Currency), strings.TrimSpace(b.Currency)) {
			add(ref, FindingCurrencyMismatch)
		}
		if a.Source != b.Source {
			add(ref, FindingSourceMismatch)
		}
		if a.Destination != b.Destination {
			add(ref, FindingDestinationMismatch)
		}
		if !strings.EqualFold(strings.TrimSpace(a.Status), strings.TrimSpace(b.Status)) {
			add(ref, FindingStatusMismatch)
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
