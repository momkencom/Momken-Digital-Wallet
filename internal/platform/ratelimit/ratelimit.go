package ratelimit

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
	"github.com/redis/go-redis/v9"
)

type Counter interface {
	Increment(context.Context, string, time.Duration) (int64, error)
}

type Rule struct {
	Name     string
	Method   string
	Path     string
	Limit    int64
	Window   time.Duration
	Identity string
}

type Middleware struct {
	counter        Counter
	rules          []Rule
	identitySecret []byte
}

func New(counter Counter, rules []Rule) *Middleware {
	return NewWithIdentitySecret(counter, rules, nil)
}

func NewWithIdentitySecret(counter Counter, rules []Rule, identitySecret []byte) *Middleware {
	valid := make([]Rule, 0, len(rules))
	for _, rule := range rules {
		if strings.TrimSpace(rule.Name) == "" || rule.Method == "" || rule.Path == "" || rule.Limit < 1 || rule.Window <= 0 {
			continue
		}
		valid = append(valid, rule)
	}
	return &Middleware{counter: counter, rules: valid, identitySecret: append([]byte(nil), identitySecret...)}
}

func DefaultRules() []Rule {
	return []Rule{
		{Name: "auth-login", Method: http.MethodPost, Path: "/v1/auth/login", Limit: 10, Window: time.Minute},
		{Name: "auth-login-account", Method: http.MethodPost, Path: "/v1/auth/login", Limit: 5, Window: 15 * time.Minute, Identity: "login"},
		{Name: "auth-register", Method: http.MethodPost, Path: "/v1/auth/register", Limit: 5, Window: time.Hour},
		{Name: "auth-refresh", Method: http.MethodPost, Path: "/v1/auth/refresh", Limit: 30, Window: time.Minute},
		{Name: "auth-password-change", Method: http.MethodPost, Path: "/v1/auth/change-password", Limit: 5, Window: time.Hour},
		{Name: "auth-password-recovery-request", Method: http.MethodPost, Path: "/v1/auth/password/recovery/request", Limit: 5, Window: time.Hour},
		{Name: "auth-password-recovery-complete", Method: http.MethodPost, Path: "/v1/auth/password/recovery/complete", Limit: 10, Window: 15 * time.Minute},
		{Name: "customer-alternate-number", Method: http.MethodPost, Path: "/v1/auth/me/alternate-number", Limit: 5, Window: time.Hour},
		{Name: "phone-otp-request", Method: http.MethodPost, Path: "/v1/auth/phone/otp", Limit: 3, Window: time.Minute},
		{Name: "phone-otp-verify", Method: http.MethodPost, Path: "/v1/auth/phone/verify", Limit: 10, Window: 5 * time.Minute},
		{Name: "phone-login-otp-request", Method: http.MethodPost, Path: "/v1/auth/phone/login/otp", Limit: 3, Window: time.Minute},
		{Name: "phone-login-otp-verify", Method: http.MethodPost, Path: "/v1/auth/phone/login/verify", Limit: 10, Window: 5 * time.Minute},
		{Name: "phone-preauth-otp-request", Method: http.MethodPost, Path: "/v1/auth/phone/preauth/otp", Limit: 3, Window: time.Minute},
		{Name: "phone-preauth-otp-verify", Method: http.MethodPost, Path: "/v1/auth/phone/preauth/verify", Limit: 10, Window: 5 * time.Minute},
		{Name: "recipient-lookup", Method: http.MethodPost, Path: "/v1/recipients/lookup", Limit: 30, Window: time.Minute},
		{Name: "transfer-create", Method: http.MethodPost, Path: "/v1/transfers", Limit: 10, Window: time.Minute},
		{Name: "wallet-provision", Method: http.MethodPost, Path: "/v1/wallets/provision", Limit: 3, Window: time.Hour},
	}
}

func (m *Middleware) Wrap(next http.Handler) http.Handler {
	if m == nil || m.counter == nil || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loginIdentity := ""
		if r.Method == http.MethodPost && r.URL.Path == "/v1/auth/login" {
			loginIdentity = loginAccountIdentifier(r)
		}
		for _, rule := range m.rules {
			if r.Method != rule.Method || r.URL.Path != rule.Path {
				continue
			}
			keyPart := hashIP(clientIP(r))
			if rule.Identity != "" {
				if rule.Identity != "login" || loginIdentity == "" {
					continue
				}
				keyPart = m.hashIdentity(loginIdentity)
				if keyPart == "" {
					continue
				}
			}
			key := "momken:api:rate-limit:" + rule.Name + ":" + keyPart
			count, err := m.counter.Increment(r.Context(), key, rule.Window)
			if err != nil {
				writeRateLimitError(w, http.StatusServiceUnavailable, "request protection temporarily unavailable")
				return
			}
			if count > rule.Limit {
				seconds := int64(math.Ceil(rule.Window.Seconds()))
				w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
				writeRateLimitError(w, http.StatusTooManyRequests, "rate limit exceeded")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.Trim(strings.TrimSpace(r.RemoteAddr), "[]")
	}
	remoteIP := net.ParseIP(host)
	if remoteIP == nil {
		return "unknown"
	}
	if remoteIP.IsLoopback() {
		if forwarded := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); forwarded != nil {
			return forwarded.String()
		}
	}
	return remoteIP.String()
}

func hashIP(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (m *Middleware) hashIdentity(value string) string {
	if len(m.identitySecret) < 32 {
		return ""
	}
	mac := hmac.New(sha256.New, m.identitySecret)
	_, _ = mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func loginAccountIdentifier(r *http.Request) string {
	if r.Body == nil {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, (16<<10)+1))
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil || len(body) > 16<<10 {
		return ""
	}
	var credentials struct {
		Email string `json:"email"`
		Phone string `json:"phone"`
	}
	if json.Unmarshal(body, &credentials) != nil {
		return ""
	}
	if credentials.Phone != "" {
		identifier, err := recipients.NormalizeIdentifier(credentials.Phone)
		if err != nil || identifier.Type != recipients.IdentifierMobile {
			return ""
		}
		return "phone:" + identifier.Value
	}
	email := strings.ToLower(strings.TrimSpace(credentials.Email))
	if email == "" || len(email) > 254 {
		return ""
	}
	return "email:" + email
}

func writeRateLimitError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

type RedisCounter struct {
	client redis.UniversalClient
}

func NewRedisCounter(client redis.UniversalClient) *RedisCounter {
	return &RedisCounter{client: client}
}

var incrementScript = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return count
`)

func (c *RedisCounter) Increment(ctx context.Context, key string, window time.Duration) (int64, error) {
	if c == nil || c.client == nil || window <= 0 {
		return 0, redis.ErrClosed
	}
	return incrementScript.Run(ctx, c.client, []string{key}, window.Milliseconds()).Int64()
}
