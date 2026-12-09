package paylinks

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"math/big"
	"strings"
	"time"
)

var ErrNotFound = errors.New("paylink not found")
var ErrInvalid = errors.New("invalid paylink")
var ErrConflict = errors.New("paylink is no longer payable")

type Link struct {
	ID          string    `json:"id"`
	OwnerUserID string    `json:"-"`
	Title       string    `json:"title"`
	AmountMinor int64     `json:"amount_minor"`
	Currency    string    `json:"currency"`
	Description string    `json:"description,omitempty"`
	Status      string    `json:"status"`
	Demo        bool      `json:"demo"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	CanCancel   bool      `json:"can_cancel"`
}

type Event struct {
	Type      string    `json:"type"`
	CreatedAt time.Time `json:"created_at"`
}

type Store interface {
	Create(context.Context, Link) (Link, error)
	ListByOwner(context.Context, string) ([]Link, error)
	Get(context.Context, string) (Link, error)
	Transition(context.Context, string, string, string, time.Time) (Link, error)
	Events(context.Context, string, string) ([]Event, error)
	RecordShared(context.Context, string, string, time.Time) error
}

type Service struct {
	store Store
	now   func() time.Time
}

func NewService(store Store) *Service { return &Service{store: store, now: time.Now} }
func (s *Service) Create(ctx context.Context, owner, title string, amount int64, currency, description string) (Link, error) {
	title = strings.TrimSpace(title)
	currency = strings.ToUpper(strings.TrimSpace(currency))
	description = strings.TrimSpace(description)
	if owner == "" || title == "" || len(title) > 80 || amount <= 0 || (currency != "YER" && currency != "SAR" && currency != "USD") || len(description) > 500 {
		return Link{}, ErrInvalid
	}
	idBytes := make([]byte, 24)
	if _, err := rand.Read(idBytes); err != nil {
		return Link{}, err
	}
	id := "pl_" + base64.RawURLEncoding.EncodeToString(idBytes)
	now := s.now().UTC()
	return s.store.Create(ctx, Link{ID: id, OwnerUserID: owner, Title: title, AmountMinor: amount, Currency: currency, Description: description, Status: "unpaid", Demo: true, CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour)})
}
func (s *Service) List(ctx context.Context, owner string) ([]Link, error) {
	if owner == "" {
		return nil, ErrInvalid
	}
	rows, err := s.store.ListByOwner(ctx, owner)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].Status == "unpaid" && !s.now().Before(rows[i].ExpiresAt) {
			rows[i], err = s.store.Transition(ctx, owner, rows[i].ID, "expired", s.now().UTC())
			if err == ErrConflict {
				rows[i], err = s.store.Get(ctx, rows[i].ID)
			}
			if err != nil {
				return nil, err
			}
		}
	}
	return rows, nil
}
func (s *Service) Get(ctx context.Context, id string) (Link, error) {
	if len(id) < 8 || len(id) > 128 {
		return Link{}, ErrNotFound
	}
	l, err := s.store.Get(ctx, id)
	if err != nil {
		return Link{}, err
	}
	if l.Status == "unpaid" && !s.now().Before(l.ExpiresAt) {
		l, err = s.store.Transition(ctx, l.OwnerUserID, l.ID, "expired", s.now().UTC())
		if err == ErrConflict {
			l, err = s.store.Get(ctx, id)
		}
		if err != nil {
			return Link{}, err
		}
	}
	return l, nil
}

func ParseAmount(raw string) (int64, error) {
	if raw == "" || len(raw) > 18 {
		return 0, ErrInvalid
	}
	n, ok := new(big.Int).SetString(raw, 10)
	if !ok || !n.IsInt64() || n.Sign() <= 0 || n.String() != raw {
		return 0, ErrInvalid
	}
	return n.Int64(), nil
}

func (s *Service) Events(ctx context.Context, owner, id string) ([]Event, error) {
	if owner == "" || id == "" {
		return nil, ErrInvalid
	}
	// Resolve the link first so overdue unpaid requests transition to expired
	// before the owner reads its timeline.
	link, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if link.OwnerUserID != owner {
		return nil, ErrNotFound
	}
	return s.store.Events(ctx, owner, id)
}

func (s *Service) RecordShared(ctx context.Context, owner, id string) error {
	if owner == "" || id == "" {
		return ErrInvalid
	}
	return s.store.RecordShared(ctx, owner, id, s.now().UTC())
}

func (s *Service) SimulatePayment(ctx context.Context, id string) (Link, error) {
	if id == "" {
		return Link{}, ErrInvalid
	}
	// Resolve expiry before attempting payment. The store transition is still
	// authoritative under concurrency; its returned state is checked below.
	link, err := s.Get(ctx, id)
	if err != nil {
		return Link{}, err
	}
	if link.Status != "unpaid" || !link.Demo {
		return Link{}, ErrConflict
	}
	// Sandbox payment is performed by the authenticated payer, not necessarily the link owner.
	link, err = s.store.Transition(ctx, "", id, "paid", s.now().UTC())
	if err != nil {
		return Link{}, err
	}
	if link.Status != "paid" {
		return Link{}, ErrConflict
	}
	return link, nil
}
func (s *Service) Cancel(ctx context.Context, owner, id string) (Link, error) {
	if owner == "" || id == "" {
		return Link{}, ErrInvalid
	}
	link, err := s.store.Transition(ctx, owner, id, "cancelled", s.now().UTC())
	if err != nil {
		return Link{}, err
	}
	if link.Status != "cancelled" {
		return Link{}, ErrConflict
	}
	return link, nil
}
