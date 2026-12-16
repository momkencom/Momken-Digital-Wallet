package kyc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
)

type Service struct {
	store             Store
	encryptionSecret  string
	fingerprintSecret string
	now               func() time.Time
}

func NewService(store Store, encryptionSecret, fingerprintSecret string) *Service {
	return &Service{store: store, encryptionSecret: encryptionSecret, fingerprintSecret: fingerprintSecret, now: func() time.Time { return time.Now().UTC() }}
}

var countryCodePattern = regexp.MustCompile(`^[A-Z]{2}$`)
var evidenceReferencePattern = regexp.MustCompile(`^vault-[A-Za-z0-9_-]{12,120}$`)
var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Service) Submit(ctx context.Context, in SubmitRequest) (Case, error) {
	if s == nil || s.store == nil || len(s.encryptionSecret) < 32 || len(s.fingerprintSecret) < 32 {
		return Case{}, ErrKYCUnavailable
	}
	now := s.now().UTC()
	in.UserID = strings.TrimSpace(in.UserID)
	onboardingToken := strings.TrimSpace(in.OnboardingToken)
	if onboardingToken != "" {
		if len(onboardingToken) < 32 || len(onboardingToken) > 256 || strings.ContainsAny(onboardingToken, " \t\r\n") {
			return Case{}, ErrInvalidRequest
		}
		continuations, ok := s.store.(OnboardingContinuationStore)
		if !ok {
			return Case{}, ErrKYCUnavailable
		}
		tokenHash := sha256.Sum256([]byte(onboardingToken))
		resolvedUserID, err := continuations.ResolveOnboardingContinuation(ctx, hex.EncodeToString(tokenHash[:]))
		if err != nil {
			return Case{}, ErrInvalidRequest
		}
		in.UserID = resolvedUserID
	}
	in.LegalName = strings.TrimSpace(in.LegalName)
	in.DocumentType = strings.TrimSpace(in.DocumentType)
	in.IssuingCountry = strings.ToUpper(strings.TrimSpace(in.IssuingCountry))
	if in.UserID == "" || len(in.UserID) > 128 || in.LegalName == "" || len([]rune(in.LegalName)) < 2 || len([]rune(in.LegalName)) > 120 ||
		in.DocumentType != "national_id" && in.DocumentType != "passport" && in.DocumentType != "residence_permit" ||
		!countryCodePattern.MatchString(in.IssuingCountry) || in.ConsentVersion != ConsentVersionV1 {
		return Case{}, ErrInvalidRequest
	}
	if !in.Consented {
		return Case{}, ErrConsentRequired
	}
	for _, r := range in.LegalName {
		if unicode.IsControl(r) {
			return Case{}, ErrInvalidRequest
		}
	}
	dob, err := time.Parse("2006-01-02", in.DateOfBirth)
	if err != nil || dob.Before(time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)) || !dob.Before(now.Truncate(24*time.Hour)) {
		return Case{}, ErrInvalidRequest
	}
	if in.DocumentType != "national_id" && in.DocumentExpiryDate == nil {
		return Case{}, ErrInvalidRequest
	}
	if in.DocumentExpiryDate != nil {
		expiry := in.DocumentExpiryDate.UTC()
		if expiry.Before(now.Truncate(24 * time.Hour)) {
			return Case{}, ErrInvalidRequest
		}
		in.DocumentExpiryDate = &expiry
	}
	number, err := normalizeDocumentNumber(in.DocumentNumber)
	if err != nil {
		return Case{}, err
	}
	id, err := randomCaseID()
	if err != nil {
		return Case{}, err
	}
	profile := encryptedProfile{LegalName: in.LegalName, DateOfBirth: in.DateOfBirth}
	ciphertext, err := encryptProfile(s.encryptionSecret, id, in.UserID, profile)
	if err != nil {
		return Case{}, err
	}
	now = now.Truncate(time.Microsecond)
	c := Case{
		ID: id, UserID: in.UserID, DocumentType: in.DocumentType, IssuingCountry: in.IssuingCountry,
		DocumentExpiryDate: in.DocumentExpiryDate, DocumentLast4: number[len(number)-4:],
		DocumentFingerprint: fingerprintDocument(s.fingerprintSecret, in.IssuingCountry, in.DocumentType, number),
		ProfileCiphertext:   ciphertext, ProfileKeyVersion: 1, ConsentVersion: ConsentVersionV1,
		ConsentedAt: now, Status: StatusSubmitted, SubmittedAt: now, CreatedAt: now, UpdatedAt: now,
	}
	var stored Case
	if onboardingToken != "" {
		tokenHash := sha256.Sum256([]byte(onboardingToken))
		stored, err = s.store.(OnboardingContinuationStore).SubmitOnboardingCase(ctx, c, hex.EncodeToString(tokenHash[:]))
	} else {
		stored, err = s.store.SubmitCase(ctx, c)
	}
	if err != nil {
		return Case{}, err
	}
	return publicCase(stored), nil
}

func (s *Service) OwnCase(ctx context.Context, userID string) (Case, error) {
	if s == nil || s.store == nil || strings.TrimSpace(userID) == "" || userID != strings.TrimSpace(userID) {
		return Case{}, ErrInvalidRequest
	}
	c, err := s.store.OwnCase(ctx, userID)
	if err != nil {
		return Case{}, err
	}
	return publicCase(c), nil
}

