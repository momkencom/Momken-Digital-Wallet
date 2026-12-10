package limits

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"time"
)

var (
	ErrInvalidPolicy       = errors.New("invalid transaction limit policy")
	ErrSelfApproval        = errors.New("policy maker cannot approve their own transaction limit policy")
	ErrNotDraft            = errors.New("transaction limit policy is not a draft")
	ErrNotFound            = errors.New("transaction limit policy not found")
	ErrInvalidReservation  = errors.New("invalid transaction limit reservation")
	ErrLimitExceeded       = errors.New("approved transaction limit exceeded")
	ErrPolicyUnavailable   = errors.New("no approved transaction limit policy is available")
	ErrPolicyDisabled      = errors.New("transaction operation is disabled by policy")
	ErrReservationConflict = errors.New("transaction limit reservation conflicts with an existing operation")
	ErrReservationReleased = errors.New("transaction limit reservation was already released")
	ErrReservationNotFound = errors.New("transaction limit reservation not found")
)

type Policy struct {
	Currency                string     `json:"currency"`
	ActorRole               string     `json:"actor_role"`
	OperationType           string     `json:"operation_type"`
	Version                 int64      `json:"version"`
	Enabled                 bool       `json:"enabled"`
	MaxTransactionAmount    string     `json:"max_transaction_amount"`
	DailyAmountLimit        string     `json:"daily_amount_limit"`
	DailyTransactionLimit   int64      `json:"daily_transaction_limit"`
	MonthlyAmountLimit      string     `json:"monthly_amount_limit"`
	MonthlyTransactionLimit int64      `json:"monthly_transaction_limit"`
	Status                  string     `json:"status"`
	CreatedBy               string     `json:"created_by,omitempty"`
	ApprovedBy              string     `json:"approved_by,omitempty"`
	CreatedAt               time.Time  `json:"created_at"`
	ApprovedAt              *time.Time `json:"approved_at,omitempty"`
	EffectiveFrom           *time.Time `json:"effective_from,omitempty"`
	EffectiveTo             *time.Time `json:"effective_to,omitempty"`
}

type DraftRequest struct {
	Currency                string `json:"currency"`
	ActorRole               string `json:"actor_role"`
	OperationType           string `json:"operation_type"`
	Enabled                 bool   `json:"enabled"`
	MaxTransactionAmount    string `json:"max_transaction_amount"`
	DailyAmountLimit        string `json:"daily_amount_limit"`
	DailyTransactionLimit   int64  `json:"daily_transaction_limit"`
	MonthlyAmountLimit      string `json:"monthly_amount_limit"`
	MonthlyTransactionLimit int64  `json:"monthly_transaction_limit"`
}

type Store interface {
	CreateDraft(context.Context, Policy) (Policy, error)
	List(context.Context, string, string, string) ([]Policy, error)
	Get(context.Context, string, string, string, int64) (Policy, error)
	Approve(context.Context, string, string, string, int64, string, time.Time) (Policy, error)
	Reserve(context.Context, string, string, string, string, string, time.Time) error
	MarkApplied(context.Context, string) error
	Release(context.Context, string) error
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
	if s == nil || s.store == nil || strings.TrimSpace(actor) == "" || actor != strings.TrimSpace(actor) ||
		!validCurrency(in.Currency) || !validActorOperation(in.ActorRole, in.OperationType) ||
		!validPositiveInteger(in.MaxTransactionAmount) || !validPositiveInteger(in.DailyAmountLimit) ||
		!validPositiveInteger(in.MonthlyAmountLimit) || in.DailyTransactionLimit < 1 ||
		in.MonthlyTransactionLimit < in.DailyTransactionLimit {
		return Policy{}, ErrInvalidPolicy
	}
	maximum, _ := new(big.Int).SetString(in.MaxTransactionAmount, 10)
	daily, _ := new(big.Int).SetString(in.DailyAmountLimit, 10)
	monthly, _ := new(big.Int).SetString(in.MonthlyAmountLimit, 10)
	if maximum.Cmp(daily) > 0 || daily.Cmp(monthly) > 0 {
		return Policy{}, ErrInvalidPolicy
	}
	return s.store.CreateDraft(ctx, Policy{
		Currency: in.Currency, ActorRole: in.ActorRole, OperationType: in.OperationType, Enabled: in.Enabled,
		MaxTransactionAmount: in.MaxTransactionAmount, DailyAmountLimit: in.DailyAmountLimit,
		DailyTransactionLimit: in.DailyTransactionLimit, MonthlyAmountLimit: in.MonthlyAmountLimit,
		MonthlyTransactionLimit: in.MonthlyTransactionLimit, Status: "draft", CreatedBy: actor,
	})
}

