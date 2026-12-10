package reconciliation

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ErrDeliveryPermanent = errors.New("permanent notification delivery failure")

type WhatsAppNotificationSender struct {
	endpoint string
	key      string
	client   *http.Client
}

func NewWhatsAppNotificationSender(baseURL, key string, client *http.Client) (*WhatsAppNotificationSender, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.TrimSpace(key) == "" {
		return nil, errors.New("invalid Momken WhatsApp configuration")
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/messages"
	return &WhatsAppNotificationSender{endpoint: u.String(), key: strings.TrimSpace(key), client: client}, nil
}
func (s *WhatsAppNotificationSender) Send(ctx context.Context, j DeliveryJob) (string, error) {
	if s == nil || s.client == nil || j.Channel != ChannelWhatsApp || ValidateNotificationRecipient(string(ChannelWhatsApp), j.Address) != nil {
		return "", ErrDeliveryPermanent
	}
	msg := fmt.Sprintf("تنبيه تسوية محفظة ممكن\nالمرجع: %s\nالاختلاف: %s\nالخطورة: %s\nالعملة: %s", j.Reference, j.Finding, j.Severity, j.Currency)
	body, _ := json.Marshal(map[string]string{"to": j.Address, "message": msg, "channel": "reconciliation_alert"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return "", ErrDeliveryPermanent
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", j.ID)
	client := *s.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: WhatsApp outcome unknown", ErrDeliveryTemporary)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return "", ErrDeliveryTemporary
	}
	if resp.StatusCode != http.StatusAccepted {
		return "", ErrDeliveryPermanent
	}
	var result struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result) != nil || result.Status != "accepted" || strings.TrimSpace(result.ID) == "" {
		return "", ErrDeliveryTemporary
	}
	return result.ID, nil
}

type SMTPConfig struct {
	Host      string
	Port      int
	Username  string
	Password  string
	From      string
	TLSConfig *tls.Config
}
type SMTPNotificationSender struct {
	config SMTPConfig
	dialer *net.Dialer
}

func NewSMTPNotificationSender(c SMTPConfig) (*SMTPNotificationSender, error) {
	if c.Host == "" || c.Port < 1 || c.Port > 65535 || c.From == "" || c.Username == "" || c.Password == "" {
		return nil, errors.New("incomplete SMTP configuration")
	}
	if _, err := mail.ParseAddress(c.From); err != nil {
		return nil, errors.New("invalid SMTP sender address")
	}
	if c.TLSConfig == nil {
		c.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: c.Host}
	}
	return &SMTPNotificationSender{config: c, dialer: &net.Dialer{Timeout: 10 * time.Second}}, nil
}
func (s *SMTPNotificationSender) Send(ctx context.Context, j DeliveryJob) (string, error) {
	if s == nil || j.Channel != ChannelEmail {
		return "", ErrDeliveryPermanent
	}
	to, err := mail.ParseAddress(j.Address)
	if err != nil || to.Address != j.Address {
		return "", ErrDeliveryPermanent
	}
	from, _ := mail.ParseAddress(s.config.From)
	conn, err := s.dialer.DialContext(ctx, "tcp", net.JoinHostPort(s.config.Host, strconv.Itoa(s.config.Port)))
	if err != nil {
		return "", fmt.Errorf("%w: SMTP connection failed", ErrDeliveryTemporary)
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	}
	c, err := smtp.NewClient(conn, s.config.Host)
	if err != nil {
		return "", fmt.Errorf("%w: SMTP greeting failed", ErrDeliveryTemporary)
	}
	defer c.Close()
	if err = c.StartTLS(s.config.TLSConfig); err != nil {
		return "", fmt.Errorf("%w: SMTP TLS required", ErrDeliveryPermanent)
	}
	auth := smtp.PlainAuth("", s.config.Username, s.config.Password, s.config.Host)
	if err = c.Auth(auth); err != nil {
		return "", ErrDeliveryPermanent
	}
	if err = c.Mail(from.Address); err != nil {
		return "", classifySMTPError(err)
	}
	if err = c.Rcpt(to.Address); err != nil {
		return "", classifySMTPError(err)
	}
	w, err := c.Data()
	if err != nil {
		return "", classifySMTPError(err)
	}
	subject := "Momken wallet reconciliation alert"
	body := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: <%s@momken.local>\r\nX-Idempotency-Key: %s\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\nReconciliation alert\nReference: %s\nFinding: %s\nSeverity: %s\nCurrency: %s\n", from.Address, to.Address, subject, j.ID, j.ID, j.Reference, j.Finding, j.Severity, j.Currency)
	if _, err = io.WriteString(w, body); err != nil {
		_ = w.Close()
		return "", fmt.Errorf("%w: SMTP data failed", ErrDeliveryTemporary)
	}
	if err = w.Close(); err != nil {
		return "", classifySMTPError(err)
	}
	if err = c.Quit(); err != nil {
		return "", classifySMTPError(err)
	}
	return "smtp-" + j.ID, nil
}
func classifySMTPError(err error) error {
	var e *textproto.Error
	if errors.As(err, &e) && e.Code >= 500 && e.Code < 600 {
		return fmt.Errorf("%w: SMTP rejected request", ErrDeliveryPermanent)
	}
	return fmt.Errorf("%w: SMTP operation failed", ErrDeliveryTemporary)
}