func (s *Service) List(ctx context.Context, filter ListFilter) ([]Case, error) {
	if s == nil || s.store == nil || filter.Limit < 1 || filter.Limit > 100 || filter.Offset < 0 || filter.Offset > 10000 ||
		(filter.Status != "" && filter.Status != StatusSubmitted && filter.Status != StatusApprovedPendingChecker && filter.Status != StatusVerified && filter.Status != StatusRejected && filter.Status != StatusNeedsUpdate) {
		return nil, ErrInvalidRequest
	}
	items, err := s.store.ListCases(ctx, filter)
	if err != nil {
		return nil, err
	}
	out := make([]Case, 0, len(items))
	for _, item := range items {
		out = append(out, publicCase(item))
	}
	return out, nil
}

func (s *Service) AdminCase(ctx context.Context, id string) (Case, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) {
		return Case{}, ErrInvalidRequest
	}
	if len(s.encryptionSecret) < 32 {
		return Case{}, ErrKYCUnavailable
	}
	c, err := s.store.AdminCase(ctx, id)
	if err != nil {
		return Case{}, err
	}
	profile, err := decryptProfile(s.encryptionSecret, c.ID, c.UserID, c.ProfileKeyVersion, c.ProfileCiphertext)
	if err != nil {
		return Case{}, err
	}
	c.LegalName = profile.LegalName
	c.DateOfBirth = profile.DateOfBirth
	c.ProfileCiphertext = nil
	c.DocumentFingerprint = ""
	return c, nil
}

func (s *Service) Review(ctx context.Context, id, reviewerID string, in ReviewRequest) (Case, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) || strings.TrimSpace(reviewerID) == "" || reviewerID != strings.TrimSpace(reviewerID) {
		return Case{}, ErrInvalidRequest
	}
	in.Decision = strings.TrimSpace(in.Decision)
	in.ReasonCode = strings.TrimSpace(in.ReasonCode)
	in.RiskTier = strings.TrimSpace(in.RiskTier)
	in.EvidenceReference = strings.TrimSpace(in.EvidenceReference)
	in.EvidenceSHA256 = strings.ToLower(strings.TrimSpace(in.EvidenceSHA256))
	switch in.Decision {
	case "verify":
		if in.ReasonCode != "document_verified" || !validRiskTier(in.RiskTier) || !evidenceReferencePattern.MatchString(in.EvidenceReference) || !sha256Pattern.MatchString(in.EvidenceSHA256) {
			return Case{}, ErrInvalidRequest
		}
	case "reject", "needs_update":
		if !validReasonCode(in.ReasonCode) || in.ReasonCode == "document_verified" ||
			(in.RiskTier != "" && !validRiskTier(in.RiskTier)) ||
			(in.EvidenceReference != "" && !evidenceReferencePattern.MatchString(in.EvidenceReference)) ||
			(in.EvidenceSHA256 != "" && !sha256Pattern.MatchString(in.EvidenceSHA256)) {
			return Case{}, ErrInvalidRequest
		}
	default:
		return Case{}, ErrInvalidRequest
	}
	c, err := s.store.ReviewCase(ctx, id, reviewerID, in)
	if err != nil {
		return Case{}, err
	}
	return publicCase(c), nil
}

func (s *Service) Approve(ctx context.Context, id, checkerID string) (Case, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) || strings.TrimSpace(checkerID) == "" || checkerID != strings.TrimSpace(checkerID) {
		return Case{}, ErrInvalidRequest
	}
	if len(s.encryptionSecret) < 32 {
		return Case{}, ErrKYCUnavailable
	}
	current, err := s.store.AdminCase(ctx, id)
	if err != nil {
		return Case{}, err
	}
	if current.Status != StatusApprovedPendingChecker {
		return Case{}, ErrInvalidState
	}
	if current.ReviewedBy == checkerID {
		return Case{}, ErrSelfApproval
	}
	c, err := s.store.ApproveCase(ctx, id, checkerID)
	if err != nil {
		return Case{}, err
	}
	return publicCase(c), nil
}

func (s *Service) fingerprint(country, docType, number string) string {
	return fingerprintDocument(s.fingerprintSecret, country, docType, number)
}
func (s *Service) decryptProfile(id, userID string, ciphertext []byte, version int) (encryptedProfile, error) {
	return decryptProfile(s.encryptionSecret, id, userID, version, ciphertext)
}

func publicCase(c Case) Case {
	c.DocumentFingerprint = ""
	c.ProfileCiphertext = nil
	c.ProfileKeyVersion = 0
	c.ConsentVersion = ""
	c.ConsentedAt = time.Time{}
	c.EvidenceReference = ""
	c.EvidenceSHA256 = ""
	c.LegalName = ""
	c.DateOfBirth = ""
	return c
}

func validRiskTier(value string) bool { return value == "low" || value == "medium" || value == "high" }
func validReasonCode(value string) bool {
	switch value {
	case "document_verified", "document_mismatch", "document_expired", "evidence_unreadable", "duplicate_identity", "manual_review_required", "other":
		return true
	}
	return false
}

func randomCaseID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "kyc_" + hex.EncodeToString(raw[:]), nil
}

var _ = errors.Is
