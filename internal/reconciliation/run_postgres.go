package reconciliation

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRunStore struct{ pool *pgxpool.Pool }

func NewPostgresRunStore(pool *pgxpool.Pool) *PostgresRunStore { return &PostgresRunStore{pool: pool} }
func (s *PostgresRunStore) SaveRun(ctx context.Context, run SavedRun) (SavedRun, error) {
	if s == nil || s.pool == nil || run.ID == "" || run.CreatedBy == "" {
		return SavedRun{}, errors.New("invalid reconciliation run")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SavedRun{}, err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO wallet_reconciliation_runs(id,created_by,created_at,complete,application_record_count,ledger_record_count,scope,completeness_note) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, run.ID, run.CreatedBy, run.CreatedAt, run.Complete, run.ApplicationRecordCount, run.LedgerRecordCount, run.Scope, run.CompletenessNote)
	if err != nil {
		return SavedRun{}, err
	}
	for _, f := range run.Findings {
		_, err = tx.Exec(ctx, `INSERT INTO wallet_reconciliation_findings(run_id,reference,finding,currency,status) VALUES($1,$2,$3,$4,$5)`, run.ID, f.Reference, string(f.Finding), f.Currency, f.Status)
		if err != nil {
			return SavedRun{}, err
		}
	}
	for _, alert := range BuildAlerts(run) {
		_, err = tx.Exec(ctx, `INSERT INTO wallet_reconciliation_alerts(id,run_id,reference,finding,currency,application_status,severity,state,delivery_status,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,'open','not_configured',$8) ON CONFLICT(run_id,reference,finding) DO NOTHING`, alert.ID, alert.RunID, alert.Reference, string(alert.Finding), alert.Currency, alert.Status, string(alert.Severity), alert.CreatedAt)
		if err != nil {
			return SavedRun{}, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO wallet_reconciliation_notification_outbox(id,alert_id,recipient_id,channel)
			SELECT md5($1 || ':' || r.id || ':' || r.channel), $1, r.id, r.channel
			FROM wallet_reconciliation_notification_recipients r
			WHERE r.enabled AND CASE r.minimum_severity WHEN 'critical' THEN 3 WHEN 'high' THEN 2 ELSE 1 END <= CASE $2 WHEN 'critical' THEN 3 WHEN 'high' THEN 2 ELSE 1 END
			ON CONFLICT(alert_id,recipient_id) DO NOTHING`, alert.ID, string(alert.Severity))
		if err != nil {
			return SavedRun{}, err
		}
		_, err = tx.Exec(ctx, `UPDATE wallet_reconciliation_alerts SET delivery_status='pending' WHERE id=$1 AND EXISTS (SELECT 1 FROM wallet_reconciliation_notification_outbox WHERE alert_id=$1)`, alert.ID)
		if err != nil {
			return SavedRun{}, err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'reconciliation.run_created','reconciliation_run',$2)`, run.CreatedBy, run.ID)
	if err != nil {
		return SavedRun{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return SavedRun{}, err
	}
	return run, nil
}
func (s *PostgresRunStore) ListRuns(ctx context.Context, limit int) ([]SavedRun, error) {
	if s == nil || s.pool == nil || limit < 1 || limit > 100 {
		return nil, errors.New("invalid reconciliation run query")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,created_by,created_at,complete,application_record_count,ledger_record_count,scope,completeness_note FROM wallet_reconciliation_runs ORDER BY created_at DESC,id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := make([]SavedRun, 0, limit)
	for rows.Next() {
		var r SavedRun
		if err = rows.Scan(&r.ID, &r.CreatedBy, &r.CreatedAt, &r.Complete, &r.ApplicationRecordCount, &r.LedgerRecordCount, &r.Scope, &r.CompletenessNote); err != nil {
			return nil, err
		}
		r.Findings = []Result{}
		runs = append(runs, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range runs {
		fs, e := s.pool.Query(ctx, `SELECT reference,finding,currency,status FROM wallet_reconciliation_findings WHERE run_id=$1 ORDER BY reference,finding`, runs[i].ID)
		if e != nil {
			return nil, e
		}
		for fs.Next() {
			var f Result
			if e = fs.Scan(&f.Reference, &f.Finding, &f.Currency, &f.Status); e != nil {
				fs.Close()
				return nil, e
			}
			runs[i].Findings = append(runs[i].Findings, f)
		}
		e = fs.Err()
		fs.Close()
		if e != nil {
			return nil, e
		}
	}
	return runs, nil
}
