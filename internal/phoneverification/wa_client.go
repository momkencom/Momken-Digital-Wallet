package phoneverification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var ErrProviderConfig = errors.New("WhatsApp provider configuration error")

type ProviderHTTPError struct {
	StatusCode int
	Code       string
}

func (e *ProviderHTTPError) Error() string {
	if e == nil {
		return "WhatsApp provider HTTP error"
	}
	if e.Code != "" {
		return fmt.Sprintf("WhatsApp provider rejected request: HTTP %d (%s)", e.StatusCode, e.Code)
	}
	return fmt.Sprintf("WhatsApp provider rejected request: HTTP %d", e.StatusCode)
}

func providerHTTPError(resp *http.Response) *ProviderHTTPError {
	result := &ProviderHTTPError{StatusCode: resp.StatusCode}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	var payload struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &payload) == nil {
		code := payload.Code
		if code == "" {
			code = payload.Error
		}
		if len(code) <= 64 && code != "" {
			valid := true
			for _, r := range code {
				if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '_' && r != '-' && r != '.' {
					valid = false
					break
				}
			}
			if valid {
				result.Code = code
			}
		}
	}
	return result
}

type WAClient struct {
	baseURL    *url.URL
	apiKey     string
	httpClient *http.Client
}
type sendRequest struct {
	To      string `json:"to"`
	Message string `json:"message"`
	Channel string `json:"channel"`
}
type sendResponse struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func NewWAClient(baseURL, apiKey string) (*WAClient, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || strings.TrimSpace(apiKey) == "" {
		return nil, ErrProviderConfig
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	return &WAClient{baseURL: parsed, apiKey: strings.TrimSpace(apiKey), httpClient: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *WAClient) SendOTP(ctx context.Context, to, code string) (string, error) {
	if c == nil || c.baseURL == nil || c.apiKey == "" || len(code) != 6 || len(to) < 8 || len(to) > 15 || to[0] < '1' || to[0] > '9' {
		return "", ErrProviderConfig
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return "", ErrProviderConfig
		}
	}
	for _, r := range to {
		if r < '0' || r > '9' {
			return "", ErrProviderConfig
		}
	}
	endpoint := *c.baseURL
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/v1/messages"
	message := fmt.Sprintf("رمز التحقق لمحفظة ممكن: %s\nصالح لمدة 5 دقائق. لا تشارك هذا الرمز مع أي شخص.", code)
	body, err := json.Marshal(sendRequest{To: to, Message: message, Channel: "device_pairing"})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", ErrProviderOutcomeUnknown
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return "", fmt.Errorf("%w: %w", ErrProviderUnavailable, providerHTTPError(resp))
	}
	if resp.StatusCode >= 500 {
		return "", fmt.Errorf("%w: %w", ErrProviderOutcomeUnknown, providerHTTPError(resp))
	}
	if resp.StatusCode != http.StatusAccepted {
		return "", fmt.Errorf("%w: %w", ErrProviderConfig, providerHTTPError(resp))
	}
	var result sendResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result); err != nil {
		return "", ErrProviderOutcomeUnknown
	}
	if result.Status != "accepted" || strings.TrimSpace(result.ID) == "" {
		return "", ErrProviderOutcomeUnknown
	}
	return result.ID, nil
}

// SendSecurityAlert sends a non-OTP account security notification.
func (c *WAClient) SendSecurityAlert(ctx context.Context, to, message, idempotencyKey string) (string, error) {
	if c == nil || c.baseURL == nil || c.apiKey == "" || len(to) < 8 || len(to) > 15 || strings.TrimSpace(message) == "" || len(message) > 2000 || strings.TrimSpace(idempotencyKey) == "" {
		return "", ErrProviderConfig
	}
	for _, r := range to {
		if r < '0' || r > '9' {
			return "", ErrProviderConfig
		}
	}
	endpoint := *c.baseURL
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/v1/messages"
	body, err := json.Marshal(sendRequest{To: to, Message: message, Channel: "security_alert"})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idempotencyKey)
	client := *c.httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return "", ErrProviderOutcomeUnknown
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode >= 500 {
		return "", ErrProviderUnavailable
	}
	if resp.StatusCode != http.StatusAccepted {
		return "", ErrProviderConfig
	}
	var result sendResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result); err != nil || result.Status != "accepted" || strings.TrimSpace(result.ID) == "" {
		return "", ErrProviderOutcomeUnknown
	}
	return result.ID, nil
}
