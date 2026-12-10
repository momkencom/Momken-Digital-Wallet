package fees

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"time"
)

var (
	ErrInvalidFeePolicy  = errors.New("invalid merchant fee policy")
	ErrSelfApproval      = errors.New("fee policy maker cannot approve their own draft")
	ErrNotDraft          = errors.New("fee policy is not a draft")
	ErrNotFound          = errors.New("fee policy not found")
	ErrBalanceUnverified = errors.New("platform fee balance could not be verified")
)

type Policy struct {
	Currency          string     `json:"currency"`
	Version           int64      `json:"version"`
	Enabled           bool       `json:"enabled"`
	RateBPS           int64      `json:"rate_bps"`
	FixedAmount       string     `json:"fixed_amount"`
	MinAmount         string     `json:"min_amount"`
	MaxAmount         string     `json:"max_amount"`
	RoundingMode      string     `json:"rounding_mode"`
	PlatformBalanceID string     `json:"platform_balance_id,omitempty"`
	Status            string     `json:"status"`
	CreatedBy         string     `json:"created_by,omitempty"`
	ApprovedBy        string     `json:"approved_by,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	ApprovedAt        *time.Time `json:"approved_at,omitempty"`
	EffectiveFrom     *time.Time `json:"effective_from,omitempty"`
	EffectiveTo       *time.Time `json:"effective_to,omitempty"`
}

type DraftRequest struct {
	Currency          string `json:"currency"`
	Enabled           bool   `json:"enabled"`
	RateBPS           int64  `json:"rate_bps"`
	FixedAmount       string `json:"fixed_amount"`
	MinAmount         string `json:"min_amount"`
	MaxAmount         string `json:"max_amount"`
	RoundingMode      string `json:"rounding_mode"`
	PlatformBalanceID string `json:"platform_balance_id"`
}

type Store interface {
	CreateDraft(context.Context, Policy) (Policy, error)
	List(context.Context, string) ([]Policy, error)
	Get(context.Context, string, int64) (Policy, error)
	Approve(context.Context, string, int64, string, time.Time) (Policy, error)
	ActivePolicy(context.Context, string, time.Time) (Policy, bool, error)
}

type BalanceVerifier interface {
	VerifyFeeBalance(context.Context, string, string) error
}
type Clock interface{ Now() time.Time }
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

type Service struct {
	store    Store
	verifier BalanceVerifier
	clock    Clock
}

func NewService(store Store, verifier BalanceVerifier, clock Clock) *Service {
	if clock == nil {
		clock = systemClock{}
	}
	return &Service{store: store, verifier: verifier, clock: clock}
}

func (s *Service) CreateDraft(ctx context.Context, actor string, in DraftRequest) (Policy, error) {
	if s == nil || s.store == nil || strings.TrimSpace(actor) == "" || actor != strings.TrimSpace(actor) ||
		(in.Currency != "YER" && in.Currency != "SAR" && in.Currency != "USD") ||
		in.RateBPS < 0 || in.RateBPS > basisPointDenominator ||
		in.RoundingMode != RoundingFloor ||
		!validPolicyInteger(in.FixedAmount) || !validPolicyInteger(in.MinAmount) || !validPolicyInteger(in.MaxAmount) {
		return Policy{}, ErrInvalidFeePolicy
	}
	fixed, _ := new(big.Int).SetString(in.FixedAmount, 10)
	minimum, _ := new(big.Int).SetString(in.MinAmount, 10)
	maximum, _ := new(big.Int).SetString(in.MaxAmount, 10)
	if (maximum.Sign() > 0 && minimum.Cmp(maximum) > 0) ||
		(in.Enabled && (in.RateBPS > 0 || fixed.Sign() > 0 || minimum.Sign() > 0) == false) ||
		(in.Enabled && (strings.TrimSpace(in.PlatformBalanceID) == "" || in.PlatformBalanceID != strings.TrimSpace(in.PlatformBalanceID))) ||
		(!in.Enabled && (in.RateBPS != 0 || fixed.Sign() != 0 || minimum.Sign() != 0 || maximum.Sign() != 0 || in.PlatformBalanceID != "")) {
		return Policy{}, ErrInvalidFeePolicy
	}
	return s.store.CreateDraft(ctx, Policy{
		Currency: in.Currency, Enabled: in.Enabled, RateBPS: in.RateBPS,
		FixedAmount: in.FixedAmount, MinAmount: in.MinAmount, MaxAmount: in.MaxAmount,
		RoundingMode: RoundingFloor, PlatformBalanceID: in.PlatformBalanceID,
		Status: "draft", CreatedBy: actor,
	})
}

func (s *Service) List(ctx context.Context, currency string) ([]Policy, error) {
	if s == nil || s.store == nil || (currency != "" && currency != "YER" && currency != "SAR" && currency != "USD") {
		return nil, ErrInvalidFeePolicy
	}
	return s.store.List(ctx, currency)
}

func (s *Service) ActivePolicy(ctx context.Context, currency string) (Policy, error) {
	if s == nil || s.store == nil || (currency != "YER" && currency != "SAR" && currency != "USD") {
		return Policy{}, ErrInvalidFeePolicy
	}
	policy, found, err := s.store.ActivePolicy(ctx, currency, s.clock.Now().UTC())
	if err != nil {
		return Policy{}, err
	}
	if !found {
		return Policy{Currency: currency, Enabled: false}, nil
	}
	return policy, nil
}

func (s *Service) Approve(ctx context.Context, actor, currency string, version int64) (Policy, error) {
	if s == nil || s.store == nil || strings.TrimSpace(actor) == "" || actor != strings.TrimSpace(actor) ||
		(currency != "YER" && currency != "SAR" && currency != "USD") || version <= 0 {
		return Policy{}, ErrInvalidFeePolicy
	}
	draft, err := s.store.Get(ctx, currency, version)
	if err != nil {
		return Policy{}, err
	}
	if draft.Status != "draft" {
		return Policy{}, ErrNotDraft
	}
	if draft.CreatedBy == actor {
		return Policy{}, ErrSelfApproval
	}
	if draft.Enabled {
		if s.verifier == nil || s.verifier.VerifyFeeBalance(ctx, draft.PlatformBalanceID, draft.Currency) != nil {
			return Policy{}, ErrBalanceUnverified
		}
	}
	return s.store.Approve(ctx, currency, version, actor, s.clock.Now().UTC())
}

func validPolicyInteger(value string) bool {
	if value == "" || len(value) > 78 {
		return false
	}
	n, ok := new(big.Int).SetString(value, 10)
	return ok && n.Sign() >= 0 && n.String() == value
}
