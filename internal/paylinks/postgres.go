package paylinks

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }
func (s *PostgresStore) Create(ctx context.Context, l Link) (Link, error) {
	err := s.pool.QueryRow(ctx, `INSERT INTO wallet_paylinks(id,owner_user_id,title,amount_minor,currency,description,status,demo,created_at,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING created_at,expires_at`, l.ID, l.OwnerUserID, l.Title, l.AmountMinor, l.Currency, l.Description, l.Status, l.Demo, l.CreatedAt, l.ExpiresAt).Scan(&l.CreatedAt, &l.ExpiresAt)
	return l, err
}
func (s *PostgresStore) ListByOwner(ctx context.Context, owner string) ([]Link, error) {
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
	var l Link
	err := s.pool.QueryRow(ctx, `UPDATE wallet_paylinks SET status=CASE WHEN expires_at <= $4 THEN 'expired' ELSE $3 END WHERE id=$1 AND ($2 = '' OR owner_user_id=$2) AND status='unpaid' AND demo IS TRUE RETURNING id,owner_user_id,title,amount_minor,currency,description,status,demo,created_at,expires_at`, id, owner, status, now).Scan(&l.ID, &l.OwnerUserID, &l.Title, &l.AmountMinor, &l.Currency, &l.Description, &l.Status, &l.Demo, &l.CreatedAt, &l.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		var current string
		lookupErr := s.pool.QueryRow(ctx, `SELECT status FROM wallet_paylinks WHERE id=$1 AND ($2 = '' OR owner_user_id=$2)`, id, owner).Scan(&current)
		if errors.Is(lookupErr, pgx.ErrNoRows) {
			return Link{}, ErrNotFound
		}
		if lookupErr != nil {
			return Link{}, lookupErr
		}
		return Link{}, ErrConflict
	}
	return l, err
}
