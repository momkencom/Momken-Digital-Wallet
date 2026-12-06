package reconciliation

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AlertStore interface {
	ListAlerts(context.Context, AlertFilter, int) ([]Alert, error)
	AcknowledgeAlert(context.Context, string, string) (Alert, error)
}
type PostgresAlertStore struct{ pool *pgxpool.Pool }

func NewPostgresAlertStore(pool *pgxpool.Pool) *PostgresAlertStore {
	return &PostgresAlertStore{pool: pool}
}
func (s *PostgresAlertStore) ListAlerts(ctx context.Context, filter AlertFilter, limit int) ([]Alert, error) {
	if s == nil || s.pool == nil || limit < 1 || limit > 100 {
		return nil, errors.New("invalid alert query")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,run_id,reference,finding,currency,application_status,severity,state,delivery_status,created_at,COALESCE(acknowledged_by,''),acknowledged_at FROM wallet_reconciliation_alerts WHERE ($1='' OR severity=$1) AND ($2='' OR state=$2) ORDER BY CASE severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 ELSE 2 END,created_at DESC,id LIMIT $3`, string(filter.Severity), string(filter.State), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Alert, 0, limit)
	for rows.Next() {
		var a Alert
		if err = rows.Scan(&a.ID, &a.RunID, &a.Reference, &a.Finding, &a.Currency, &a.Status, &a.Severity, &a.State, &a.DeliveryStatus, &a.CreatedAt, &a.AcknowledgedBy, &a.AcknowledgedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *PostgresAlertStore) AcknowledgeAlert(ctx context.Context, id, actor string) (Alert, error) {
	if s == nil || s.pool == nil || id == "" || actor == "" {
		return Alert{}, errors.New("invalid alert acknowledgement")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Alert{}, err
	}
	defer tx.Rollback(ctx)
	var a Alert
	err = tx.QueryRow(ctx, `SELECT id,run_id,reference,finding,currency,application_status,severity,state,delivery_status,created_at,COALESCE(acknowledged_by,''),acknowledged_at FROM wallet_reconciliation_alerts WHERE id=$1 FOR UPDATE`, id).Scan(&a.ID, &a.RunID, &a.Reference, &a.Finding, &a.Currency, &a.Status, &a.Severity, &a.State, &a.DeliveryStatus, &a.CreatedAt, &a.AcknowledgedBy, &a.AcknowledgedAt)
	if err != nil {
		return Alert{}, err
	}
	if a.State == AlertOpen {
		_, err = tx.Exec(ctx, `UPDATE wallet_reconciliation_alerts SET state='acknowledged',acknowledged_by=$2,acknowledged_at=now() WHERE id=$1`, id, actor)
		if err != nil {
			return Alert{}, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'reconciliation.alert_acknowledged','reconciliation_alert',$2)`, actor, id)
		if err != nil {
			return Alert{}, err
		}
		err = tx.QueryRow(ctx, `SELECT state,acknowledged_by,acknowledged_at FROM wallet_reconciliation_alerts WHERE id=$1`, id).Scan(&a.State, &a.AcknowledgedBy, &a.AcknowledgedAt)
		if err != nil {
			return Alert{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return Alert{}, err
	}
	return a, nil
}
