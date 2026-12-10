package settlements

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	ErrBeneficiarySelfApproval = errors.New("beneficiary maker cannot verify their own reference")
	ErrBeneficiaryNotFound     = errors.New("merchant beneficiary not found")
)
var providerKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)
var ibanLikePattern = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Z0-9]{11,30}$`)

type CreateBeneficiaryRequest struct {
	ActorID           string
	MerchantUserID    string
	ProviderKey       string
	ProviderReference string
	IdempotencyKey    string
}
type VerifyBeneficiaryRequest struct {
	BeneficiaryID         string
	ActorID               string
	VerificationMethod    string
	VerificationReference string
}
type Beneficiary struct {
	ID                    string     `json:"id"`
	MerchantUserID        string     `json:"merchant_user_id"`
	ProviderKey           string     `json:"provider_key"`
	ProviderReference     string     `json:"provider_reference"`
	Status                string     `json:"status"`
	CreatedBy             string     `json:"created_by"`
	VerifiedBy            string     `json:"verified_by,omitempty"`
	VerificationMethod    string     `json:"verification_method,omitempty"`
	VerificationReference string     `json:"verification_reference,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
	VerifiedAt            *time.Time `json:"verified_at,omitempty"`
}

func validateCreateBeneficiary(in CreateBeneficiaryRequest) error {
	if strings.TrimSpace(in.ActorID) == "" || in.ActorID != strings.TrimSpace(in.ActorID) || strings.TrimSpace(in.MerchantUserID) == "" || in.MerchantUserID != strings.TrimSpace(in.MerchantUserID) || !providerKeyPattern.MatchString(in.ProviderKey) || strings.TrimSpace(in.ProviderReference) != in.ProviderReference || len(in.ProviderReference) < 8 || len(in.ProviderReference) > 160 || strings.TrimSpace(in.IdempotencyKey) == "" || in.IdempotencyKey != strings.TrimSpace(in.IdempotencyKey) || len(in.IdempotencyKey) > 128 {
		return ErrInvalidRequest
	}
	// Raw account identifiers are not accepted as provider tokens.
	compact := strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToUpper(in.ProviderReference))
	if ibanLikePattern.MatchString(compact) {
		return ErrInvalidRequest
	}
	if len(compact) >= 10 {
		allDigits := true
		for _, r := range compact {
			if r < '0' || r > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return ErrInvalidRequest
		}
	}
	return nil
}
func validateBeneficiaryVerification(status, maker, checker string) error {
	if status != "pending" {
		return ErrInvalidState
	}
	if maker == "" || checker == "" || maker == checker {
		return ErrBeneficiarySelfApproval
	}
	return nil
}
func beneficiaryTransitionAllowed(from, to string) bool {
	return from == "verified" && to == "disabled"
}

type BeneficiaryRepository interface {
	CreateBeneficiary(context.Context, CreateBeneficiaryRequest) (Beneficiary, error)
	VerifyBeneficiary(context.Context, VerifyBeneficiaryRequest) (Beneficiary, error)
	DisableBeneficiary(context.Context, string, string) (Beneficiary, error)
	GetBeneficiary(context.Context, string) (Beneficiary, error)
	ListBeneficiaries(context.Context, string, string, int, int) ([]Beneficiary, error)
}

