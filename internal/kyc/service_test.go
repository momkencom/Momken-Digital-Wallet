package kyc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/evidence"
)

type fakeStore struct {
	submitted  Case
	own        Case
	admin      Case
	reviewed   Case
	approved   Case
	submitErr  error
	reviewErr  error
	approveErr error
	availableEvidence bool
}

func (s *fakeStore) SubmitCase(_ context.Context, c Case) (Case, error) {
	s.submitted = c
	if s.submitErr != nil {
		return Case{}, s.submitErr
	}
	return c, nil
}
func (s *fakeStore) OwnCase(context.Context, string) (Case, error) { return s.own, nil }
func (s *fakeStore) ListCases(context.Context, ListFilter) ([]Case, error) {
	return []Case{s.admin}, nil
}
func (s *fakeStore) AdminCase(context.Context, string) (Case, error) { return s.admin, nil }
func (s *fakeStore) ReviewCase(_ context.Context, _, _ string, in ReviewRequest) (Case, error) {
	if in.Decision == "verify" && !s.availableEvidence { return Case{}, ErrEvidenceRequired }
	if s.reviewErr != nil {
		return Case{}, s.reviewErr
	}
	s.reviewed.Status = StatusApprovedPendingChecker
	s.reviewed.ReasonCode = in.ReasonCode
	if in.Decision == "verify" { s.reviewed.EvidenceReference = "vault-0123456789abcdef0123456789abcdef"; s.reviewed.EvidenceSHA256 = strings.Repeat("a",64) }
	s.reviewed.RiskTier = in.RiskTier
	s.admin = s.reviewed
	return s.reviewed, nil
}
func (s *fakeStore) ApproveCase(context.Context, string, string) (Case, error) {
	if s.approveErr != nil {
		return Case{}, s.approveErr
	}
	s.approved.Status = StatusVerified
	return s.approved, nil
}

func TestSubmitEncryptsProfileAndStoresOnlyHMACDocumentFingerprint(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store, strings.Repeat("e", 32), strings.Repeat("h", 32))
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	expiry := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	request := SubmitRequest{
		UserID: "customer-1", LegalName: "  Daoud Yahya  ", DateOfBirth: "1995-02-03",
		DocumentType: "passport", IssuingCountry: "YE", DocumentNumber: "ab-1234 5678",
		DocumentExpiryDate: &expiry, ConsentVersion: ConsentVersionV1, Consented: true,
	}
	got, err := service.Submit(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusSubmitted || got.DocumentLast4 != "5678" || got.DocumentFingerprint != "" || len(got.ProfileCiphertext) != 0 {
		t.Fatalf("public case must be masked: %+v", got)
	}
	stored := store.submitted
	if stored.DocumentFingerprint == "" || len(stored.DocumentFingerprint) != 64 || stored.DocumentLast4 != "5678" {
		t.Fatalf("store must receive HMAC and masked suffix only: %+v", stored)
	}
	if strings.Contains(string(stored.ProfileCiphertext), "Daoud") || strings.Contains(string(stored.ProfileCiphertext), "1995-02-03") {
		t.Fatal("profile PII must not be stored in plaintext")
	}
	profile, err := service.decryptProfile(stored.ID, stored.UserID, stored.ProfileCiphertext, stored.ProfileKeyVersion)
	if err != nil || profile.LegalName != "Daoud Yahya" || profile.DateOfBirth != "1995-02-03" {
		t.Fatalf("encrypted profile round-trip failed: %+v err=%v", profile, err)
	}
	normalized, err := normalizeDocumentNumber(" AB 1234-5678 ")
	if err != nil || normalized != "AB12345678" {
		t.Fatalf("document normalization failed: %q %v", normalized, err)
	}
	fingerprint := service.fingerprint("YE", "passport", normalized)
	if fingerprint != stored.DocumentFingerprint {
		t.Fatal("normalized document fingerprint is not deterministic")
	}
}

func TestKYCProfileEncryptionRejectsWrongKeyAndTampering(t *testing.T) {
	profile := encryptedProfile{LegalName: "Test Person", DateOfBirth: "1990-01-02"}
	ciphertext, err := encryptProfile(strings.Repeat("e", 32), "case-1", "user-1", profile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decryptProfile(strings.Repeat("x", 32), "case-1", "user-1", 1, ciphertext); err == nil {
		t.Fatal("wrong encryption key must fail")
	}
	if _, err := decryptProfile(strings.Repeat("e", 32), "case-2", "user-1", 1, ciphertext); err == nil {
		t.Fatal("case/user AAD mismatch must fail")
	}
	ciphertext[len(ciphertext)-1] ^= 0xff
	if _, err := decryptProfile(strings.Repeat("e", 32), "case-1", "user-1", 1, ciphertext); err == nil {
		t.Fatal("tampered ciphertext must fail")
	}
}

func TestSubmitRejectsInvalidOrExpiredIdentityEvidence(t *testing.T) {
	service := NewService(&fakeStore{}, strings.Repeat("e", 32), strings.Repeat("h", 32))
	service.now = func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) }
	base := SubmitRequest{UserID: "customer-1", LegalName: "Test Person", DateOfBirth: "1995-01-01", DocumentType: "passport", IssuingCountry: "YE", DocumentNumber: "12345678", ConsentVersion: ConsentVersionV1, Consented: true}
	if _, err := service.Submit(context.Background(), base); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("passport must require expiry date: %v", err)
	}
	expired := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	base.DocumentExpiryDate = &expired
	if _, err := service.Submit(context.Background(), base); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("expired document must fail: %v", err)
	}
	base.DocumentExpiryDate = nil
	base.Consented = false
	if _, err := service.Submit(context.Background(), base); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("missing consent must fail: %v", err)
	}
}

