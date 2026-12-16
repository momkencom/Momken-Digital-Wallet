package kyc

import (
	"context"
	"errors"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/evidence"
)

const (
	ConsentVersionV1             = "kyc-cdd-v1"
	StatusSubmitted              = "submitted"
	StatusApprovedPendingChecker = "approved_pending_checker"
	StatusVerified               = "verified"
	StatusRejected               = "rejected"
	StatusNeedsUpdate            = "needs_update"
)

var (
	ErrInvalidRequest    = errors.New("invalid KYC request")
	ErrConsentRequired   = errors.New("KYC consent is required")
	ErrKYCUnavailable    = errors.New("KYC submission is unavailable")
	ErrDuplicateDocument = errors.New("identity document is already associated with an active case")
	ErrActiveCaseExists  = errors.New("a KYC case is already pending for this user")
	ErrCaseNotFound      = errors.New("KYC case not found")
	ErrInvalidState      = errors.New("invalid KYC case state")
	ErrSelfApproval      = errors.New("KYC reviewer cannot approve their own decision")
	ErrEvidenceRequired  = errors.New("at least one available clean KYC evidence object is required")
)

type Case struct {
	ID                  string     `json:"id"`
	UserID              string     `json:"user_id"`
	DocumentType        string     `json:"document_type"`
	IssuingCountry      string     `json:"issuing_country"`
	DocumentExpiryDate  *time.Time `json:"document_expiry_date,omitempty"`
	DocumentLast4       string     `json:"document_last4"`
	DocumentFingerprint string     `json:"-"`
	ProfileCiphertext   []byte     `json:"-"`
	ProfileKeyVersion   int        `json:"-"`
	LegalName           string     `json:"legal_name,omitempty"`
	DateOfBirth         string     `json:"date_of_birth,omitempty"`
	ConsentVersion      string     `json:"-"`
	ConsentedAt         time.Time  `json:"-"`
	Status              string     `json:"status"`
	EvidenceReference   string     `json:"evidence_reference,omitempty"`
	EvidenceSHA256      string     `json:"evidence_sha256,omitempty"`
	EvidenceUploadToken string     `json:"evidence_upload_token,omitempty"`
	ReasonCode          string     `json:"reason_code,omitempty"`
	RiskTier            string     `json:"risk_tier,omitempty"`
	ReviewedBy          string     `json:"reviewed_by,omitempty"`
	ReviewedAt          *time.Time `json:"reviewed_at,omitempty"`
	ApprovedBy          string     `json:"approved_by,omitempty"`
	ApprovedAt          *time.Time `json:"approved_at,omitempty"`
	SubmittedAt         time.Time  `json:"submitted_at"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type SubmitRequest struct {
	UserID             string
	OnboardingToken    string
	LegalName          string
	DateOfBirth        string
	DocumentType       string
	IssuingCountry     string
	DocumentNumber     string
	DocumentExpiryDate *time.Time
	ConsentVersion     string
	Consented          bool
}

type ReviewRequest struct {
	Decision   string `json:"decision"`
	ReasonCode string `json:"reason_code"`
	RiskTier   string `json:"risk_tier,omitempty"`
}

type ListFilter struct { Status string; Limit int; Offset int }

type OnboardingContinuationStore interface {
	ResolveOnboardingContinuation(context.Context, string) (string, error)
	SubmitOnboardingCase(context.Context, Case, string) (Case, error)
}

type OnboardingEvidenceGrantStore interface {
	SubmitOnboardingCaseWithEvidenceGrant(context.Context, Case, string, evidence.UploadGrant) (Case, error)
}

type Store interface {
	SubmitCase(context.Context, Case) (Case, error)
	OwnCase(context.Context, string) (Case, error)
	ListCases(context.Context, ListFilter) ([]Case, error)
	AdminCase(context.Context, string) (Case, error)
	ReviewCase(context.Context, string, string, ReviewRequest) (Case, error)
	ApproveCase(context.Context, string, string) (Case, error)
}

type encryptedProfile struct {
	LegalName string `json:"legal_name"`
	DateOfBirth string `json:"date_of_birth"`
}
