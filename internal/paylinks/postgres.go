package paylinks

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	eventstore "github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/platform/events"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }
func (s *PostgresStore) Create(ctx context.Context, l Link) (Link, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Link{}, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `INSERT INTO wallet_paylinks(id,owner_user_id,title,amount_minor,currency,description,status,demo,created_at,expires_at,aggregate_version) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,1) RETURNING created_at,expires_at`, l.ID, l.OwnerUserID, l.Title, l.AmountMinor, l.Currency, l.Description, l.Status, l.Demo, l.CreatedAt, l.ExpiresAt).Scan(&l.CreatedAt, &l.ExpiresAt)
	if err != nil {
		return Link{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_paylink_events(paylink_id,event_type,created_at) VALUES($1,'created',$2)`, l.ID, l.CreatedAt); err != nil {
		return Link{}, err
	}
	if err = appendPaylinkEvent(ctx, tx, l, "merchant.paylink.created", 1, l.CreatedAt); err != nil {
		return Link{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Link{}, err
	}
	return l, nil
}
func (s *PostgresStore) ListByOwner(ctx context.Context, owner string) ([]Link, error) {
	if err := s.expireDue(ctx, owner, "", time.Now().UTC()); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id,owner_user_id,title,amount_minor,currency,description,status,demo,created_at,expires_at FROM wallet_paylinks WHERE owner_user_id=$1 ORDER BY created_at DESC,id DESC LIMIT 100`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Link, 0)
	for rows.Next() {
		var l Link
		if err := rows.Scan(&l.ID, &l.OwnerUserID, &l.Title, &l.AmountMinor, &l.Currency, &l.Description, &l.Status, &l.Demo, &l.CreatedAt, &l.ExpiresAt); err != nil {
			return nil, err
		}
		items = append(items, l)
	}
	return items, rows.Err()
}
func (s *PostgresStore) Get(ctx context.Context, id string) (Link, error) {
	if err := s.expireDue(ctx, "", id, time.Now().UTC()); err != nil {
		return Link{}, err
	}
	var l Link
	err := s.pool.QueryRow(ctx, `SELECT id,owner_user_id,title,amount_minor,currency,description,status,demo,created_at,expires_at FROM wallet_paylinks WHERE id=$1`, id).Scan(&l.ID, &l.OwnerUserID, &l.Title, &l.AmountMinor, &l.Currency, &l.Description, &l.Status, &l.Demo, &l.CreatedAt, &l.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Link{}, ErrNotFound
	}
	return l, err
}

func (s *PostgresStore) Transition(ctx context.Context, owner, id, status string, now time.Time) (Link, error) {
	if status != "paid" && status != "cancelled" && status != "expired" {
		return Link{}, ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Link{}, err
	}
	defer tx.Rollback(ctx)
	var l Link
	var aggregateVersion int64
	err = tx.QueryRow(ctx, `UPDATE wallet_paylinks SET status=CASE WHEN expires_at <= $4 THEN 'expired' ELSE $3 END,aggregate_version=aggregate_version+1 WHERE id=$1 AND ($2 = '' OR owner_user_id=$2) AND status='unpaid' AND demo IS TRUE RETURNING id,owner_user_id,title,amount_minor,currency,description,status,demo,created_at,expires_at,aggregate_version`, id, owner, status, now).Scan(&l.ID, &l.OwnerUserID, &l.Title, &l.AmountMinor, &l.Currency, &l.Description, &l.Status, &l.Demo, &l.CreatedAt, &l.ExpiresAt, &aggregateVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		var current string
		lookupErr := tx.QueryRow(ctx, `SELECT status FROM wallet_paylinks WHERE id=$1 AND ($2 = '' OR owner_user_id=$2)`, id, owner).Scan(&current)
		if errors.Is(lookupErr, pgx.ErrNoRows) {
			return Link{}, ErrNotFound
		}
		if lookupErr != nil {
			return Link{}, lookupErr
		}
		return Link{}, ErrConflict
	}
	if err != nil {
		return Link{}, err
	}
	eventType := map[string]string{"paid": "sandbox_paid", "cancelled": "cancelled", "expired": "expired"}[l.Status]
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_paylink_events(paylink_id,event_type,created_at) VALUES($1,$2,$3)`, l.ID, eventType, now); err != nil {
		return Link{}, err
	}
	if err = appendPaylinkEvent(ctx, tx, l, "merchant.paylink.status_changed", aggregateVersion, now); err != nil {
		return Link{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Link{}, err
	}
	return l, nil
}

func (s *PostgresStore) Events(ctx context.Context, owner, id string) ([]Event, error) {
	if err := s.expireDue(ctx, owner, id, time.Now().UTC()); err != nil {
		return nil, err
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_paylinks WHERE id=$1 AND owner_user_id=$2)`, id, owner).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	rows, err := s.pool.Query(ctx, `SELECT event_type,created_at FROM wallet_paylink_events WHERE paylink_id=$1 ORDER BY created_at ASC,id ASC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]Event, 0)
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Type, &e.CreatedAt); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *PostgresStore) RecordShared(ctx context.Context, owner, id string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `INSERT INTO wallet_paylink_events(paylink_id,event_type,created_at) SELECT id,'shared',$3 FROM wallet_paylinks WHERE id=$1 AND owner_user_id=$2`, id, owner, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// expireDue changes each unpaid, overdue link exactly once and records the
// corresponding audit event in the same transaction.
func (s *PostgresStore) expireDue(ctx context.Context, owner, id string, now time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `UPDATE wallet_paylinks SET status='expired',aggregate_version=aggregate_version+1 WHERE status='unpaid' AND expires_at <= $3 AND ($1='' OR owner_user_id=$1) AND ($2='' OR id=$2) RETURNING id,aggregate_version,amount_minor,currency`, owner, id, now)
	if err != nil {
		return err
	}
	type expiredPaylink struct {
		id string
		version int64
		amountMinor int64
		currency string
	}
	ids := make([]expiredPaylink, 0)
	for rows.Next() {
		var item expiredPaylink
		if err := rows.Scan(&item.id, &item.version, &item.amountMinor, &item.currency); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range ids {
		if _, err := tx.Exec(ctx, `INSERT INTO wallet_paylink_events(paylink_id,event_type,created_at) VALUES($1,'expired',$2)`, item.id, now); err != nil {
			return err
		}
		link := Link{ID: item.id, Status: "expired", Demo: true, AmountMinor: item.amountMinor, Currency: item.currency}
		if err := appendPaylinkEvent(ctx, tx, link, "merchant.paylink.status_changed", item.version, now); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func appendPaylinkEvent(ctx context.Context, tx pgx.Tx, link Link, eventType string, aggregateVersion int64, occurredAt time.Time) error {
	eventID, err := eventstore.NewID()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(struct {
		PaylinkID string `json:"paylink_id"`
		Status string `json:"status"`
		AmountMinor int64 `json:"amount_minor"`
		Currency string `json:"currency"`
		Demo bool `json:"demo"`
	}{
		PaylinkID: link.ID, Status: link.Status, AmountMinor: link.AmountMinor,
		Currency: link.Currency, Demo: link.Demo,
	})
	if err != nil {
		return err
	}
	return eventstore.Append(ctx, tx, eventstore.Event{
		EventID: eventID, EventType: eventType, SchemaVersion: 1,
		OccurredAt: occurredAt.UTC(), Producer: "merchant",
		AggregateType: "paylink", AggregateID: link.ID,
		AggregateVersion: aggregateVersion, CorrelationID: link.ID,
		Payload: payload,
	})
}
