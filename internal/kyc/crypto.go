package kyc

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

func encryptProfile(secret, caseID, userID string, profile encryptedProfile) ([]byte, error) {
	if len(secret) < 32 || caseID == "" || userID == "" {
		return nil, ErrKYCUnavailable
	}
	plain, err := json.Marshal(profile)
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	aad := []byte(caseID + "\x00" + userID)
	sealed := gcm.Seal(nil, nonce, plain, aad)
	return append(nonce, sealed...), nil
}

func decryptProfile(secret, caseID, userID string, version int, ciphertext []byte) (encryptedProfile, error) {
	var profile encryptedProfile
	if len(secret) < 32 || caseID == "" || userID == "" || version != 1 {
		return profile, ErrKYCUnavailable
	}
	key := sha256.Sum256([]byte(secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return profile, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return profile, err
	}
	if len(ciphertext) < gcm.NonceSize()+gcm.Overhead() {
		return profile, errors.New("invalid encrypted KYC profile")
	}
	nonce, sealed := ciphertext[:gcm.NonceSize()], ciphertext[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, sealed, []byte(caseID+"\x00"+userID))
	if err != nil {
		return profile, errors.New("KYC profile authentication failed")
	}
	if err := json.Unmarshal(plain, &profile); err != nil {
		return profile, err
	}
	return profile, nil
}

func fingerprintDocument(secret, country, documentType, normalizedNumber string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(country + "\x00" + documentType + "\x00" + normalizedNumber))
	return hex.EncodeToString(mac.Sum(nil))
}

func normalizeDocumentNumber(value string) (string, error) {
	value = strings.ToUpper(strings.TrimSpace(value))
	var normalized strings.Builder
	for _, r := range value {
		switch r {
		case ' ', '-', '/', '.':
			continue
		}
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			normalized.WriteRune(r)
			continue
		}
		return "", ErrInvalidRequest
	}
	if normalized.Len() < 4 || normalized.Len() > 64 {
		return "", ErrInvalidRequest
	}
	return normalized.String(), nil
}
