package reconciliation

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresScheduleStore struct{ pool *pgxpool.Pool }

func NewPostgresScheduleStore(pool *pgxpool.Pool) *PostgresScheduleStore {
	return &PostgresScheduleStore{pool: pool}
}
func (s *PostgresScheduleStore) Claim(ctx context.Context, date string, now time.Time, lease time.Duration) (bool, error) {
	if s == nil || s.pool == nil || lease < time.Minute {
		return false, errors.New("invalid scheduler claim")
	}
	day, err := time.Parse("2006-01-02", date)
	if err != nil {
		return false, errors.New("invalid scheduler report date")
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO wallet_reconciliation_schedule_runs(report_date,status,attempts,lease_until,updated_at) VALUES($1,'running',1,$2,$3) ON CONFLICT(report_date) DO UPDATE SET status='running',attempts=wallet_reconciliation_schedule_runs.attempts+1,lease_until=EXCLUDED.lease_until,last_error='',updated_at=EXCLUDED.updated_at WHERE (wallet_reconciliation_schedule_runs.status='failed' AND wallet_reconciliation_schedule_runs.next_attempt_at <= $3) OR (wallet_reconciliation_schedule_runs.status='running' AND wallet_reconciliation_schedule_runs.lease_until < $3)`, day, now.Add(lease), now)
	return tag.RowsAffected() == 1, err
}
func (s *PostgresScheduleStore) Complete(ctx context.Context, date, runID string) error {
	if s == nil || s.pool == nil || runID == "" {
		return errors.New("invalid scheduler completion")
	}
	day, err := time.Parse("2006-01-02", date)
	if err != nil {
		return errors.New("invalid scheduler report date")
	}
	tag, err := s.pool.Exec(ctx, `UPDATE wallet_reconciliation_schedule_runs SET status='completed',run_id=$2,lease_until=NULL,last_error='',updated_at=now() WHERE report_date=$1 AND status='running'`, day, runID)
	if err == nil && tag.RowsAffected() != 1 {
		return errors.New("scheduler claim is no longer active")
	}
	return err
}
func (s *PostgresScheduleStore) Fail(ctx context.Context, date, message string) error {
	if s == nil || s.pool == nil {
		return errors.New("scheduler store unavailable")
	}
	day, err := time.Parse("2006-01-02", date)
	if err != nil {
		return errors.New("invalid scheduler report date")
	}
	_, err = s.pool.Exec(ctx, `UPDATE wallet_reconciliation_schedule_runs SET status='failed',lease_until=NULL,last_error=$2,next_attempt_at=now()+interval '5 minutes',updated_at=now() WHERE report_date=$1 AND status='running'`, day, message)
	return err
}

type ScheduleRun struct {
	ReportDate string     `json:"report_date"`
	Status     string     `json:"status"`
	Attempts   int        `json:"attempts"`
	LeaseUntil *time.Time `json:"lease_until,omitempty"`
	RunID      string     `json:"run_id,omitempty"`
	LastError  string     `json:"last_error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (s *PostgresScheduleStore) List(ctx context.Context, limit int) ([]ScheduleRun, error) {
	if s == nil || s.pool == nil || limit < 1 || limit > 100 {
		return nil, errors.New("invalid scheduler history query")
	}
	rows, err := s.pool.Query(ctx, `SELECT report_date::text,status,attempts,lease_until,COALESCE(run_id,''),last_error,created_at,updated_at FROM wallet_reconciliation_schedule_runs ORDER BY report_date DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ScheduleRun, 0, limit)
	for rows.Next() {
		var item ScheduleRun
		if err = rows.Scan(&item.ReportDate, &item.Status, &item.Attempts, &item.LeaseUntil, &item.RunID, &item.LastError, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
