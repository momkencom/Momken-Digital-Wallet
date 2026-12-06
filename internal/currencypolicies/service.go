package currencypolicies

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"time"
)

var (
	ErrInvalid      = errors.New("invalid currency policy")
	ErrSelfApproval = errors.New("currency policy maker cannot approve their own draft")
	ErrNotDraft     = errors.New("currency policy is not a draft")
	ErrNotFound     = errors.New("currency policy not found")
)

type Policy struct {
	Currency      string     `json:"currency"`
	Version       int64      `json:"version"`
	Precision     int64      `json:"precision"`
	MinAmount     string     `json:"min_amount"`
	MaxAmount     string     `json:"max_amount"`
	RoundingMode  string     `json:"rounding_mode"`
	Status        string     `json:"status"`
	CreatedBy     string     `json:"created_by,omitempty"`
	ApprovedBy    string     `json:"approved_by,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	ApprovedAt    *time.Time `json:"approved_at,omitempty"`
	EffectiveFrom *time.Time `json:"effective_from,omitempty"`
	EffectiveTo   *time.Time `json:"effective_to,omitempty"`
}
type DraftRequest struct {
	Currency     string `json:"currency"`
	Precision    int64  `json:"precision"`
	MinAmount    string `json:"min_amount"`
	MaxAmount    string `json:"max_amount"`
	RoundingMode string `json:"rounding_mode"`
}
type Store interface {
	CreateDraft(context.Context, Policy) (Policy, error)
	List(context.Context, string) ([]Policy, error)
	Approve(context.Context, string, int64, string, time.Time) (Policy, error)
}
type Clock interface{ Now() time.Time }
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

type Service struct {
	store Store
	clock Clock
}

func NewService(store Store, clock Clock) *Service {
	if clock == nil {
		clock = systemClock{}
	}
	return &Service{store: store, clock: clock}
}
func (s *Service) CreateDraft(ctx context.Context, actor string, in DraftRequest) (Policy, error) {
	if s == nil || s.store == nil || strings.TrimSpace(actor) == "" || actor != strings.TrimSpace(actor) {
		return Policy{}, ErrInvalid
	}
	if in.Currency != "YER" && in.Currency != "SAR" && in.Currency != "USD" {
		return Policy{}, ErrInvalid
	}
	if in.Precision <= 0 || in.RoundingMode != "reject" || !validInteger(in.MinAmount) || !validInteger(in.MaxAmount) {
		return Policy{}, ErrInvalid
	}
	min, _ := new(big.Int).SetString(in.MinAmount, 10)
	max, _ := new(big.Int).SetString(in.MaxAmount, 10)
	if min.Sign() <= 0 || max.Cmp(min) < 0 {
		return Policy{}, ErrInvalid
	}
	return s.store.CreateDraft(ctx, Policy{Currency: in.Currency, Precision: in.Precision, MinAmount: in.MinAmount, MaxAmount: in.MaxAmount, RoundingMode: "reject", Status: "draft", CreatedBy: actor})
}
func (s *Service) List(ctx context.Context, currency string) ([]Policy, error) {
	if s == nil || s.store == nil || (currency != "" && currency != "YER" && currency != "SAR" && currency != "USD") {
		return nil, ErrInvalid
	}
	return s.store.List(ctx, currency)
}
func (s *Service) Approve(ctx context.Context, actor, currency string, version int64) (Policy, error) {
	if s == nil || s.store == nil || strings.TrimSpace(actor) == "" || actor != strings.TrimSpace(actor) || (currency != "YER" && currency != "SAR" && currency != "USD") || version <= 0 {
		return Policy{}, ErrInvalid
	}
	return s.store.Approve(ctx, currency, version, actor, s.clock.Now().UTC())
}
func validInteger(v string) bool {
	if v == "" || len(v) > 78 {
		return false
	}
	n, ok := new(big.Int).SetString(v, 10)
	return ok && n.Sign() > 0 && n.String() == v
}
