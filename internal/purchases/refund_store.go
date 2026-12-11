package purchases

import (
	"context"
	"errors"
	"math/big"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/transfers"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type RefundStore struct {
	pool *pgxpool.Pool
}

func NewRefundStore(pool *pgxpool.Pool) *RefundStore {
	return &RefundStore{pool: pool}
}

func (s *RefundStore) LockTransfer(ctx context.Context, id string) (func(), error) {
	if s == nil || s.pool == nil || id == "" {
		return nil, errors.New("invalid purchase refund lock")
	}
	conn, err := pgx.ConnectConfig(ctx, s.pool.Config().ConnConfig.Copy())
	if err != nil {
		return nil, err
	}
	const lockKey = "momken-wallet-purchase-refund:"
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1, 0))`, lockKey+id); err != nil {
		_ = conn.Close(context.Background())
		return nil, err
	}
	return func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, lockKey+id)
		_ = conn.Close(context.Background())
	}, nil
}

func (s *RefundStore) Reserve(ctx context.Context, in transfers.Transfer) (transfers.Transfer, bool, error) {
	if s == nil || s.pool == nil {
		return transfers.Transfer{}, false, errors.New("purchase refund store unavailable")
	}
	requested, amountOK := new(big.Int).SetString(in.Amount, 10)
	if in.ID == "" || in.ActorID == "" || in.IdempotencyKey == "" || len(in.RequestFingerprint) != 64 ||
		in.Reference == "" || in.SourceWalletID == "" || in.DestinationWalletID == "" ||
		in.SourceBalanceID == "" || in.DestinationBalanceID == "" || in.Status != transfers.StatusInitiating ||
		in.Precision <= 0 || !amountOK || requested.Sign() <= 0 ||
		(in.Currency != "YER" && in.Currency != "SAR" && in.Currency != "USD") {
		return transfers.Transfer{}, false, transfers.ErrInvalidTransfer
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return transfers.Transfer{}, false, err
	}
	defer tx.Rollback(ctx)
	idempotencyLock := "momken-wallet-purchase-refund-idempotency:" + in.ActorID + ":" + in.IdempotencyKey
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, idempotencyLock); err != nil {
		return transfers.Transfer{}, false, err
	}

	existing, err := scanRefund(tx.QueryRow(ctx, refundSelect+` WHERE actor_user_id=$1 AND idempotency_key=$2`, in.ActorID, in.IdempotencyKey))
	if err == nil {
		if err = tx.Commit(ctx); err != nil {
			return transfers.Transfer{}, false, err
		}
		return existing, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return transfers.Transfer{}, false, err
	}

	var purchaseActor, merchantID, customerWalletID, purchaseSourceBalance, purchaseDestinationBalance string
	var originalAmount, originalFeeAmount, originalMerchantNet, originalFeeBalanceID, currency, purchaseStatus string
	var originalPrecision, originalPolicyVersion, originalFeePolicyVersion int64
	err = tx.QueryRow(ctx, `SELECT actor_user_id,merchant_user_id,source_wallet_id,source_balance_id,destination_balance_id,
		precise_amount::text,amount_precision,currency_policy_version,currency,status,fee_amount::text,merchant_net_amount::text,
		COALESCE(fee_policy_version,0),fee_balance_id
		FROM wallet_purchases WHERE id=$1 FOR UPDATE`, in.DestinationWalletID).Scan(
		&purchaseActor, &merchantID, &customerWalletID, &purchaseSourceBalance, &purchaseDestinationBalance,
		&originalAmount, &originalPrecision, &originalPolicyVersion, &currency, &purchaseStatus,
		&originalFeeAmount, &originalMerchantNet, &originalFeePolicyVersion, &originalFeeBalanceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return transfers.Transfer{}, false, transfers.ErrUnauthorized
		}
		return transfers.Transfer{}, false, err
	}
	if merchantID != in.ActorID || purchaseActor == "" || purchaseActor == in.ActorID ||
		purchaseStatus != transfers.StatusApplied || currency != in.Currency || in.SourceWalletID == customerWalletID {
		return transfers.Transfer{}, false, transfers.ErrUnauthorized
	}
	var authorizedMerchant string
	err = tx.QueryRow(ctx, `SELECT mu.id FROM wallet_users mu
		JOIN wallet_merchants m ON m.user_id=mu.id
		WHERE mu.id=$1 AND mu.role='merchant' AND mu.status='active' AND m.status='active'
		FOR SHARE OF mu,m`, in.ActorID).Scan(&authorizedMerchant)
	if err != nil || authorizedMerchant == "" {
		return transfers.Transfer{}, false, transfers.ErrUnauthorized
	}
	var activeCustomer string
	err = tx.QueryRow(ctx, `SELECT id FROM wallet_users WHERE id=$1 AND status='active' FOR SHARE`, purchaseActor).Scan(&activeCustomer)
	if err != nil || activeCustomer == "" {
		return transfers.Transfer{}, false, transfers.ErrUnauthorized
	}
	var merchantBalance, customerBalance string
	err = tx.QueryRow(ctx, `SELECT blnk_balance_id FROM wallets
		WHERE id=$1 AND owner_user_id=$2 AND currency=$3 AND status='active' AND provisioning_state='ready' FOR SHARE`,
		in.SourceWalletID, in.ActorID, currency).Scan(&merchantBalance)
	if err != nil || merchantBalance == "" || merchantBalance != purchaseDestinationBalance {
		return transfers.Transfer{}, false, transfers.ErrUnauthorized
	}
	err = tx.QueryRow(ctx, `SELECT blnk_balance_id FROM wallets
		WHERE id=$1 AND owner_user_id=$2 AND currency=$3 AND status='active' AND provisioning_state='ready' FOR SHARE`,
		customerWalletID, purchaseActor, currency).Scan(&customerBalance)
	if err != nil || customerBalance == "" || customerBalance != purchaseSourceBalance ||
		in.SourceBalanceID != purchaseDestinationBalance || in.DestinationBalanceID != purchaseSourceBalance {
		return transfers.Transfer{}, false, transfers.ErrUnauthorized
	}
	if in.Precision != originalPrecision || originalPrecision <= 0 || originalPolicyVersion <= 0 {
		return transfers.Transfer{}, false, ErrRefundPolicyMismatch
	}
	original, ok := new(big.Int).SetString(originalAmount, 10)
	if !ok {
		return transfers.Transfer{}, false, errors.New("purchase has invalid precise amount")
	}
	var reservedAmount, reservedFeeAmount string
	err = tx.QueryRow(ctx, `SELECT COALESCE(sum(precise_amount),0)::text,COALESCE(sum(fee_amount),0)::text FROM wallet_purchase_refunds
		WHERE purchase_id=$1 AND status IN ('initiating','pending','applied','unknown')`, in.DestinationWalletID).Scan(&reservedAmount, &reservedFeeAmount)
	if err != nil {
		return transfers.Transfer{}, false, err
	}
	reserved, ok := new(big.Int).SetString(reservedAmount, 10)
	if !ok {
		return transfers.Transfer{}, false, errors.New("purchase refund reservations have invalid precise amount")
	}
	reservedFees, ok := new(big.Int).SetString(reservedFeeAmount, 10)
	if !ok {
		return transfers.Transfer{}, false, errors.New("purchase refund reservations have invalid fee amount")
	}
	originalFee, feeOK := new(big.Int).SetString(originalFeeAmount, 10)
	originalNet, netOK := new(big.Int).SetString(originalMerchantNet, 10)
	if !feeOK || !netOK || new(big.Int).Add(new(big.Int).Set(originalFee), originalNet).Cmp(original) != 0 ||
		(originalFee.Sign() > 0 && (originalFeeBalanceID == "" || originalFeePolicyVersion <= 0 ||
			originalFeeBalanceID == purchaseSourceBalance || originalFeeBalanceID == purchaseDestinationBalance)) {
		return transfers.Transfer{}, false, errors.New("purchase fee allocation is invalid")
	}
	refundFee, refundNet, allocationErr := calculateRefundAllocation(original, originalFee, reserved, reservedFees, requested)
	if allocationErr != nil {
		return transfers.Transfer{}, false, allocationErr
	}
	in.FeeAmount, in.MerchantNetAmount = refundFee.String(), refundNet.String()
	if refundFee.Sign() > 0 {
		in.FeePolicyVersion, in.FeeBalanceID = originalFeePolicyVersion, originalFeeBalanceID
		in.SourceLegs = refundSourceLegs(purchaseDestinationBalance, originalFeeBalanceID, refundNet, refundFee)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO wallet_purchase_refunds(
		id,actor_user_id,purchase_id,idempotency_key,request_fingerprint,reference,source_wallet_id,destination_wallet_id,
		source_balance_id,destination_balance_id,precise_amount,amount_precision,currency_policy_version,currency,description,status,
		fee_amount,merchant_net_amount,fee_policy_version,fee_balance_id
	) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,NULLIF($19,0),$20)
	ON CONFLICT(actor_user_id,idempotency_key) DO NOTHING`,
		in.ID, in.ActorID, in.DestinationWalletID, in.IdempotencyKey, in.RequestFingerprint, in.Reference,
		in.SourceWalletID, customerWalletID, in.SourceBalanceID, in.DestinationBalanceID,
		in.Amount, originalPrecision, originalPolicyVersion, currency, in.Description, in.Status,
		in.FeeAmount, in.MerchantNetAmount, in.FeePolicyVersion, in.FeeBalanceID)
	if err != nil {
		return transfers.Transfer{}, false, err
	}
	created := tag.RowsAffected() == 1
	out, err := scanRefund(tx.QueryRow(ctx, refundSelect+` WHERE actor_user_id=$1 AND idempotency_key=$2`, in.ActorID, in.IdempotencyKey))
	if err != nil {
		return transfers.Transfer{}, false, err
	}
	if created {
		if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id)
			VALUES($1,'merchant.purchase.refund.initiated','wallet_purchase_refund',$2,$2)`, out.ActorID, out.ID); err != nil {
			return transfers.Transfer{}, false, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return transfers.Transfer{}, false, err
	}
	return out, created, nil
}

const refundSelect = `SELECT id,actor_user_id,idempotency_key,request_fingerprint,reference,source_wallet_id,purchase_id,
	source_balance_id,destination_balance_id,precise_amount::text,amount_precision,currency_policy_version,currency,
	description,status,COALESCE(blnk_transaction_id,''),created_at,fee_amount::text,merchant_net_amount::text,COALESCE(fee_policy_version,0),fee_balance_id FROM wallet_purchase_refunds`

func scanRefund(row pgx.Row) (transfers.Transfer, error) {
	var item transfers.Transfer
	err := row.Scan(&item.ID, &item.ActorID, &item.IdempotencyKey, &item.RequestFingerprint, &item.Reference,
		&item.SourceWalletID, &item.DestinationWalletID, &item.SourceBalanceID, &item.DestinationBalanceID,
		&item.Amount, &item.Precision, &item.CurrencyPolicyVersion, &item.Currency, &item.Description,
		&item.Status, &item.BlnkTransactionID, &item.CreatedAt, &item.FeeAmount, &item.MerchantNetAmount,
		&item.FeePolicyVersion, &item.FeeBalanceID)
	if err == nil && item.FeeAmount != "" && item.FeeAmount != "0" {
		fee, feeOK := new(big.Int).SetString(item.FeeAmount, 10)
		net, netOK := new(big.Int).SetString(item.MerchantNetAmount, 10)
		if !feeOK || !netOK || fee.Sign() <= 0 || net.Sign() < 0 || item.FeeBalanceID == "" || item.FeePolicyVersion <= 0 {
			return transfers.Transfer{}, errors.New("stored purchase refund fee allocation is invalid")
		}
		item.SourceLegs = refundSourceLegs(item.SourceBalanceID, item.FeeBalanceID, net, fee)
	}
	return item, err
}

func refundSourceLegs(merchantBalanceID, feeBalanceID string, merchantNet, fee *big.Int) []ledger.SourceLeg {
	legs := make([]ledger.SourceLeg, 0, 2)
	if merchantNet != nil && merchantNet.Sign() > 0 {
		legs = append(legs, ledger.SourceLeg{BalanceID: merchantBalanceID, PreciseAmount: new(big.Int).Set(merchantNet)})
	}
	if fee != nil && fee.Sign() > 0 {
		legs = append(legs, ledger.SourceLeg{BalanceID: feeBalanceID, PreciseAmount: new(big.Int).Set(fee)})
	}
	return legs
}

func (s *RefundStore) Update(ctx context.Context, id, status, txnID string) error {
	if s == nil || s.pool == nil {
		return errors.New("purchase refund store unavailable")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var actor, previous string
	if err = tx.QueryRow(ctx, `SELECT actor_user_id,status FROM wallet_purchase_refunds WHERE id=$1 FOR UPDATE`, id).Scan(&actor, &previous); err != nil {
		return err
	}
	if !transfers.ValidStatusTransition(previous, status) {
		return transfers.ErrInvalidStatusTransition
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_purchase_refunds SET status=$2,blnk_transaction_id=COALESCE(NULLIF($3,''),blnk_transaction_id),updated_at=now() WHERE id=$1`, id, status, txnID); err != nil {
		return err
	}
	if previous != status {
		if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id)
			VALUES($1,$2,'wallet_purchase_refund',$3,$3)`, actor, "merchant.purchase.refund."+status, id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *RefundStore) ListReconciliation(ctx context.Context, limit int) ([]transfers.Transfer, error) {
	if s == nil || s.pool == nil || limit < 1 || limit > 100 {
		return nil, errors.New("invalid purchase refund reconciliation limit")
	}
	rows, err := s.pool.Query(ctx, refundSelect+` WHERE status IN ('initiating','pending','unknown') ORDER BY created_at ASC,id ASC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]transfers.Transfer, 0, limit)
	for rows.Next() {
		item, scanErr := scanRefund(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *RefundStore) GetReconciliation(ctx context.Context, id string) (transfers.Transfer, bool, error) {
	if s == nil || s.pool == nil || id == "" {
		return transfers.Transfer{}, false, errors.New("invalid purchase refund reconciliation request")
	}
	item, err := scanRefund(s.pool.QueryRow(ctx, refundSelect+` WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return transfers.Transfer{}, false, nil
	}
	if err != nil {
		return transfers.Transfer{}, false, err
	}
	return item, true, nil
}

func (s *RefundStore) SaveReconciled(ctx context.Context, item transfers.Transfer) error {
	return s.Update(ctx, item.ID, item.Status, item.BlnkTransactionID)
}

type RefundAuthorizer struct{ pool *pgxpool.Pool }

func NewRefundAuthorizer(pool *pgxpool.Pool) *RefundAuthorizer {
	return &RefundAuthorizer{pool: pool}
}

func (a *RefundAuthorizer) ResolveBalances(ctx context.Context, actor, sourceWallet, purchaseID, currency string) (string, string, error) {
	if a == nil || a.pool == nil || actor == "" || sourceWallet == "" || purchaseID == "" {
		return "", "", transfers.ErrUnauthorized
	}
	var merchantBalance, customerBalance string
	err := a.pool.QueryRow(ctx, `SELECT mw.blnk_balance_id,cw.blnk_balance_id
		FROM wallet_purchases p
		JOIN wallet_merchants m ON m.user_id=p.merchant_user_id AND m.status='active'
		JOIN wallet_users mu ON mu.id=m.user_id AND mu.role='merchant' AND mu.status='active'
		JOIN wallet_users cu ON cu.id=p.actor_user_id AND cu.status='active'
		JOIN wallets mw ON mw.id=$2 AND mw.owner_user_id=$1 AND mw.currency=p.currency AND mw.status='active'
			AND mw.provisioning_state='ready' AND mw.blnk_balance_id=p.destination_balance_id
		JOIN wallets cw ON cw.id=p.source_wallet_id AND cw.owner_user_id=p.actor_user_id AND cw.currency=p.currency
			AND cw.status='active' AND cw.provisioning_state='ready' AND cw.blnk_balance_id=p.source_balance_id
		WHERE p.id=$3 AND p.merchant_user_id=$1 AND p.currency=$4 AND p.status='applied'`,
		actor, sourceWallet, purchaseID, currency).Scan(&merchantBalance, &customerBalance)
	if err != nil || merchantBalance == "" || customerBalance == "" || merchantBalance == customerBalance {
		return "", "", transfers.ErrUnauthorized
	}
	return merchantBalance, customerBalance, nil
}

var _ transfers.Store = (*RefundStore)(nil)
var _ transfers.ReconciliationStore = (*RefundStore)(nil)
var _ transfers.Authorizer = (*RefundAuthorizer)(nil)
