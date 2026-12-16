package recipients

import (
	"errors"
	"strings"
	"unicode"
)

var (
	ErrInvalidIdentifier = errors.New("invalid recipient identifier")
	ErrRecipientNotFound = errors.New("eligible recipient not found")
	ErrLookupRateLimited = errors.New("recipient lookup rate limited")
)

type Details struct {
	DisplayName   string
	AccountNumber string
	Currency      string
}

const (
	IdentifierMobile  = "mobile"
	IdentifierAccount = "account_number"
	IdentifierAlias   = "alias"
	IdentifierWallet  = "wallet_id"
)

type Identifier struct {
	Type  string
	Value string
}

// NormalizeIdentifier accepts Yemen mobile numbers, Momken account numbers,
// and explicit wallet IDs. Mobile values are normalized to +9677XXXXXXXX.
func NormalizeIdentifier(input string) (Identifier, error) {
	value := strings.TrimSpace(input)
	if strings.HasPrefix(value, "wlt_") {
		if len(value) < 20 || len(value) > 64 {
			return Identifier{}, ErrInvalidIdentifier
		}
		for _, r := range value[4:] {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
				return Identifier{}, ErrInvalidIdentifier
			}
		}
		return Identifier{Type: IdentifierWallet, Value: value}, nil
	}

	var digits strings.Builder
	plus := false
	for i, r := range value {
		switch {
		case r == '+' && i == 0:
			plus = true
		case unicode.IsSpace(r) || r == '-' || r == '(' || r == ')' || r == '.':
			continue
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case r >= '\u0660' && r <= '\u0669':
			digits.WriteRune('0' + (r - '\u0660'))
		case r >= '\u06f0' && r <= '\u06f9':
			digits.WriteRune('0' + (r - '\u06f0'))
		default:
			return Identifier{}, ErrInvalidIdentifier
		}
	}
	n := digits.String()
	if len(n) == 9 && n[0] == '7' && !plus {
		return Identifier{Type: IdentifierMobile, Value: "+967" + n}, nil
	}
	if len(n) == 10 && !plus {
		return Identifier{Type: IdentifierAlias, Value: n}, nil
	}
	if strings.HasPrefix(n, "00967") && len(n) == 14 {
		n = n[2:]
	} else if strings.HasPrefix(n, "967") && len(n) == 12 {
		// Already has Yemen's country code.
	} else if plus && strings.HasPrefix(n, "967") && len(n) == 12 {
		// Explicit E.164 input.
	} else if len(n) >= 10 && len(n) <= 18 && !plus {
		return Identifier{Type: IdentifierAccount, Value: n}, nil
	} else {
		return Identifier{}, ErrInvalidIdentifier
	}
	if len(n) != 12 || !strings.HasPrefix(n, "9677") {
		return Identifier{}, ErrInvalidIdentifier
	}
	return Identifier{Type: IdentifierMobile, Value: "+" + n}, nil
}

// NormalizeYemenLoginPhone accepts only the nine ASCII local digits used by
// the passwordless login contract and returns their canonical E.164 value.
func NormalizeYemenLoginPhone(local string) (string, error) {
	if len(local) != 9 || local[0] != '7' {
		return "", ErrInvalidIdentifier
	}
	for i := 0; i < len(local); i++ {
		if local[i] < '0' || local[i] > '9' {
			return "", ErrInvalidIdentifier
		}
	}
	return "+967" + local, nil
}
