package reconciliation

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type NotificationStore interface {
	ListRecipients(context.Context) ([]NotificationRecipient, error)
	CreateRecipient(context.Context, NotificationRecipient, string) (NotificationRecipient, error)
	DisableRecipient(context.Context, string, string) error
	EnableRecipient(context.Context, string, string) error
	ListDeliveries(context.Context, string, string, int) ([]NotificationDelivery, error)
	ListAttempts(context.Context, string, int) ([]NotificationAttempt, error)
	DeliveryStats(context.Context) (NotificationDeliveryStats, error)
	RetryDelivery(context.Context, string, string) error
}
type PostgresNotificationStore struct{ pool *pgxpool.Pool }

func NewPostgresNotificationStore(pool *pgxpool.Pool) *PostgresNotificationStore {
	return &PostgresNotificationStore{pool: pool}
}
func (s *PostgresNotificationStore) ListRecipients(ctx context.Context) ([]NotificationRecipient, error) {
	if s == nil || s.pool == nil {
		return nil, errors.New("notification store unavailable")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,channel,address,minimum_severity,enabled,created_at FROM wallet_reconciliation_notification_recipients ORDER BY created_at DESC,id LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]NotificationRecipient, 0)
	for rows.Next() {
		var r NotificationRecipient
		if err = rows.Scan(&r.ID, &r.Channel, &r.Address, &r.MinimumSeverity, &r.Enabled, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *PostgresNotificationStore) CreateRecipient(ctx context.Context, r NotificationRecipient, actor string) (NotificationRecipient, error) {
	if s == nil || s.pool == nil || actor == "" || r.ID == "" || !severityMeetsMinimum(r.MinimumSeverity, r.MinimumSeverity) {
		return NotificationRecipient{}, errors.New("invalid notification recipient")
	}
	if err := ValidateNotificationRecipient(string(r.Channel), r.Address); err != nil {
		return NotificationRecipient{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return NotificationRecipient{}, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `INSERT INTO wallet_reconciliation_notification_recipients(id,channel,address,minimum_severity,enabled,created_by) VALUES($1,$2,$3,$4,true,$5) RETURNING created_at`, r.ID, string(r.Channel), r.Address, string(r.MinimumSeverity), actor).Scan(&r.CreatedAt)
	if err != nil {
		return NotificationRecipient{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'reconciliation.notification_recipient_created','notification_recipient',$2)`, actor, r.ID); err != nil {
		return NotificationRecipient{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return NotificationRecipient{}, err
	}
	r.Enabled = true
	return r, nil
}
func (s *PostgresNotificationStore) DisableRecipient(ctx context.Context, id, actor string) error {
	if s == nil || s.pool == nil || id == "" || actor == "" {
		return errors.New("invalid recipient disable request")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE wallet_reconciliation_notification_recipients SET enabled=false,disabled_by=$2,disabled_at=now() WHERE id=$1 AND enabled`, id, actor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'reconciliation.notification_recipient_disabled','notification_recipient',$2)`, actor, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresNotificationStore) EnableRecipient(ctx context.Context, id, actor string) error {
	if s == nil || s.pool == nil || id == "" || actor == "" {
		return errors.New("invalid recipient enable request")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE wallet_reconciliation_notification_recipients SET enabled=true,disabled_by=NULL,disabled_at=NULL WHERE id=$1 AND NOT enabled`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'reconciliation.notification_recipient_enabled','notification_recipient',$2)`, actor, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *PostgresNotificationStore) ListDeliveries(ctx context.Context, status, channel string, limit int) ([]NotificationDelivery, error) {
	if s == nil || s.pool == nil || limit < 1 || limit > 100 {
		return nil, errors.New("invalid delivery query")
	}
	status = strings.TrimSpace(status)
	rows, err := s.pool.Query(ctx, `SELECT id,alert_id,recipient_id,channel,status,attempts,next_attempt_at,last_error,created_at FROM wallet_reconciliation_notification_outbox WHERE ($1='' OR status=$1) AND ($2='' OR channel=$2) ORDER BY created_at DESC,id LIMIT $3`, status, channel, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]NotificationDelivery, 0, limit)
	for rows.Next() {
		var d NotificationDelivery
		if err = rows.Scan(&d.ID, &d.AlertID, &d.RecipientID, &d.Channel, &d.Status, &d.Attempts, &d.NextAttemptAt, &d.LastError, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *PostgresNotificationStore) ListAttempts(ctx context.Context, deliveryID string, limit int) ([]NotificationAttempt, error) {
	if s == nil || s.pool == nil || deliveryID == "" || limit < 1 || limit > 100 {
		return nil, errors.New("invalid notification attempt query")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,delivery_id,attempt_number,outcome,COALESCE(provider_message_id,''),error_code,occurred_at FROM wallet_reconciliation_notification_attempts WHERE delivery_id=$1 ORDER BY attempt_number DESC LIMIT $2`, deliveryID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]NotificationAttempt, 0, limit)
	for rows.Next() {
		var a NotificationAttempt
		if err = rows.Scan(&a.ID, &a.DeliveryID, &a.AttemptNumber, &a.Outcome, &a.ProviderMessageID, &a.ErrorCode, &a.OccurredAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *PostgresNotificationStore) DeliveryStats(ctx context.Context) (NotificationDeliveryStats, error) {
	var v NotificationDeliveryStats
	if s == nil || s.pool == nil {
		return v, errors.New("notification store unavailable")
	}
	err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE status='pending'),count(*) FILTER(WHERE status='processing'),count(*) FILTER(WHERE status='sent'),count(*) FILTER(WHERE status='failed'),count(*) FILTER(WHERE status='dead_letter'),count(*) FROM wallet_reconciliation_notification_outbox`).Scan(&v.Pending, &v.Processing, &v.Sent, &v.Failed, &v.DeadLetter, &v.Total)
	return v, err
}
func (s *PostgresNotificationStore) RetryDelivery(ctx context.Context, id, actor string) error {
	if s == nil || s.pool == nil || id == "" || actor == "" {
		return errors.New("invalid delivery retry")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE wallet_reconciliation_notification_outbox SET next_attempt_at=now(),updated_at=now() WHERE id=$1 AND status='failed'`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'reconciliation.notification_delivery_retried','notification_delivery',$2)`, actor, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