type webhookResolver func(context.Context, string) ([]net.IP, error)
type WebhookNotificationSender struct {
	secret   []byte
	client   *http.Client
	resolver webhookResolver
}

func NewWebhookNotificationSender(secret string, client *http.Client) (*WebhookNotificationSender, error) {
	if len(secret) < 32 {
		return nil, errors.New("webhook signing secret must contain at least 32 characters")
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &WebhookNotificationSender{secret: []byte(secret), client: client, resolver: defaultWebhookResolver}, nil
}
func defaultWebhookResolver(ctx context.Context, host string) ([]net.IP, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		ips = append(ips, a.IP)
	}
	return ips, nil
}
func publicIP(ip net.IP) bool {
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	// Exclude special-purpose, documentation, benchmarking, shared and translation ranges.
	blocked := []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"64:ff9b::/96", "100::/64", "2001::/23", "2001:db8::/32",
	}
	for _, cidr := range blocked {
		_, network, _ := net.ParseCIDR(cidr)
		if network.Contains(ip) {
			return false
		}
	}
	return true
}
func (s *WebhookNotificationSender) Send(ctx context.Context, j DeliveryJob) (string, error) {
	if s == nil || j.Channel != ChannelWebhook {
		return "", ErrDeliveryPermanent
	}
	if err := ValidateNotificationRecipient(string(ChannelWebhook), j.Address); err != nil {
		return "", ErrDeliveryPermanent
	}
	u, _ := url.Parse(j.Address)
	ips, err := s.resolver(ctx, u.Hostname())
	if err != nil || len(ips) == 0 {
		return "", ErrDeliveryPermanent
	}
	for _, ip := range ips {
		if !publicIP(ip) {
			return "", ErrDeliveryPermanent
		}
	}
	payload := map[string]any{"event": "reconciliation.alert", "delivery_id": j.ID, "alert_id": j.AlertID, "reference": j.Reference, "finding": j.Finding, "severity": j.Severity, "currency": j.Currency, "application_status": j.ApplicationStatus}
	body, _ := json.Marshal(payload)
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.Address, bytes.NewReader(body))
	if err != nil {
		return "", ErrDeliveryPermanent
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Momken-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("Idempotency-Key", j.ID)
	client := *s.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if client.Transport == nil {
		dialer := &net.Dialer{Timeout: 5 * time.Second}
		client.Transport = &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, e := net.SplitHostPort(address)
			if e != nil {
				return nil, e
			}
			resolved, e := s.resolver(ctx, host)
			if e != nil {
				return nil, e
			}
			for _, ip := range resolved {
				if !publicIP(ip) {
					return nil, ErrDeliveryPermanent
				}
			}
			var last error
			for _, ip := range resolved {
				conn, e := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if e == nil {
					return conn, nil
				}
				last = e
			}
			return nil, last
		}}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: webhook outcome unknown", ErrDeliveryTemporary)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return "", ErrDeliveryTemporary
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", ErrDeliveryPermanent
	}
	return "webhook-" + j.ID, nil
}

type CompositeNotificationSender struct {
	WhatsApp NotificationSender
	Email    NotificationSender
	Webhook  NotificationSender
}

func (s CompositeNotificationSender) Send(ctx context.Context, j DeliveryJob) (string, error) {
	var sender NotificationSender
	switch j.Channel {
	case ChannelWhatsApp:
		sender = s.WhatsApp
	case ChannelEmail:
		sender = s.Email
	case ChannelWebhook:
		sender = s.Webhook
	default:
		return "", ErrDeliveryPermanent
	}
	if sender == nil {
		return "", ErrDeliveryPermanent
	}
	return sender.Send(ctx, j)
}