func TestReviewVerificationRequiresVaultEvidenceAndCheckerIsDistinct(t *testing.T) {
	store := &fakeStore{reviewed: Case{ID: "case-1", ReviewedBy: "admin-1"}}
	service := NewService(store, strings.Repeat("e", 32), strings.Repeat("h", 32))
	if _, err := service.Review(context.Background(), "case-1", "admin-1", ReviewRequest{Decision: "verify", ReasonCode: "document_verified", RiskTier: "low"}); !errors.Is(err, ErrEvidenceRequired) {
		t.Fatalf("verification without stored clean evidence must fail: %v", err)
	}
	store.availableEvidence = true
	request := ReviewRequest{Decision: "verify", ReasonCode: "document_verified", RiskTier: "low"}
	if _, err := service.Review(context.Background(), "case-1", "admin-1", request); err != nil {
		t.Fatalf("valid evidence review rejected: %v", err)
	}
	if _, err := service.Approve(context.Background(), "case-1", "admin-1"); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("same reviewer cannot check verification: %v", err)
	}
	if _, err := service.Approve(context.Background(), "case-1", "admin-2"); err != nil {
		t.Fatalf("independent checker approval failed: %v", err)
	}
}

func TestKYCSubmissionFailsClosedWithoutSecrets(t *testing.T) {
	service := NewService(&fakeStore{}, "", "")
	_, err := service.Submit(context.Background(), SubmitRequest{})
	if !errors.Is(err, ErrKYCUnavailable) {
		t.Fatalf("missing KYC secrets must disable submission: %v", err)
	}
}

type onboardingFakeStore struct {
	*fakeStore
	resolvedUserID string
	resolvedHash string
	onboardingHash string
	onboardingCase Case
	resolveErr error
	submitErr error
}
func (s *onboardingFakeStore) ResolveOnboardingContinuation(_ context.Context, tokenHash string) (string,error) {
	s.resolvedHash=tokenHash
	if s.resolveErr!=nil { return "",s.resolveErr }
	return s.resolvedUserID,nil
}
func (s *onboardingFakeStore) SubmitOnboardingCase(_ context.Context, c Case, tokenHash string) (Case,error) {
	s.onboardingCase=c
	s.onboardingHash=tokenHash
	if s.submitErr!=nil { return Case{},s.submitErr }
	return c,nil
}
func (s *onboardingFakeStore) SubmitOnboardingCaseWithEvidenceGrant(_ context.Context, c Case, tokenHash string, grant evidence.UploadGrant) (Case,error) {
	s.onboardingCase=c
	s.onboardingHash=tokenHash
	if grant.CaseID!=c.ID || grant.UserID!=c.UserID || grant.TokenHash=="" { return Case{}, evidence.ErrInvalidUploadGrant }
	if s.submitErr!=nil { return Case{},s.submitErr }
	return c,nil
}
func TestSubmitOnboardingUsesResolvedIdentityAndOnlyTokenHash(t *testing.T) {
	store:=&onboardingFakeStore{fakeStore:&fakeStore{},resolvedUserID:"pending-customer-1"}
	service:=NewService(store,strings.Repeat("e",32),strings.Repeat("h",32))
	service.now=func() time.Time{return time.Date(2026,12,16,12,0,0,0,time.UTC)}
	token:="opaque-onboarding-continuation-token-with-high-entropy"
	sum:=sha256.Sum256([]byte(token))
	expectedHash:=hex.EncodeToString(sum[:])
	expiry:=time.Date(2030,1,1,0,0,0,0,time.UTC)
	got,err:=service.Submit(context.Background(),SubmitRequest{
		OnboardingToken:token,LegalName:"Test Customer",DateOfBirth:"1995-01-01",
		DocumentType:"passport",IssuingCountry:"YE",DocumentNumber:"123456789",
		DocumentExpiryDate:&expiry,ConsentVersion:ConsentVersionV1,Consented:true,
	})
	if err!=nil {t.Fatal(err)}
	if got.Status!=StatusSubmitted || store.onboardingCase.UserID!="pending-customer-1" {
		t.Fatalf("case must be bound to the account resolved by continuation: got=%+v stored=%+v",got,store.onboardingCase)
	}
	if store.resolvedHash!=expectedHash || store.onboardingHash!=expectedHash {
		t.Fatalf("only SHA-256 token hash should be passed to the store: resolved=%q submitted=%q expected=%q",store.resolvedHash,store.onboardingHash,expectedHash)
	}
	if store.submitted.ID!="" {
		t.Fatal("onboarding submission must use atomic continuation store method, not regular submission")
	}
}
func TestSubmitOnboardingRejectsMalformedContinuation(t *testing.T) {
	store:=&onboardingFakeStore{fakeStore:&fakeStore{},resolvedUserID:"pending-customer-1"}
	service:=NewService(store,strings.Repeat("e",32),strings.Repeat("h",32))
	_,err:=service.Submit(context.Background(),SubmitRequest{OnboardingToken:"short"})
	if !errors.Is(err,ErrInvalidRequest) {t.Fatalf("malformed continuation must fail closed: %v",err)}
	if store.resolvedHash!="" {t.Fatal("malformed token must not reach the continuation store")}
}