func (s *Service) CreateBeneficiary(ctx context.Context, in CreateBeneficiaryRequest) (Beneficiary, error) {
	if s == nil || s.store == nil || validateCreateBeneficiary(in) != nil {
		return Beneficiary{}, ErrInvalidRequest
	}
	r, ok := s.store.(BeneficiaryRepository)
	if !ok {
		return Beneficiary{}, ErrReconciliationUnavailable
	}
	return r.CreateBeneficiary(ctx, in)
}
func (s *Service) VerifyBeneficiary(ctx context.Context, in VerifyBeneficiaryRequest) (Beneficiary, error) {
	if s == nil || s.store == nil || strings.TrimSpace(in.BeneficiaryID) == "" || in.BeneficiaryID != strings.TrimSpace(in.BeneficiaryID) || strings.TrimSpace(in.ActorID) == "" || in.ActorID != strings.TrimSpace(in.ActorID) || in.VerificationMethod != "provider_confirmation" && in.VerificationMethod != "document_review" && in.VerificationMethod != "test_payout" || strings.TrimSpace(in.VerificationReference) == "" || in.VerificationReference != strings.TrimSpace(in.VerificationReference) || len(in.VerificationReference) > 160 || isRawBankIdentifier(in.VerificationReference) {
		return Beneficiary{}, ErrInvalidRequest
	}
	r, ok := s.store.(BeneficiaryRepository)
	if !ok {
		return Beneficiary{}, ErrReconciliationUnavailable
	}
	return r.VerifyBeneficiary(ctx, in)
}
func (s *Service) DisableBeneficiary(ctx context.Context, id, actor string) (Beneficiary, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) || strings.TrimSpace(actor) == "" || actor != strings.TrimSpace(actor) {
		return Beneficiary{}, ErrInvalidRequest
	}
	r, ok := s.store.(BeneficiaryRepository)
	if !ok {
		return Beneficiary{}, ErrReconciliationUnavailable
	}
	return r.DisableBeneficiary(ctx, id, actor)
}
func (s *Service) GetBeneficiary(ctx context.Context, id string) (Beneficiary, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" {
		return Beneficiary{}, ErrInvalidRequest
	}
	r, ok := s.store.(BeneficiaryRepository)
	if !ok {
		return Beneficiary{}, ErrReconciliationUnavailable
	}
	return r.GetBeneficiary(ctx, id)
}
func (s *Service) ListBeneficiaries(ctx context.Context, merchant, status string, limit, offset int) ([]Beneficiary, error) {
	if s == nil || s.store == nil || limit < 1 || limit > 100 || offset < 0 || offset > 10000 || status != "" && status != "pending" && status != "verified" && status != "disabled" {
		return nil, ErrInvalidRequest
	}
	r, ok := s.store.(BeneficiaryRepository)
	if !ok {
		return nil, ErrReconciliationUnavailable
	}
	return r.ListBeneficiaries(ctx, merchant, status, limit, offset)
}

type BeneficiaryEvent struct {
	ID                    string    `json:"id"`
	BeneficiaryID         string    `json:"beneficiary_id"`
	EventType             string    `json:"event_type"`
	FromStatus            string    `json:"from_status,omitempty"`
	ToStatus              string    `json:"to_status"`
	ActorUserID           string    `json:"actor_user_id"`
	VerificationMethod    string    `json:"verification_method,omitempty"`
	VerificationReference string    `json:"verification_reference,omitempty"`
	CorrelationID         string    `json:"correlation_id"`
	CreatedAt             time.Time `json:"created_at"`
}
type BeneficiaryHistoryRepository interface {
	ListBeneficiaryEvents(context.Context, string, int) ([]BeneficiaryEvent, error)
}

func (s *Service) ListBeneficiaryEvents(ctx context.Context, id string, limit int) ([]BeneficiaryEvent, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" || limit < 1 || limit > 100 {
		return nil, ErrInvalidRequest
	}
	r, ok := s.store.(BeneficiaryHistoryRepository)
	if !ok {
		return nil, ErrReconciliationUnavailable
	}
	return r.ListBeneficiaryEvents(ctx, id, limit)
}

func isRawBankIdentifier(value string) bool {
	compact := strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToUpper(value))
	if ibanLikePattern.MatchString(compact) {
		return true
	}
	if len(compact) >= 10 {
		allDigits := true
		for _, r := range compact {
			if r < '0' || r > '9' {
				allDigits = false
				break
			}
		}
		return allDigits
	}
	return false
}
