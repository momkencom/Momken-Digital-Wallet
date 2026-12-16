package kyc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/wallets"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestKYCMigrationEnforcesPrivacyMakerCheckerAndImmutableReviews(t *testing.T) {
	migration, err := os.ReadFile("../../migrations/0040_kyc_customer_due_diligence.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(migration)
	for _, fragment := range []string{
		"wallet_kyc_cases", "wallet_kyc_reviews", "document_fingerprint",
		"profile_ciphertext", "approved_pending_checker", "admin.kyc.read",
		"admin.kyc.review", "admin.kyc.approve", "immutable",
	} {
		if !strings.Contains(strings.ToLower(sql), strings.ToLower(fragment)) {
			t.Fatalf("KYC migration missing invariant %q", fragment)
		}
	}
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL KYC migration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_kyc_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		_ = admin.Close(context.Background())
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, _ = admin.Exec(cleanup, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		_ = admin.Close(cleanup)
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 4
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ddl := `CREATE TABLE wallet_users(id TEXT PRIMARY KEY,role TEXT NOT NULL,status TEXT NOT NULL,phone_verified_at TIMESTAMPTZ,updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
	CREATE TABLE wallet_security_audit(id BIGSERIAL PRIMARY KEY,actor_user_id TEXT,action TEXT,target_type TEXT,target_id TEXT,details JSONB NOT NULL DEFAULT '{}'::jsonb,occurred_at TIMESTAMPTZ NOT NULL DEFAULT now());
	CREATE TABLE wallet_permissions(permission_key TEXT PRIMARY KEY,resource TEXT,action TEXT,description TEXT);
	CREATE TABLE wallet_role_permissions(role_key TEXT,permission_key TEXT REFERENCES wallet_permissions(permission_key),PRIMARY KEY(role_key,permission_key));
	CREATE TABLE wallet_merchant_applications(id TEXT PRIMARY KEY,user_id TEXT NOT NULL REFERENCES wallet_users(id),business_name TEXT NOT NULL,status TEXT NOT NULL DEFAULT 'pending',review_reason TEXT NOT NULL DEFAULT '',reviewed_by TEXT REFERENCES wallet_users(id),reviewed_at TIMESTAMPTZ,created_at TIMESTAMPTZ NOT NULL DEFAULT now());
	CREATE TABLE wallet_merchants(user_id TEXT PRIMARY KEY REFERENCES wallet_users(id),business_name TEXT NOT NULL,status TEXT NOT NULL DEFAULT 'active',created_at TIMESTAMPTZ NOT NULL DEFAULT now(),updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
	INSERT INTO wallet_users(id,role,status,phone_verified_at) VALUES
	('admin-maker','admin','active',now()),('admin-checker','admin','active',now()),
	('customer-1','customer','active',now()),('customer-2','customer','active',now());`
	if _, err := pool.Exec(ctx, ddl, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatalf("create isolated schema: %v", err)
	}
	migration, err = os.ReadFile("../../migrations/0040_kyc_customer_due_diligence.sql")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, string(migration), pgx.QueryExecModeSimpleProtocol)
	conn.Release()
	if err != nil {
		t.Fatalf("apply KYC migration: %v", err)
	}
	for _, migrationPath := range []string{"../../migrations/0050_kyc_evidence_objects.sql", "../../migrations/0051_require_clean_kyc_evidence.sql", "../../migrations/0052_kyc_evidence_upload_grants.sql"} {
		migrationBytes, readErr := os.ReadFile(migrationPath)
		if readErr != nil { t.Fatal(readErr) }
		conn, acquireErr := pool.Acquire(ctx)
		if acquireErr != nil { t.Fatal(acquireErr) }
		_, applyErr := conn.Exec(ctx, string(migrationBytes), pgx.QueryExecModeSimpleProtocol)
		conn.Release()
		if applyErr != nil { t.Fatalf("apply %s: %v", migrationPath, applyErr) }
	}
	addCleanEvidence := func(caseID, userID, suffix string) (string, string) {
		t.Helper()
		evidenceID := "vault-" + strings.Repeat(suffix, 32)
		objectKey := "kyc-evidence/" + strings.Repeat(suffix, 64)
		digest := strings.Repeat(suffix, 64)
		_, insertErr := pool.Exec(ctx, "INSERT INTO wallet_kyc_evidence(id,case_id,user_id,object_key,expected_content_type,expected_size,expected_sha256,expires_at) VALUES($1,$2,$3,$4,'image/jpeg',10,$5,now()+interval '10 minutes')", evidenceID,caseID,userID,objectKey,digest)
		if insertErr != nil { t.Fatalf("insert evidence intent: %v",insertErr) }
		if _, updateErr := pool.Exec(ctx, "UPDATE wallet_kyc_evidence SET status='uploaded',uploaded_at=now(),actual_content_type='image/jpeg',actual_size=10,actual_sha256=$2 WHERE id=$1",evidenceID,digest); updateErr != nil { t.Fatalf("mark evidence uploaded: %v",updateErr) }
		if _, updateErr := pool.Exec(ctx, "UPDATE wallet_kyc_evidence SET status='scanning' WHERE id=$1",evidenceID); updateErr != nil { t.Fatalf("mark evidence scanning: %v",updateErr) }
		if _, updateErr := pool.Exec(ctx, "UPDATE wallet_kyc_evidence SET status='available',available_at=now(),scanner_name='clamav',scanner_version='1.4.0',scanner_verdict='clean',scanner_completed_at=now() WHERE id=$1",evidenceID); updateErr != nil { t.Fatalf("mark evidence clean: %v",updateErr) }
		return evidenceID,digest
	}

	insert := `INSERT INTO wallet_kyc_cases(
		id,user_id,document_type,issuing_country,document_expiry_date,document_last4,document_fingerprint,
		profile_ciphertext,profile_key_version,consent_version,consented_at,status,submitted_at)
		VALUES($1,$2,'passport','YE','2030-12-31','1234',$3,$4,1,'kyc-cdd-v1',now(),'submitted',now())`
	if _, err := pool.Exec(ctx, insert, "case-1", "customer-1", strings.Repeat("a", 64), []byte(strings.Repeat("x", 32))); err != nil {
		t.Fatal(err)
	}
	grantHash := strings.Repeat("c", 64)
	grantID := "kyc-upload-grant-" + strings.Repeat("d", 32)
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_kyc_evidence_upload_grants(id,token_hash,case_id,user_id,max_uploads,expires_at) VALUES($1,$2,'case-1','customer-1',4,now()+interval '30 minutes')`, grantID, grantHash); err != nil {
		t.Fatalf("insert case-bound upload grant: %v", err)
	}
	var storedGrantHash string
	if err := pool.QueryRow(ctx, `SELECT token_hash FROM wallet_kyc_evidence_upload_grants WHERE id=$1 AND case_id='case-1' AND user_id='customer-1'`, grantID).Scan(&storedGrantHash); err != nil || storedGrantHash != grantHash {
		t.Fatalf("upload grant must store only its token hash and correct binding: hash=%q err=%v", storedGrantHash, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE wallet_kyc_evidence_upload_grants SET uploads_created=2 WHERE id=$1`, grantID); err == nil {
		t.Fatal("upload grant must not consume more than one upload slot per mutation")
	}
	if _, err := pool.Exec(ctx, `UPDATE wallet_kyc_evidence_upload_grants SET uploads_created=1 WHERE id=$1`, grantID); err != nil {
		t.Fatalf("single upload grant consumption rejected: %v", err)
	}
	if _, err := pool.Exec(ctx, insert, "case-2", "customer-1", strings.Repeat("b", 64), []byte("ciphertext")); err == nil {
		t.Fatal("one user must not have two pending KYC cases")
	}
	if _, err := pool.Exec(ctx, insert, "case-3", "customer-2", strings.Repeat("a", 64), []byte("ciphertext")); err == nil {
		t.Fatal("a document fingerprint must not be reused by another active case")
	}
	if _, err := pool.Exec(ctx, `UPDATE wallet_kyc_cases SET status='approved_pending_checker',reviewed_by='admin-maker',reviewed_at=now(),reason_code='document_verified',risk_tier='low' WHERE id='case-1'`); err == nil {
		t.Fatal("verification proposal must require an evidence reference and digest")
	}
	evidenceID, evidenceDigest := addCleanEvidence("case-1","customer-1","a")
	if _, err := pool.Exec(ctx, `UPDATE wallet_kyc_cases SET status='approved_pending_checker',reviewed_by='admin-maker',reviewed_at=now(),reason_code='document_verified',risk_tier='low' WHERE id='case-1'`); err != nil {
		t.Fatalf("verification with stored clean evidence rejected: %v", err)
	}
	var storedEvidenceID, storedEvidenceDigest string
	if err := pool.QueryRow(ctx, `SELECT evidence_reference,evidence_sha256 FROM wallet_kyc_cases WHERE id='case-1'`).Scan(&storedEvidenceID,&storedEvidenceDigest); err != nil || storedEvidenceID!=evidenceID || strings.TrimSpace(storedEvidenceDigest)!=evidenceDigest {
		t.Fatalf("KYC case must store canonical evidence identity and digest: id=%q digest=%q err=%v",storedEvidenceID,storedEvidenceDigest,err)
	}
	if _, err := pool.Exec(ctx, `UPDATE wallet_kyc_cases SET status='verified',approved_by='admin-maker',approved_at=now() WHERE id='case-1'`); err == nil {
		t.Fatal("reviewer must not approve their own KYC decision")
	}
	if _, err := pool.Exec(ctx, `UPDATE wallet_kyc_cases SET status='verified',approved_by='admin-checker',approved_at=now() WHERE id='case-1'`); err != nil {
		t.Fatalf("independent checker approval rejected: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_kyc_reviews(case_id,actor_user_id,action,reason_code) VALUES('case-1','admin-maker','proposed_verification','document_verified')`); err != nil {
		t.Fatalf("insert immutable review event: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE wallet_kyc_reviews SET reason_code='other' WHERE case_id='case-1'`); err == nil {
		t.Fatal("KYC review history must be immutable")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM wallet_kyc_reviews WHERE case_id='case-1'`); err == nil {
		t.Fatal("KYC review history must not be deleted")
	}
	var verified bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_kyc_cases WHERE user_id='customer-1' AND status='verified' AND (document_expiry_date IS NULL OR document_expiry_date>=CURRENT_DATE))`).Scan(&verified); err != nil || !verified {
		t.Fatalf("verified current identity not queryable: verified=%v err=%v", verified, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_merchant_applications(id,user_id,business_name,status) VALUES('app-customer-2','customer-2','Test Shop','pending')`); err != nil {
		t.Fatal(err)
	}
	merchantStore := wallets.NewPostgresMerchantStore(pool)
	if _, err := merchantStore.ReviewMerchantApplication(ctx, "admin-maker", "app-customer-2", "approved", "business_verified"); !errors.Is(err, wallets.ErrMerchantKYCRequired) {
		t.Fatalf("merchant activation without verified KYC must fail closed: %v", err)
	}
	if _, err := pool.Exec(ctx, insert, "case-4", "customer-2", strings.Repeat("d", 64), []byte(strings.Repeat("y", 32))); err != nil {
		t.Fatal(err)
	}
	addCleanEvidence("case-4","customer-2","b")
	if _, err := pool.Exec(ctx, `UPDATE wallet_kyc_cases SET status='approved_pending_checker',reviewed_by='admin-maker',reviewed_at=now(),reason_code='document_verified',risk_tier='low' WHERE id='case-4'`); err != nil {
		t.Fatalf("second verification with stored clean evidence rejected: %v",err)
	}
	if _, err := pool.Exec(ctx, `UPDATE wallet_kyc_cases SET status='verified',approved_by='admin-checker',approved_at=now() WHERE id='case-4'`); err != nil {
		t.Fatal(err)
	}
	if changed, err := merchantStore.ReviewMerchantApplication(ctx, "admin-maker", "app-customer-2", "approved", "business_verified"); err != nil || !changed {
		t.Fatalf("merchant activation with verified KYC should succeed: changed=%v err=%v", changed, err)
	}
}
