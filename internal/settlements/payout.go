package settlements

import (
	"context"
	"errors"
	"strings"
)

var (
	ErrPayoutNotEligible       = errors.New("merchant settlement is not eligible for payout")
	ErrPayoutExecutionDisabled = errors.New("merchant payout execution is disabled")
	ErrPayoutSelfApproval      = errors.New("payout maker cannot approve their own request")
)

// Execution remains deliberately disabled: the provider adapter and verified beneficiary onboarding
// must be independently approved before any external transfer can be initiated.
const payoutExecutionEnabled = false

type CreatePayoutRequest struct {
	ActorID              string
	BatchID              string
	BeneficiaryReference string
	IdempotencyKey       string
}

type PayoutEligibility struct {
	BatchStatus                string
	LatestReconciliationStatus string
	BeneficiaryStatus          string
	BeneficiaryMerchantID      string
	BatchMerchantID            string
}

type Payout struct {
	ID                   string `json:"id"`
	BatchID              string `json:"batch_id"`
	MerchantUserID       string `json:"merchant_user_id"`
	BeneficiaryReference string `json:"beneficiary_reference"`
	Currency             string `json:"currency"`
	Amount               string `json:"amount"`
	AmountPrecision      int64  `json:"amount_precision"`
	ReconciliationRunID  string `json:"reconciliation_run_id"`
	Status               string `json:"status"`
	CreatedBy            string `json:"created_by"`
	ApprovedBy           string `json:"approved_by,omitempty"`
	IdempotencyKey       string `json:"idempotency_key"`
}

func validatePayoutInput(in CreatePayoutRequest) error {
	if strings.TrimSpace(in.ActorID) == "" || in.ActorID != strings.TrimSpace(in.ActorID) ||
		strings.TrimSpace(in.BatchID) == "" || in.BatchID != strings.TrimSpace(in.BatchID) ||
		strings.TrimSpace(in.BeneficiaryReference) == "" || in.BeneficiaryReference != strings.TrimSpace(in.BeneficiaryReference) || len(in.BeneficiaryReference) > 160 ||
		strings.TrimSpace(in.IdempotencyKey) == "" || in.IdempotencyKey != strings.TrimSpace(in.IdempotencyKey) || len(in.IdempotencyKey) > 128 {
		return ErrInvalidRequest
	}
	return nil
}

func validatePayoutRequest(in CreatePayoutRequest, eligibility PayoutEligibility) error {
	if err := validatePayoutInput(in); err != nil {
		return err
	}
	if eligibility.BatchStatus != "approved" || eligibility.LatestReconciliationStatus != "matched" ||
		eligibility.BeneficiaryStatus != "verified" || eligibility.BatchMerchantID == "" ||
		eligibility.BeneficiaryMerchantID != eligibility.BatchMerchantID {
		return ErrPayoutNotEligible
	}
	return nil
}

func payoutTransitionAllowed(from, to string) bool {
	switch from {
	case "queued":
		return to == "processing"
	case "processing":
		return to == "paid" || to == "failed" || to == "unknown"
	default:
		return false
	}
}

type PayoutRepository interface {
	CreatePayout(context.Context, CreatePayoutRequest) (Payout, error)
	ApprovePayout(context.Context, string, string) (Payout, error)
	GetPayout(context.Context, string) (Payout, error)
	ListPayouts(context.Context, int, int, string) ([]Payout, error)
}

func (s *Service) CreatePayout(ctx context.Context, in CreatePayoutRequest) (Payout, error) {
	if s == nil || s.store == nil || validatePayoutInput(in) != nil {
		return Payout{}, ErrInvalidRequest
	}
	repo, ok := s.store.(PayoutRepository)
	if !ok {
		return Payout{}, ErrReconciliationUnavailable
	}
	return repo.CreatePayout(ctx, in)
}

func (s *Service) ApprovePayout(ctx context.Context, id, checkerID string) (Payout, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) || strings.TrimSpace(checkerID) == "" || checkerID != strings.TrimSpace(checkerID) {
		return Payout{}, ErrInvalidRequest
	}
	repo, ok := s.store.(PayoutRepository)
	if !ok {
		return Payout{}, ErrReconciliationUnavailable
	}
	payout, err := repo.GetPayout(ctx, id)
	if err != nil {
		return Payout{}, err
	}
	if payout.Status != "pending_approval" {
		return Payout{}, ErrInvalidState
	}
	if payout.CreatedBy == checkerID {
		return Payout{}, ErrPayoutSelfApproval
	}
	return repo.ApprovePayout(ctx, id, checkerID)
}

func (s *Service) GetPayout(ctx context.Context, id string) (Payout, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) {
		return Payout{}, ErrInvalidRequest
	}
	repo, ok := s.store.(PayoutRepository)
	if !ok {
		return Payout{}, ErrReconciliationUnavailable
	}
	return repo.GetPayout(ctx, id)
}

func (s *Service) ListPayouts(ctx context.Context, limit, offset int, status string) ([]Payout, error) {
	if s == nil || s.store == nil || limit < 1 || limit > 100 || offset < 0 || offset > 10000 || (status != "" && status != "pending_approval" && status != "queued" && status != "processing" && status != "paid" && status != "failed" && status != "unknown" && status != "cancelled") {
		return nil, ErrInvalidRequest
	}
	repo, ok := s.store.(PayoutRepository)
	if !ok {
		return nil, ErrReconciliationUnavailable
	}
	return repo.ListPayouts(ctx, limit, offset, status)
}
