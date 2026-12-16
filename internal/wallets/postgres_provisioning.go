package wallets

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresProvisioningStore struct{ pool *pgxpool.Pool }

func NewPostgresProvisioningStore(pool *pgxpool.Pool) *PostgresProvisioningStore {
	return &PostgresProvisioningStore{pool: pool}
}

func (s *PostgresProvisioningStore) BeginCustomerActivation(ctx context.Context, userID string) error {
	if s == nil || s.pool == nil || userID == "" {
		return ErrProvisioningUnavailable
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var changed string
	err = tx.QueryRow(ctx, `
		UPDATE wallet_users
		SET status='pending_activation',updated_at=now()
		WHERE id=$1 AND role='customer' AND status='pending_verification'
		  AND phone_verified_at IS NOT NULL
		  AND EXISTS (SELECT 1 FROM wallet_kyc_cases k WHERE k.user_id=wallet_users.id AND k.status='verified')
		RETURNING id
	`, userID).Scan(&changed)
	if errors.Is(err, pgx.ErrNoRows) {
		var status string
		var verified bool
		if qerr:=tx.QueryRow(ctx,`
			SELECT u.status, EXISTS(SELECT 1 FROM wallet_kyc_cases k WHERE k.user_id=u.id AND k.status='verified')
			FROM wallet_users u WHERE u.id=$1 AND u.role='customer' AND u.phone_verified_at IS NOT NULL
		`,userID).Scan(&status,&verified); qerr!=nil || !verified || (status!="pending_activation" && status!="active") {
			return ErrProvisioningNotAllowed
		}
		return tx.Commit(ctx)
	}
	if err != nil {
		return err
	}
	if _,err=tx.Exec(ctx,`INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'kyc.customer.activation_started','user',$1)`,userID);err!=nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) CompleteCustomerActivation(ctx context.Context, userID string) error {
	if s == nil || s.pool == nil || userID == "" {
		return ErrProvisioningUnavailable
	}
	tx,err:=s.pool.Begin(ctx)
	if err!=nil{return err}
	defer tx.Rollback(ctx)
	var activated string
	err=tx.QueryRow(ctx,`
		UPDATE wallet_users u SET status='active',updated_at=now()
		WHERE u.id=$1 AND u.role='customer' AND u.status='pending_activation'
		  AND u.phone_verified_at IS NOT NULL AND u.blnk_identity_state='ready'
		  AND EXISTS (SELECT 1 FROM wallet_kyc_cases k WHERE k.user_id=u.id AND k.status='verified')
		  AND (SELECT count(*) FROM wallets w WHERE w.owner_user_id=u.id AND w.status='active'
		       AND w.provisioning_state='ready' AND w.blnk_balance_id IS NOT NULL)=3
		RETURNING u.id
	`,userID).Scan(&activated)
	if errors.Is(err,pgx.ErrNoRows) {
		var alreadyComplete bool
		qerr:=tx.QueryRow(ctx,`
			SELECT u.status='active' AND u.blnk_identity_state='ready'
			  AND EXISTS (SELECT 1 FROM wallet_kyc_cases k WHERE k.user_id=u.id AND k.status='verified')
			  AND (SELECT count(*) FROM wallets w WHERE w.owner_user_id=u.id AND w.status='active'
			       AND w.provisioning_state='ready' AND w.blnk_balance_id IS NOT NULL)=3
			FROM wallet_users u WHERE u.id=$1
		`,userID).Scan(&alreadyComplete)
		if qerr!=nil || !alreadyComplete { return ErrProvisioningNeedsReview }
		return tx.Commit(ctx)
	}
	if err!=nil{return err}
	if _,err=tx.Exec(ctx,`INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'kyc.customer.activated','user',$1)`,userID);err!=nil{return err}
	return tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) IdentityState(ctx context.Context, userID string) (string, string, error) {
	var identityID, state string
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(blnk_identity_id,''),blnk_identity_state FROM wallet_users WHERE id=$1 AND status IN ('active','pending_activation')`, userID).Scan(&identityID, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrProvisioningNotAllowed
	}
	return identityID, state, err
}

func (s *PostgresProvisioningStore) ClaimIdentity(ctx context.Context, userID string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var claimedID string
	err = tx.QueryRow(ctx, `UPDATE wallet_users SET blnk_identity_state='creating',updated_at=now()
		WHERE id=$1 AND status IN ('active','pending_activation') AND blnk_identity_state='not_started' RETURNING id`, userID).Scan(&claimedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'wallet.identity.provisioning_started','user',$1)`, userID); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) MarkIdentityReady(ctx context.Context, userID, identityID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var actor string
	err = tx.QueryRow(ctx, `UPDATE wallet_users SET blnk_identity_id=$2,blnk_identity_state='ready',updated_at=now()
		WHERE id=$1 AND blnk_identity_state='creating' RETURNING id`, userID, identityID).Scan(&actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrProvisioningNeedsReview
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'wallet.identity.ready','identity',$2)`, actor, identityID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) MarkIdentityUnknown(ctx context.Context, userID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var actor string
	err = tx.QueryRow(ctx, `UPDATE wallet_users SET blnk_identity_state='unknown',updated_at=now()
		WHERE id=$1 AND blnk_identity_state='creating' RETURNING id`, userID).Scan(&actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'wallet.identity.unknown','user',$1)`, actor); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) EnsureWallet(ctx context.Context, userID, currency, walletID string) (Wallet, error) {
	_, err := s.pool.Exec(ctx, `INSERT INTO wallets(id,owner_user_id,blnk_balance_id,currency,status,provisioning_state)
		VALUES($1,$2,NULL,$3,'frozen','pending') ON CONFLICT(owner_user_id,currency) DO NOTHING`, walletID, userID, currency)
	if err != nil {
		return Wallet{}, err
	}
	var wallet Wallet
	err = s.pool.QueryRow(ctx, `SELECT id,currency,status,provisioning_state,COALESCE(blnk_balance_id,'')
		FROM wallets WHERE owner_user_id=$1 AND currency=$2`, userID, currency).
		Scan(&wallet.ID, &wallet.Currency, &wallet.Status, &wallet.ProvisioningState, &wallet.BlnkBalanceID)
	return wallet, err
}

