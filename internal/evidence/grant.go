package evidence

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

var ErrInvalidUploadGrant = errors.New("invalid KYC evidence upload grant")

const (
	DefaultGrantMaxUploads = 4
	DefaultGrantTTL        = 30 * time.Minute
	MaxGrantTTL            = 2 * time.Hour
)

// UploadGrant is the one-time issuance result. Persist TokenHash only; Token
// must be returned to the applicant once and must never be logged.
type UploadGrant struct {
	ID         string
	CaseID     string
	UserID     string
	Token      string
	TokenHash  string
	MaxUploads int16
	ExpiresAt  time.Time
}

// NewUploadGrant creates an upload-only opaque bearer credential. It does not
// create a wallet session and carries no general API permissions.
func NewUploadGrant(caseID, userID string, now time.Time, ttl time.Duration, maxUploads int16) (UploadGrant, error) {
	caseID = strings.TrimSpace(caseID)
	userID = strings.TrimSpace(userID)
	if caseID == "" || userID == "" || len(caseID) > 128 || len(userID) > 128 ||
		ttl <= 0 || ttl > MaxGrantTTL || maxUploads < 1 || maxUploads > DefaultGrantMaxUploads {
		return UploadGrant{}, ErrInvalidUploadGrant
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return UploadGrant{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(token))
	var idRaw [16]byte
	if _, err := rand.Read(idRaw[:]); err != nil {
		return UploadGrant{}, err
	}
	return UploadGrant{
		ID: "kyc-upload-grant-" + hex.EncodeToString(idRaw[:]),
		CaseID: caseID, UserID: userID, Token: token,
		TokenHash: hex.EncodeToString(sum[:]), MaxUploads: maxUploads,
		ExpiresAt: now.UTC().Add(ttl),
	}, nil
}

// HashUploadGrantToken returns the database lookup digest for a presented
// token. It deliberately rejects malformed or low-entropy-looking values.
func HashUploadGrantToken(token string) (string, error) {
	if len(token) != 43 || strings.ContainsAny(token, " \t\r\n") {
		return "", ErrInvalidUploadGrant
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return "", ErrInvalidUploadGrant
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:]), nil
}
