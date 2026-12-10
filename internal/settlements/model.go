package settlements

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

var (
	ErrInvalidRequest         = errors.New("invalid merchant settlement request")
	ErrNotFound               = errors.New("merchant settlement batch not found")
	ErrIdempotencyConflict    = errors.New("merchant settlement idempotency key conflicts with another request")
	ErrNoSettlementItems      = errors.New("no eligible merchant settlement items")
	ErrTooManySettlementItems = errors.New("merchant settlement contains too many source postings")
	ErrNonPositiveSettlement  = errors.New("merchant settlement net payable must be positive")
	ErrPrecisionMismatch      = errors.New("merchant settlement sources use different amount precision")
	ErrSelfApproval           = errors.New("settlement maker cannot approve their own batch")
	ErrInvalidState           = errors.New("invalid merchant settlement state transition")
)

type CreateRequest struct {
	ActorID        string
	MerchantUserID string
	Currency       string
	CutoffAt       time.Time
	IdempotencyKey string
}

type Batch struct {
	ID                        string     `json:"id"`
	MerchantUserID            string     `json:"merchant_user_id"`
	Currency                  string     `json:"currency"`
	CutoffAt                  time.Time  `json:"cutoff_at"`
	AmountPrecision           int64      `json:"amount_precision"`
	GrossPurchaseAmount       string     `json:"gross_purchase_amount"`
	PurchaseFeeAmount         string     `json:"purchase_fee_amount"`
	MerchantNetPurchaseAmount string     `json:"merchant_net_purchase_amount"`
	GrossRefundAmount         string     `json:"gross_refund_amount"`
	RefundFeeAmount           string     `json:"refund_fee_amount"`
	MerchantNetRefundAmount   string     `json:"merchant_net_refund_amount"`
	NetAmount                 string     `json:"net_amount"`
	Status                    string     `json:"status"`
	CreatedBy                 string     `json:"created_by"`
	ApprovedBy                string     `json:"approved_by,omitempty"`
	ApprovedAt                *time.Time `json:"approved_at,omitempty"`
	CancelledAt               *time.Time `json:"cancelled_at,omitempty"`
	CreatedAt                 time.Time  `json:"created_at"`
	UpdatedAt                 time.Time  `json:"updated_at"`
}

type Item struct {
	ID                string    `json:"id"`
	BatchID           string    `json:"batch_id"`
	SourceType        string    `json:"source_type"`
	SourceID          string    `json:"source_id"`
	SourceReference   string    `json:"source_reference"`
	GrossAmount       string    `json:"gross_amount"`
	FeeAmount         string    `json:"fee_amount"`
	MerchantNetAmount string    `json:"merchant_net_amount"`
	SignedNetAmount   string    `json:"signed_net_amount"`
	AmountPrecision   int64     `json:"amount_precision"`
	Currency          string    `json:"currency"`
	SourceCreatedAt   time.Time `json:"source_created_at"`
	AllocationStatus  string    `json:"allocation_status"`
	CreatedAt         time.Time `json:"created_at"`
}

type ListFilter struct {
	MerchantUserID string
	Currency       string
	Status         string
	Limit          int
	Offset         int
}

type Store interface {
	CreateBatch(context.Context, CreateRequest) (Batch, bool, error)
	GetBatch(context.Context, string) (Batch, []Item, error)
	ListBatches(context.Context, ListFilter) ([]Batch, error)
	ApproveBatch(context.Context, string, string) (Batch, error)
	CancelBatch(context.Context, string, string) (Batch, error)
}

func validateCreateRequest(in CreateRequest, now time.Time) error {
	if strings.TrimSpace(in.ActorID) == "" || in.ActorID != strings.TrimSpace(in.ActorID) ||
		strings.TrimSpace(in.MerchantUserID) == "" || in.MerchantUserID != strings.TrimSpace(in.MerchantUserID) ||
		(in.Currency != "YER" && in.Currency != "SAR" && in.Currency != "USD") ||
		in.CutoffAt.IsZero() || in.CutoffAt.After(now) ||
		strings.TrimSpace(in.IdempotencyKey) == "" || in.IdempotencyKey != strings.TrimSpace(in.IdempotencyKey) || len(in.IdempotencyKey) > 128 {
		return ErrInvalidRequest
	}
	return nil
}

func requestFingerprint(in CreateRequest) string {
	raw := in.ActorID + "\x00" + in.MerchantUserID + "\x00" + in.Currency + "\x00" + in.CutoffAt.UTC().Format(time.RFC3339Nano)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func validateListFilter(filter ListFilter) error {
	if filter.Limit < 1 || filter.Limit > 100 || filter.Offset < 0 || filter.Offset > 10000 ||
		len(filter.MerchantUserID) > 256 || strings.TrimSpace(filter.MerchantUserID) != filter.MerchantUserID ||
		(filter.Currency != "" && filter.Currency != "YER" && filter.Currency != "SAR" && filter.Currency != "USD") ||
		(filter.Status != "" && filter.Status != "draft" && filter.Status != "approved" && filter.Status != "cancelled") {
		return ErrInvalidRequest
	}
	return nil
}