func (s *PostgresProvisioningStore) ClaimWallet(ctx context.Context, walletID string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var actor string
	err = tx.QueryRow(ctx, `UPDATE wallets SET provisioning_state='creating',updated_at=now()
		WHERE id=$1 AND provisioning_state='pending' AND status='frozen' RETURNING owner_user_id`, walletID).Scan(&actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'wallet.balance.provisioning_started','wallet',$2)`, actor, walletID); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) MarkWalletReady(ctx context.Context, walletID, balanceID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var actor string
	err = tx.QueryRow(ctx, `UPDATE wallets SET blnk_balance_id=$2,status='active',provisioning_state='ready',updated_at=now()
		WHERE id=$1 AND provisioning_state='creating' AND status='frozen' RETURNING owner_user_id`, walletID, balanceID).Scan(&actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrProvisioningNeedsReview
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'wallet.balance.ready','wallet',$2)`, actor, walletID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) MarkWalletUnknown(ctx context.Context, walletID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var actor string
	err = tx.QueryRow(ctx, `UPDATE wallets SET status='frozen',provisioning_state='unknown',updated_at=now()
		WHERE id=$1 AND provisioning_state='creating' RETURNING owner_user_id`, walletID).Scan(&actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'wallet.balance.unknown','wallet',$2)`, actor, walletID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) ListWallets(ctx context.Context, userID string) ([]Wallet, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,currency,status,provisioning_state,COALESCE(blnk_balance_id,'')
		FROM wallets WHERE owner_user_id=$1
		ORDER BY CASE currency WHEN 'YER' THEN 1 WHEN 'SAR' THEN 2 WHEN 'USD' THEN 3 ELSE 4 END`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Wallet, 0, 3)
	for rows.Next() {
		var wallet Wallet
		if err := rows.Scan(&wallet.ID, &wallet.Currency, &wallet.Status, &wallet.ProvisioningState, &wallet.BlnkBalanceID); err != nil {
			return nil, err
		}
		result = append(result, wallet)
	}
	return result, rows.Err()
}

