package kyc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresOnboardingContinuationIsConsumedAtomically(t *testing.T) {
	dsn:=os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn=="" {t.Skip("set MOMKEN_TEST_DATABASE_URL to run KYC PostgreSQL integration tests")}
	ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second)
	defer cancel()
	pool,err:=pgxpool.New(ctx,dsn)
	if err!=nil {t.Fatalf("connect to disposable PostgreSQL database: %v",err)}
	defer pool.Close()

	suffix:=fmt.Sprintf("%d",time.Now().UnixNano())
	userID:="kyc-onboarding-user-"+suffix
	continuationID:="kyc-onboarding-cont-"+suffix
	caseID:="kyc-onboarding-case-"+suffix
	phone:="+967777454765"
	rawToken:="integration-only-token-"+suffix+"-with-entropy"
	sum:=sha256.Sum256([]byte(rawToken))
	tokenHash:=hex.EncodeToString(sum[:])
	now:=time.Now().UTC().Truncate(time.Microsecond)

	if _,err=pool.Exec(ctx,`
		INSERT INTO wallet_users(id,email,password_hash,role,status,phone_e164,phone_verified_at)
		VALUES($1,NULL,'not-a-login-credential','customer','pending_verification',$2,$3)
	`,userID,phone,now);err!=nil {t.Fatalf("insert provisional customer: %v",err)}
	if _,err=pool.Exec(ctx,`
		INSERT INTO wallet_onboarding_continuations(id,user_id,phone_e164,token_hash,created_at,expires_at)
		VALUES($1,$2,$3,$4,$5,$6)
	`,continuationID,userID,phone,tokenHash,now,now.Add(10*time.Minute));err!=nil {t.Fatalf("insert continuation: %v",err)}

	c:=Case{
		ID:caseID,UserID:userID,DocumentType:"national_id",IssuingCountry:"YE",
		DocumentLast4:"5678",DocumentFingerprint:strings.Repeat("a",64),
		ProfileCiphertext:[]byte(strings.Repeat("x",64)),ProfileKeyVersion:1,
		ConsentVersion:ConsentVersionV1,ConsentedAt:now,Status:StatusSubmitted,
		SubmittedAt:now,CreatedAt:now,UpdatedAt:now,
	}
	store:=NewPostgresStore(pool)
	stored,err:=store.SubmitOnboardingCase(ctx,c,tokenHash)
	if err!=nil {t.Fatalf("valid continuation should submit KYC atomically: %v",err)}
	if stored.ID!=caseID || stored.UserID!=userID || stored.Status!=StatusSubmitted {
		t.Fatalf("unexpected persisted KYC case: %+v",stored)
	}
	var consumedAt *time.Time
	if err=pool.QueryRow(ctx,`SELECT consumed_at FROM wallet_onboarding_continuations WHERE id=$1`,continuationID).Scan(&consumedAt);err!=nil {t.Fatal(err)}
	if consumedAt==nil {t.Fatal("continuation must be consumed in the same transaction as KYC insertion")}
	if _,err=store.SubmitOnboardingCase(ctx,c,tokenHash);err!=ErrInvalidState {
		t.Fatalf("a consumed continuation must not submit a second case: %v",err)
	}
}
