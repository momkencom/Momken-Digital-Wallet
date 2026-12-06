package reconciliation

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

type SavedRun struct {
	ID                     string    `json:"id"`
	CreatedBy              string    `json:"created_by"`
	CreatedAt              time.Time `json:"created_at"`
	Complete               bool      `json:"complete"`
	ApplicationRecordCount int       `json:"application_record_count"`
	LedgerRecordCount      int       `json:"ledger_record_count"`
	Scope                  string    `json:"scope"`
	CompletenessNote       string    `json:"completeness_note"`
	Findings               []Result  `json:"findings"`
}

type RunStore interface {
	SaveRun(context.Context, SavedRun) (SavedRun, error)
	ListRuns(context.Context, int) ([]SavedRun, error)
}

type RunService struct {
	preview *PreviewService
	store   RunStore
}

func NewRunService(preview *PreviewService, store RunStore) *RunService {
	return &RunService{preview: preview, store: store}
}
func (s *RunService) Create(ctx context.Context, actor string) (SavedRun, error) {
	if s == nil || s.preview == nil || s.store == nil || actor == "" {
		return SavedRun{}, ErrPreviewUnavailable
	}
	preview, err := s.preview.Preview(ctx)
	if err != nil {
		return SavedRun{}, err
	}
	var raw [16]byte
	if _, err = rand.Read(raw[:]); err != nil {
		return SavedRun{}, err
	}
	now := time.Now().UTC()
	run := SavedRun{ID: hex.EncodeToString(raw[:]), CreatedBy: actor, CreatedAt: now, Complete: preview.Complete, ApplicationRecordCount: preview.ApplicationRecordCount, LedgerRecordCount: preview.LedgerRecordCount, Scope: preview.Scope, CompletenessNote: preview.CompletenessNote, Findings: preview.Findings}
	saved, err := s.store.SaveRun(ctx, run)
	if err != nil {
		return SavedRun{}, err
	}
	if saved.ID == "" {
		return SavedRun{}, errors.New("reconciliation store returned empty run")
	}
	return saved, nil
}
func (s *RunService) List(ctx context.Context, limit int) ([]SavedRun, error) {
	if s == nil || s.store == nil || limit < 1 || limit > 100 {
		return nil, ErrPreviewUnavailable
	}
	return s.store.ListRuns(ctx, limit)
}