// ListAdminWallets returns a bounded, read-only administrative wallet index.
func (s *PostgresProvisioningStore) ListAdminWallets(ctx context.Context, limit int) ([]AdminWallet, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("invalid admin wallet list limit")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,owner_user_id,currency,status,provisioning_state,created_at,updated_at
		FROM wallets ORDER BY created_at DESC,id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]AdminWallet, 0, limit)
	for rows.Next() {
		var item AdminWallet
		if err := rows.Scan(&item.ID, &item.OwnerUserID, &item.Currency, &item.Status, &item.ProvisioningState, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ListAdminAuditEvents returns a bounded, read-only audit timeline. It deliberately
// omits request payloads, credentials, and other sensitive metadata.
func (s *PostgresProvisioningStore) ListAdminAuditEvents(ctx context.Context, limit int) ([]AdminAuditEvent, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("invalid admin audit limit")
	}
	rows, err := s.pool.Query(ctx, `SELECT a.id,COALESCE(a.actor_user_id,''),COALESCE(u.email,''),a.action,a.target_type,a.target_id,a.correlation_id,a.occurred_at,a.details
 FROM wallet_security_audit a LEFT JOIN wallet_users u ON u.id=a.actor_user_id
 ORDER BY a.occurred_at DESC,a.id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]AdminAuditEvent, 0, limit)
	for rows.Next() {
		var item AdminAuditEvent
		if err := rows.Scan(&item.ID, &item.ActorUserID, &item.ActorEmail, &item.Action, &item.TargetType, &item.TargetID, &item.CorrelationID, &item.OccurredAt, &item.Details); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ListAdminCustomers returns a bounded customer-only index with wallet counts.
func (s *PostgresProvisioningStore) ListAdminCustomers(ctx context.Context, limit int) ([]AdminCustomer, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("invalid admin customer limit")
	}
	rows, err := s.pool.Query(ctx, `SELECT u.id,COALESCE(u.email,''),u.role,u.status,u.account_number,COALESCE(u.phone_e164,''),u.phone_verified_at,u.created_at,COUNT(w.id)::int
 FROM wallet_users u LEFT JOIN wallets w ON w.owner_user_id=u.id
 WHERE u.role='customer' GROUP BY u.id ORDER BY u.created_at DESC,u.id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]AdminCustomer, 0, limit)
	for rows.Next() {
		var item AdminCustomer
		if err := rows.Scan(&item.ID, &item.Email, &item.Role, &item.Status, &item.AccountNumber, &item.PhoneE164, &item.PhoneVerifiedAt, &item.CreatedAt, &item.WalletCount); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// GetAdminCustomer returns one customer and safe wallet metadata, never ledger IDs.
func (s *PostgresProvisioningStore) GetAdminCustomer(ctx context.Context, id string) (AdminCustomerDetail, error) {
	var item AdminCustomerDetail
	err := s.pool.QueryRow(ctx, `SELECT id,COALESCE(email,''),role,status,account_number,COALESCE(phone_e164,''),phone_verified_at,created_at
 FROM wallet_users WHERE id=$1 AND role='customer'`, id).Scan(&item.ID, &item.Email, &item.Role, &item.Status, &item.AccountNumber, &item.PhoneE164, &item.PhoneVerifiedAt, &item.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AdminCustomerDetail{}, ErrAdminCustomerNotFound
	}
	if err != nil {
		return AdminCustomerDetail{}, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id,owner_user_id,currency,status,provisioning_state,created_at,updated_at FROM wallets WHERE owner_user_id=$1 ORDER BY created_at DESC,id DESC`, id)
	if err != nil {
		return AdminCustomerDetail{}, err
	}
	defer rows.Close()
	item.Wallets = make([]AdminWallet, 0)
	for rows.Next() {
		var wallet AdminWallet
		if err := rows.Scan(&wallet.ID, &wallet.OwnerUserID, &wallet.Currency, &wallet.Status, &wallet.ProvisioningState, &wallet.CreatedAt, &wallet.UpdatedAt); err != nil {
			return AdminCustomerDetail{}, err
		}
		item.Wallets = append(item.Wallets, wallet)
	}
	return item, rows.Err()
}

// ListAdminStaff returns non-customer accounts using only fields safe for the admin index.
func (s *PostgresProvisioningStore) ListAdminStaff(ctx context.Context, limit int) ([]AdminStaff, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("invalid admin staff limit")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,COALESCE(email,''),role,status,created_at
 FROM wallet_users WHERE role IN ('merchant','agent','operations','admin')
 ORDER BY created_at DESC,id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]AdminStaff, 0, limit)
	for rows.Next() {
		var item AdminStaff
		if err := rows.Scan(&item.ID, &item.Email, &item.Role, &item.Status, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ListAdminRoles returns the RBAC catalog and each role's current permission keys.
func (s *PostgresProvisioningStore) ListAdminRoles(ctx context.Context) ([]AdminRole, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.role_key,r.description,
 COALESCE(array_agg(rp.permission_key ORDER BY rp.permission_key) FILTER (WHERE rp.permission_key IS NOT NULL), ARRAY[]::text[])
 FROM wallet_roles r LEFT JOIN wallet_role_permissions rp ON rp.role_key=r.role_key
 GROUP BY r.role_key,r.description ORDER BY r.role_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]AdminRole, 0)
	for rows.Next() {
		var item AdminRole
		if err := rows.Scan(&item.Key, &item.Description, &item.PermissionKeys); err != nil {
			return nil, err
		}
		if item.PermissionKeys == nil {
			item.PermissionKeys = []string{}
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ListAdminPermissions returns the complete permission catalog without internal metadata.
func (s *PostgresProvisioningStore) ListAdminPermissions(ctx context.Context) ([]AdminPermission, error) {
	rows, err := s.pool.Query(ctx, `SELECT permission_key,resource,action,description
 FROM wallet_permissions ORDER BY resource,action,permission_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]AdminPermission, 0)
	for rows.Next() {
		var item AdminPermission
		if err := rows.Scan(&item.Key, &item.Resource, &item.Action, &item.Description); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// HasAdminPermission returns true only for an explicit role-permission grant.
func (s *PostgresProvisioningStore) HasAdminPermission(ctx context.Context, role, permission string) (bool, error) {
	var allowed bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (
  SELECT 1 FROM wallet_role_permissions rp
  JOIN wallet_roles r ON r.role_key=rp.role_key
  JOIN wallet_permissions p ON p.permission_key=rp.permission_key
  WHERE rp.role_key=$1 AND rp.permission_key=$2
 )`, role, permission).Scan(&allowed)
	return allowed, err
}

// SetAdminRolePermission atomically changes one explicit grant and records its
// before/after state in the append-only security audit stream.
func (s *PostgresProvisioningStore) SetAdminRolePermission(ctx context.Context, actorID, role, permission string, granted bool, reason, correlationID string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	// Serialize permission changes and revalidate the actor inside the same
	// transaction to prevent a stale preflight authorization from being reused.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(731904221)`); err != nil {
		return false, err
	}
	var actorRole string
	err = tx.QueryRow(ctx, `SELECT role FROM wallet_users WHERE id=$1 AND status='active' FOR UPDATE`, actorID).Scan(&actorRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrAdminAccessActorUnavailable
	}
	if err != nil {
		return false, err
	}
	var actorCanManage bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_role_permissions WHERE role_key=$1 AND permission_key='admin.roles.manage')`, actorRole).Scan(&actorCanManage); err != nil {
		return false, err
	}
	if !actorCanManage {
		return false, ErrAdminRolePermissionDenied
	}
	var roleExists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_roles WHERE role_key=$1)`, role).Scan(&roleExists); err != nil {
		return false, err
	}
	if !roleExists {
		return false, ErrAdminRoleNotFound
	}
	var permissionExists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_permissions WHERE permission_key=$1)`, permission).Scan(&permissionExists); err != nil {
		return false, err
	}
	if !permissionExists {
		return false, ErrAdminPermissionNotFound
	}
	if !granted && role == "admin" && permission == "admin.roles.manage" {
		return false, ErrAdminRolePermissionProtected
	}
	var before bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_role_permissions WHERE role_key=$1 AND permission_key=$2)`, role, permission).Scan(&before); err != nil {
		return false, err
	}
	if before == granted {
		return false, tx.Commit(ctx)
	}
	if granted {
		_, err = tx.Exec(ctx, `INSERT INTO wallet_role_permissions(role_key,permission_key) VALUES($1,$2)`, role, permission)
	} else {
		_, err = tx.Exec(ctx, `DELETE FROM wallet_role_permissions WHERE role_key=$1 AND permission_key=$2`, role, permission)
	}
	if err != nil {
		return false, err
	}
	details, err := json.Marshal(map[string]any{"actor_role": actorRole, "authority_permission": "admin.roles.manage", "permission_key": permission, "granted_before": before, "granted_after": granted, "reason_code": reason})
	if err != nil {
		return false, err
	}
	action := "admin.role_permission.granted"
	if !granted {
		action = "admin.role_permission.revoked"
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id,details) VALUES($1,$2,'role',$3,$4,$5)`, actorID, action, role, correlationID, details); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// SetAdminStaffRole changes a non-customer account role and appends the audit
// event in the same transaction. A shared advisory lock serializes admin
// membership changes with role-permission mutations.
func (s *PostgresProvisioningStore) SetAdminStaffRole(ctx context.Context, actorID, targetID, role, reason, correlationID string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(731904221)`); err != nil {
		return false, err
	}
	// Re-check actor authority after acquiring the shared lock. This prevents
	// concurrent role demotion or grant revocation from racing authorization.
	var actorRole string
	err = tx.QueryRow(ctx, `SELECT role FROM wallet_users WHERE id=$1 AND status='active' FOR UPDATE`, actorID).Scan(&actorRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrAdminStaffActorUnavailable
	}
	if err != nil {
		return false, err
	}
	var actorCanManage bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_role_permissions WHERE role_key=$1 AND permission_key='admin.users.manage')`, actorRole).Scan(&actorCanManage); err != nil {
		return false, err
	}
	if !actorCanManage {
		return false, ErrAdminStaffPermissionDenied
	}
	if role == "admin" {
		var actorCanElevate bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_role_permissions WHERE role_key=$1 AND permission_key='admin.roles.manage')`, actorRole).Scan(&actorCanElevate); err != nil {
			return false, err
		}
		if !actorCanElevate {
			return false, ErrAdminStaffElevationDenied
		}
	}
	var beforeRole, status string
	err = tx.QueryRow(ctx, `SELECT role,status FROM wallet_users WHERE id=$1 AND role IN ('merchant','agent','operations','admin') AND status <> 'closed' FOR UPDATE`, targetID).Scan(&beforeRole, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrAdminStaffNotFound
	}
	if err != nil {
		return false, err
	}
	if actorID == targetID {
		return false, ErrAdminStaffSelfChange
	}
	if beforeRole == role {
		return false, tx.Commit(ctx)
	}
	if beforeRole == "admin" && role != "admin" && status == "active" {
		var remaining int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM wallet_users WHERE role='admin' AND status='active' AND id<>$1`, targetID).Scan(&remaining); err != nil {
			return false, err
		}
		if remaining == 0 {
			return false, ErrAdminLastAdministrator
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_users SET role=$2,updated_at=now() WHERE id=$1`, targetID, role); err != nil {
		return false, err
	}
	authority := []string{"admin.users.manage"}
	if role == "admin" {
		authority = append(authority, "admin.roles.manage")
	}
	details, err := json.Marshal(map[string]any{"actor_role": actorRole, "authority_permissions": authority, "role_before": beforeRole, "role_after": role, "reason_code": reason})
	if err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id,details) VALUES($1,'admin.staff.role_changed','user',$2,$3,$4)`, actorID, targetID, correlationID, details); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) CreateAdminStaffInvitation(ctx context.Context, actorID, email, role, tokenHash string, expires time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(731904221)`); err != nil {
		return err
	}
	var actorRole string
	if err = tx.QueryRow(ctx, `SELECT role FROM wallet_users WHERE id=$1 AND status=$$active$$ FOR UPDATE`, actorID).Scan(&actorRole); err != nil {
		return err
	}
	var canManage, canElevate bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_role_permissions WHERE role_key=$1 AND permission_key=$$admin.users.manage$$), EXISTS(SELECT 1 FROM wallet_role_permissions WHERE role_key=$1 AND permission_key=$$admin.roles.manage$$)`, actorRole).Scan(&canManage, &canElevate); err != nil {
		return err
	}
	if !canManage || (role == "admin" && !canElevate) {
		return ErrAdminStaffPermissionDenied
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_users WHERE lower(email)=$1) OR EXISTS(SELECT 1 FROM wallet_staff_invitations WHERE lower(email)=$1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at>now())`, email).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrStaffInvitationEmailExists
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_staff_invitations(id,email,role,token_hash,invited_by,expires_at) VALUES($1,$2,$3,$4,$5,$6)`, tokenHash[:32], email, role, tokenHash, actorID, expires); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,details) VALUES($1,$$admin.staff.invited$$,$$staff_invitation$$,$2,jsonb_build_object($$email$$,$3,$$role$$,$4))`, actorID, tokenHash[:32], email, role); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) AcceptAdminStaffInvitation(ctx context.Context, tokenHash, passwordHash, userID, phone string) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(731904221)`); err != nil {
		return "", err
	}
	var email, role, actor string
	err = tx.QueryRow(ctx, `SELECT email,role,invited_by FROM wallet_staff_invitations WHERE token_hash=$1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at>now() FOR UPDATE`, tokenHash).Scan(&email, &role, &actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrStaffInvitationInvalid
	}
	if err != nil {
		return "", err
	}
	// An invitation is not a durable grant of authority: the inviter must still
	// be active and retain the permissions that authorized the invitation.
	var inviterRole string
	if err = tx.QueryRow(ctx, `SELECT role FROM wallet_users WHERE id=$1 AND status=$$active$$ FOR UPDATE`, actor).Scan(&inviterRole); err != nil {
		return "", ErrStaffInvitationInvalid
	}
	var canManage, canElevate bool
	if err = tx.QueryRow(ctx, `SELECT
		EXISTS(SELECT 1 FROM wallet_role_permissions WHERE role_key=$1 AND permission_key=$$admin.users.manage$$),
		EXISTS(SELECT 1 FROM wallet_role_permissions WHERE role_key=$1 AND permission_key=$$admin.roles.manage$$)`, inviterRole).Scan(&canManage, &canElevate); err != nil {
		return "", err
	}
	if !canManage || (role == "admin" && !canElevate) {
		return "", ErrStaffInvitationInvalid
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_users(id,email,password_hash,role,status,created_at,phone_e164) VALUES($1,$2,$3,$4,'pending_verification',now(),$5)`, userID, email, passwordHash, role, phone); err != nil {
		return "", ErrStaffInvitationEmailExists
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_staff_invitations SET accepted_at=now() WHERE token_hash=$1`, tokenHash); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,details) VALUES($1,$$admin.staff.invitation_accepted$$,$$user$$,$2,jsonb_build_object($$role$$,$3,$$invited_by$$,$4))`, userID, userID, role, actor); err != nil {
		return "", err
	}
	return userID, tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) SetAdminStaffStatus(ctx context.Context, actorID, targetID, status, reason, correlationID string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(731904221)`); err != nil {
		return false, err
	}
	var actorRole string
	err = tx.QueryRow(ctx, `SELECT role FROM wallet_users WHERE id=$1 AND status=$$active$$ FOR UPDATE`, actorID).Scan(&actorRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrAdminStaffActorUnavailable
	}
	if err != nil {
		return false, err
	}
	var allowed bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_role_permissions WHERE role_key=$1 AND permission_key=$$admin.users.manage$$)`, actorRole).Scan(&allowed); err != nil {
		return false, err
	}
	if !allowed {
		return false, ErrAdminStaffPermissionDenied
	}
	var before, role string
	err = tx.QueryRow(ctx, `SELECT status,role FROM wallet_users WHERE id=$1 AND role IN ($$merchant$$,$$agent$$,$$operations$$,$$admin$$) AND status<>$$closed$$ FOR UPDATE`, targetID).Scan(&before, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrStaffNotFound
	}
	if err != nil {
		return false, err
	}
	if actorID == targetID && status == "suspended" {
		return false, ErrStaffSelfSuspend
	}
	if before == status {
		return false, tx.Commit(ctx)
	}
	if role == "admin" && before == "active" && status == "suspended" {
		var count int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM wallet_users WHERE role=$$admin$$ AND status=$$active$$ AND id<>$1`, targetID).Scan(&count); err != nil {
			return false, err
		}
		if count == 0 {
			return false, ErrStaffLastAdministrator
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_users SET status=$2,updated_at=now() WHERE id=$1`, targetID, status); err != nil {
		return false, err
	}
	if status == "suspended" {
		if _, err = tx.Exec(ctx, `UPDATE wallet_auth_sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, targetID); err != nil {
			return false, err
		}
	}
	action := "admin.staff.reactivated"
	if status == "suspended" {
		action = "admin.staff.suspended"
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id,details) VALUES($1,$2,chr(117)||chr(115)||chr(101)||chr(114),$3,$4,jsonb_build_object($$status_before$$,$5,$$status_after$$,$6,$$reason_code$$,$7,$$sessions_revoked$$,$8))`, actorID, action, targetID, correlationID, before, status, reason, status == "suspended"); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (s *PostgresProvisioningStore) ListAdminStaffInvitations(ctx context.Context, limit int) ([]AdminStaffInvitation, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,email,role,expires_at,created_at
		FROM wallet_staff_invitations
		WHERE accepted_at IS NULL AND revoked_at IS NULL AND expires_at>now()
		ORDER BY created_at DESC,id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]AdminStaffInvitation, 0)
	for rows.Next() {
		var item AdminStaffInvitation
		if err := rows.Scan(&item.ID, &item.Email, &item.Role, &item.ExpiresAt, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PostgresProvisioningStore) RevokeAdminStaffInvitation(ctx context.Context, actorID, invitationID, reason, correlationID string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(731904221)`); err != nil {
		return false, err
	}
	var actorRole string
	err = tx.QueryRow(ctx, `SELECT role FROM wallet_users WHERE id=$1 AND status=$$active$$ FOR UPDATE`, actorID).Scan(&actorRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrAdminStaffActorUnavailable
	}
	if err != nil {
		return false, err
	}
	var allowed bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_role_permissions WHERE role_key=$1 AND permission_key=$$admin.users.manage$$)`, actorRole).Scan(&allowed); err != nil {
		return false, err
	}
	if !allowed {
		return false, ErrAdminStaffPermissionDenied
	}
	var email, role string
	err = tx.QueryRow(ctx, `UPDATE wallet_staff_invitations SET revoked_at=now()
		WHERE id=$1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at>now()
		RETURNING email,role`, invitationID).Scan(&email, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrStaffInvitationNotFound
	}
	if err != nil {
		return false, err
	}
	details, err := json.Marshal(map[string]any{"email": email, "role": role, "reason_code": reason})
	if err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id,details)
		VALUES($1,$$admin.staff.invitation_revoked$$,$$staff_invitation$$,$2,$3,$4)`, actorID, invitationID, correlationID, details); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
