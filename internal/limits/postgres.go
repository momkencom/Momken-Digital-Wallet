package limits

import (
	"context"
	"errors"
	"math/big"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

const policySelect = `SELECT currency,actor_role,operation_type,version,enabled,max_transaction_amount::text,
	daily_amount_limit::text,daily_transaction_limit,monthly_amount_limit::text,monthly_transaction_limit,
	status,created_by,COALESCE(approved_by,''),created_at,approved_at,effective_from,effective_to
	FROM wallet_transaction_limit_policies`

func scanPolicy(row pgx.Row) (Policy, error) {
	var p Policy
	err := row.Scan(&p.Currency, &p.ActorRole, &p.OperationType, &p.Version, &p.Enabled, &p.MaxTransactionAmount,
		&p.DailyAmountLimit, &p.DailyTransactionLimit, &p.MonthlyAmountLimit, &p.MonthlyTransactionLimit,
		&p.Status, &p.CreatedBy, &p.ApprovedBy, &p.CreatedAt, &p.ApprovedAt, &p.EffectiveFrom, &p.EffectiveTo)
	return p, err
}
func policyKey(currency, role, operation string) string {
	return currency + ":" + role + ":" + operation
}

func (s *PostgresStore) CreateDraft(ctx context.Context, p Policy) (Policy, error) {
	if s == nil || s.pool == nil {
		return Policy{}, ErrInvalidPolicy
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Policy{}, err
	}
	defer tx.Rollback(ctx)
	key := policyKey(p.Currency, p.ActorRole, p.OperationType)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "momken-limit-policy:"+key); err != nil {
		return Policy{}, err
	}
	if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version),0)+1 FROM wallet_transaction_limit_policies WHERE currency=$1 AND actor_role=$2 AND operation_type=$3`, p.Currency, p.ActorRole, p.OperationType).Scan(&p.Version); err != nil {
		return Policy{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO wallet_transaction_limit_policies(
		currency,actor_role,operation_type,version,enabled,max_transaction_amount,daily_amount_limit,
		daily_transaction_limit,monthly_amount_limit,monthly_transaction_limit,status,created_by
	) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'draft',$11) RETURNING created_at`,
		p.Currency, p.ActorRole, p.OperationType, p.Version, p.Enabled, p.MaxTransactionAmount, p.DailyAmountLimit,
		p.DailyTransactionLimit, p.MonthlyAmountLimit, p.MonthlyTransactionLimit, p.CreatedBy).Scan(&p.CreatedAt)
	if err != nil {
		return Policy{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'transaction_limit_policy.draft_created','transaction_limit_policy',$2)`, p.CreatedBy, key+":"+strconv.FormatInt(p.Version, 10)); err != nil {
		return Policy{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Policy{}, err
	}
	p.Status = "draft"
	return p, nil
}
func (s *PostgresStore) List(ctx context.Context, currency, role, operation string) ([]Policy, error) {
	if s == nil || s.pool == nil {
		return nil, ErrInvalidPolicy
	}
	rows, err := s.pool.Query(ctx, policySelect+` WHERE ($1='' OR currency=$1) AND ($2='' OR actor_role=$2) AND ($3='' OR operation_type=$3)
		ORDER BY currency,actor_role,operation_type,version DESC`, currency, role, operation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Policy, 0)
	for rows.Next() {
		p, scanErr := scanPolicy(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func (s *PostgresStore) Get(ctx context.Context, currency, role, operation string, version int64) (Policy, error) {
	if s == nil || s.pool == nil {
		return Policy{}, ErrInvalidPolicy
	}
	p, err := scanPolicy(s.pool.QueryRow(ctx, policySelect+` WHERE currency=$1 AND actor_role=$2 AND operation_type=$3 AND version=$4`, currency, role, operation, version))
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{}, ErrNotFound
	}
	return p, err
}
func (s *PostgresStore) Approve(ctx context.Context, currency, role, operation string, version int64, actor string, at time.Time) (Policy, error) {
	if s == nil || s.pool == nil {
		return Policy{}, ErrInvalidPolicy
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Policy{}, err
	}
	defer tx.Rollback(ctx)
	key := policyKey(currency, role, operation)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "momken-limit-policy:"+key); err != nil {
		return Policy{}, err
	}
	p, err := scanPolicy(tx.QueryRow(ctx, policySelect+` WHERE currency=$1 AND actor_role=$2 AND operation_type=$3 AND version=$4 FOR UPDATE`, currency, role, operation, version))
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{}, ErrNotFound
	}
	if err != nil {
		return Policy{}, err
	}
	if p.Status != "draft" {
		return Policy{}, ErrNotDraft
	}
	if p.CreatedBy == actor {
		return Policy{}, ErrSelfApproval
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_transaction_limit_policies SET status='retired',effective_to=$4
		WHERE currency=$1 AND actor_role=$2 AND operation_type=$3 AND status='approved'`, currency, role, operation, at); err != nil {
		return Policy{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE wallet_transaction_limit_policies SET status='approved',approved_by=$5,approved_at=$6,effective_from=$6
		WHERE currency=$1 AND actor_role=$2 AND operation_type=$3 AND version=$4
		RETURNING approved_by,approved_at,effective_from`, currency, role, operation, version, actor, at).Scan(&p.ApprovedBy, &p.ApprovedAt, &p.EffectiveFrom)
	if err != nil {
		return Policy{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'transaction_limit_policy.approved','transaction_limit_policy',$2)`, actor, key+":"+strconv.FormatInt(version, 10)); err != nil {
		return Policy{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Policy{}, err
	}
	p.Status = "approved"
	return p, nil
}

func (s *PostgresStore) Reserve(ctx context.Context, actor, operationID, operationType, amount, currency string, at time.Time) error {
	if s == nil || s.pool == nil {
		return ErrInvalidReservation
	}
	requested, ok := new(big.Int).SetString(amount, 10)
	if !ok || requested.Sign() <= 0 {
		return ErrInvalidReservation
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var role string
	if err = tx.QueryRow(ctx, `SELECT role FROM wallet_users WHERE id=$1 AND status='active' FOR SHARE`, actor).Scan(&role); err != nil {
		return ErrPolicyUnavailable
	}
	if !validActorOperation(role, operationType) {
		return ErrPolicyUnavailable
	}
	key := policyKey(currency, role, operationType)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "momken-limit-policy:"+key); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "momken-limit-reservation:"+actor+":"+key); err != nil {
		return err
	}
	var existingActor, existingRole, existingOperationType, existingCurrency, existingAmount, existingStatus string
	err = tx.QueryRow(ctx, `SELECT actor_user_id,actor_role,operation_type,currency,precise_amount::text,status
		FROM wallet_transaction_limit_reservations WHERE operation_id=$1 FOR UPDATE`, operationID).
		Scan(&existingActor, &existingRole, &existingOperationType, &existingCurrency, &existingAmount, &existingStatus)
	if err == nil {
		if existingActor != actor || existingRole != role || existingOperationType != operationType || existingCurrency != currency || existingAmount != amount {
			return ErrReservationConflict
		}
		if existingStatus == "released" {
			return ErrReservationReleased
		}
		if existingStatus != "reserved" && existingStatus != "applied" {
			return ErrReservationConflict
		}
		return tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var p Policy
	p, err = scanPolicy(tx.QueryRow(ctx, policySelect+` WHERE currency=$1 AND actor_role=$2 AND operation_type=$3 AND status='approved'
		AND effective_from <= $4 AND (effective_to IS NULL OR effective_to > $4) FOR SHARE`, currency, role, operationType, at))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPolicyUnavailable
	}
	if err != nil {
		return err
	}
	if !p.Enabled {
		return ErrPolicyDisabled
	}
	maximum, _ := new(big.Int).SetString(p.MaxTransactionAmount, 10)
	dailyLimit, _ := new(big.Int).SetString(p.DailyAmountLimit, 10)
	monthlyLimit, _ := new(big.Int).SetString(p.MonthlyAmountLimit, 10)
	if requested.Cmp(maximum) > 0 {
		return ErrLimitExceeded
	}
	dayStart := time.Date(at.UTC().Year(), at.UTC().Month(), at.UTC().Day(), 0, 0, 0, 0, time.UTC)
	dayEnd := dayStart.AddDate(0, 0, 1)
	monthStart := time.Date(at.UTC().Year(), at.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	monthEnd := monthStart.AddDate(0, 1, 0)
	var dailyCount, monthlyCount int64
	var dailyAmountText, monthlyAmountText string
	if err = tx.QueryRow(ctx, `SELECT count(*),COALESCE(sum(precise_amount),0)::text FROM wallet_transaction_limit_reservations
		WHERE actor_user_id=$1 AND actor_role=$2 AND operation_type=$3 AND currency=$4 AND status IN ('reserved','applied')
		AND reserved_at >= $5 AND reserved_at < $6`, actor, role, operationType, currency, dayStart, dayEnd).Scan(&dailyCount, &dailyAmountText); err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, `SELECT count(*),COALESCE(sum(precise_amount),0)::text FROM wallet_transaction_limit_reservations
		WHERE actor_user_id=$1 AND actor_role=$2 AND operation_type=$3 AND currency=$4 AND status IN ('reserved','applied')
		AND reserved_at >= $5 AND reserved_at < $6`, actor, role, operationType, currency, monthStart, monthEnd).Scan(&monthlyCount, &monthlyAmountText); err != nil {
		return err
	}
	dailyAmount, ok := new(big.Int).SetString(dailyAmountText, 10)
	if !ok {
		return ErrInvalidReservation
	}
	monthlyAmount, ok := new(big.Int).SetString(monthlyAmountText, 10)
	if !ok {
		return ErrInvalidReservation
	}
	if dailyCount+1 > p.DailyTransactionLimit || new(big.Int).Add(dailyAmount, requested).Cmp(dailyLimit) > 0 ||
		monthlyCount+1 > p.MonthlyTransactionLimit || new(big.Int).Add(monthlyAmount, requested).Cmp(monthlyLimit) > 0 {
		return ErrLimitExceeded
	}
	id := "lim_" + operationID
	_, err = tx.Exec(ctx, `INSERT INTO wallet_transaction_limit_reservations(id,operation_id,actor_user_id,actor_role,operation_type,currency,precise_amount,policy_version,status,reserved_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,'reserved',$9)`, id, operationID, actor, role, operationType, currency, amount, p.Version, at)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *PostgresStore) MarkApplied(ctx context.Context, operationID string) error {
	if s == nil || s.pool == nil || operationID == "" {
		return ErrInvalidReservation
	}
	tag, err := s.pool.Exec(ctx, `UPDATE wallet_transaction_limit_reservations SET status='applied',updated_at=now() WHERE operation_id=$1 AND status='reserved'`, operationID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	var status string
	err = s.pool.QueryRow(ctx, `SELECT status FROM wallet_transaction_limit_reservations WHERE operation_id=$1`, operationID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		// Existing ledger operations created before limit reservations were introduced remain reconcilable.
		return nil
	}
	if err != nil {
		return err
	}
	if status == "applied" {
		return nil
	}
	if status == "released" {
		return ErrReservationReleased
	}
	return ErrReservationConflict
}
func (s *PostgresStore) Release(ctx context.Context, operationID string) error {
	if s == nil || s.pool == nil || operationID == "" {
		return ErrInvalidReservation
	}
	tag, err := s.pool.Exec(ctx, `UPDATE wallet_transaction_limit_reservations SET status='released',updated_at=now() WHERE operation_id=$1 AND status='reserved'`, operationID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	var status string
	err = s.pool.QueryRow(ctx, `SELECT status FROM wallet_transaction_limit_reservations WHERE operation_id=$1`, operationID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		// Existing ledger operations created before limit reservations were introduced remain reconcilable.
		return nil
	}
	if err != nil {
		return err
	}
	if status == "released" {
		return nil
	}
	if status == "applied" {
		return ErrReservationConflict
	}
	return ErrReservationConflict
}

var _ Store = (*PostgresStore)(nil)