func (s *Service) List(ctx context.Context, currency, actorRole, operationType string) ([]Policy, error) {
	if s == nil || s.store == nil || (currency != "" && !validCurrency(currency)) || (actorRole != "" && actorRole != "customer" && actorRole != "merchant") ||
		(operationType != "" && !validOperation(operationType)) {
		return nil, ErrInvalidPolicy
	}
	return s.store.List(ctx, currency, actorRole, operationType)
}
func (s *Service) Approve(ctx context.Context, actor, currency, actorRole, operationType string, version int64) (Policy, error) {
	if s == nil || s.store == nil || strings.TrimSpace(actor) == "" || actor != strings.TrimSpace(actor) || !validCurrency(currency) ||
		!validActorOperation(actorRole, operationType) || version <= 0 {
		return Policy{}, ErrInvalidPolicy
	}
	draft, err := s.store.Get(ctx, currency, actorRole, operationType, version)
	if err != nil {
		return Policy{}, err
	}
	if draft.Status != "draft" {
		return Policy{}, ErrNotDraft
	}
	if draft.CreatedBy == actor {
		return Policy{}, ErrSelfApproval
	}
	return s.store.Approve(ctx, currency, actorRole, operationType, version, actor, s.clock.Now().UTC())
}
func (s *Service) Reserve(ctx context.Context, actor, operationID, operationType, amount, currency string) error {
	if s == nil || s.store == nil || strings.TrimSpace(actor) == "" || actor != strings.TrimSpace(actor) ||
		strings.TrimSpace(operationID) == "" || operationID != strings.TrimSpace(operationID) || len(operationID) > 128 ||
		!validOperation(operationType) || !validCurrency(currency) || !validPositiveInteger(amount) {
		return ErrInvalidReservation
	}
	return s.store.Reserve(ctx, actor, operationID, operationType, amount, currency, s.clock.Now().UTC())
}
func (s *Service) MarkApplied(ctx context.Context, operationID string) error {
	if s == nil || s.store == nil || strings.TrimSpace(operationID) == "" {
		return ErrInvalidReservation
	}
	return s.store.MarkApplied(ctx, operationID)
}
func (s *Service) Release(ctx context.Context, operationID string) error {
	if s == nil || s.store == nil || strings.TrimSpace(operationID) == "" {
		return ErrInvalidReservation
	}
	return s.store.Release(ctx, operationID)
}
func validCurrency(currency string) bool {
	return currency == "YER" || currency == "SAR" || currency == "USD"
}
func validOperation(operation string) bool {
	return operation == "wallet_transfer" || operation == "merchant_purchase" || operation == "merchant_refund"
}
func validActorOperation(role, operation string) bool {
	switch operation {
	case "wallet_transfer":
		return role == "customer" || role == "merchant"
	case "merchant_purchase":
		return role == "customer"
	case "merchant_refund":
		return role == "merchant"
	default:
		return false
	}
}
func validPositiveInteger(value string) bool {
	if value == "" || len(value) > 78 {
		return false
	}
	n, ok := new(big.Int).SetString(value, 10)
	return ok && n.Sign() > 0 && n.String() == value
}
