package reconciliation

import (
	"context"
	"errors"
)

var ErrPreviewUnavailable = errors.New("reconciliation preview unavailable")

type ApplicationSource interface {
	ListApplicationRecords(context.Context, int) ([]Record, error)
}
type LedgerSource interface {
	ListLedgerRecords(context.Context, int, int) ([]LedgerRecord, bool, error)
}
type Preview struct {
	Complete               bool     `json:"complete"`
	ApplicationRecordCount int      `json:"application_record_count"`
	LedgerRecordCount      int      `json:"ledger_record_count"`
	Findings               []Result `json:"findings"`
	Scope                  string   `json:"scope"`
	CompletenessNote       string   `json:"completeness_note"`
}
type PreviewService struct {
	app    ApplicationSource
	ledger LedgerSource
}

func NewPreviewService(app ApplicationSource, ledger LedgerSource) *PreviewService {
	return &PreviewService{app: app, ledger: ledger}
}
func (s *PreviewService) Preview(ctx context.Context) (Preview, error) {
	if s == nil || s.app == nil || s.ledger == nil {
		return Preview{}, ErrPreviewUnavailable
	}
	app, err := s.app.ListApplicationRecords(ctx, 5000)
	if err != nil {
		return Preview{}, ErrPreviewUnavailable
	}
	ledger, complete, err := s.ledger.ListLedgerRecords(ctx, 100, 50)
	if err != nil {
		return Preview{}, ErrPreviewUnavailable
	}
	findings := Match(app, ledger)
	if !complete {
		filtered := findings[:0]
		for _, finding := range findings {
			if finding.Finding != FindingMissingLedger && finding.Finding != FindingMissingApplication {
				filtered = append(filtered, finding)
			}
		}
		findings = filtered
	}
	return Preview{Complete: false, ApplicationRecordCount: len(app), LedgerRecordCount: len(ledger), Findings: findings, Scope: "wallet_transfers_synthetic_funding_merchant_purchases_fee_allocations_and_refunds_vs_blnk_extract", CompletenessNote: completenessNote(complete)}, nil
}

func completenessNote(ledgerExtractComplete bool) string {
	if !ledgerExtractComplete {
		return "Blnk extract reached its safety page limit; results are partial. This preview compares internal wallet transfers, synthetic funding, merchant purchases and purchase refunds including exact fee distributions against the bounded Blnk ledger extract. Other application posting classes are not yet covered; this is not a complete ledger reconciliation or financial-close report."
	}
	return "Blnk extract completed within the safety page limit. Application scope is internal wallet transfers, synthetic funding, merchant purchases, and merchant purchase refunds. Other application posting classes remain outside the application extract; this is not a complete ledger reconciliation or financial-close report."
}
