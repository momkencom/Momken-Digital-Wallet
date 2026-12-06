package reconciliation

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"strings"
	"time"
)

type DeliveryChannel string

const (
	ChannelWhatsApp DeliveryChannel = "whatsapp"
	ChannelEmail    DeliveryChannel = "email"
	ChannelWebhook  DeliveryChannel = "webhook"
)

type NotificationRecipient struct {
	ID              string          `json:"id"`
	Channel         DeliveryChannel `json:"channel"`
	Address         string          `json:"address"`
	MinimumSeverity AlertSeverity   `json:"minimum_severity"`
	Enabled         bool            `json:"enabled"`
	CreatedAt       time.Time       `json:"created_at"`
}
type NotificationDelivery struct {
	ID            string          `json:"id"`
	AlertID       string          `json:"alert_id"`
	RecipientID   string          `json:"recipient_id"`
	Channel       DeliveryChannel `json:"channel"`
	Status        string          `json:"status"`
	Attempts      int             `json:"attempts"`
	NextAttemptAt *time.Time      `json:"next_attempt_at,omitempty"`
	LastError     string          `json:"last_error,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
}

func NotificationID(alertID, recipientID string, channel DeliveryChannel) string {
	sum := md5.Sum([]byte(alertID + ":" + recipientID + ":" + string(channel)))
	return hex.EncodeToString(sum[:])
}
func DeliveryRetryAt(now time.Time, attempt int) time.Time {
	if attempt < 1 {
		attempt = 1
	}
	minutes := 1 << min(attempt-1, 5)
	if minutes > 30 {
		minutes = 30
	}
	return now.UTC().Add(time.Duration(minutes) * time.Minute)
}
func ValidateNotificationRecipient(channel, value string) error {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 2048 {
		return errors.New("invalid recipient address")
	}
	switch DeliveryChannel(channel) {
	case ChannelWhatsApp:
		if len(value) < 8 || len(value) > 15 || value[0] < '1' || value[0] > '9' {
			return errors.New("WhatsApp recipient must be an international digits-only number")
		}
		for _, r := range value {
			if r < '0' || r > '9' {
				return errors.New("WhatsApp recipient must contain digits only")
			}
		}
	case ChannelEmail:
		if len(value) > 254 {
			return errors.New("email address too long")
		}
		a, err := mail.ParseAddress(value)
		if err != nil || a.Address != value || !strings.Contains(a.Address, "@") {
			return errors.New("invalid email address")
		}
	case ChannelWebhook:
		u, err := url.ParseRequestURI(value)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
			return errors.New("webhook must be an HTTPS URL without credentials, query, or fragment")
		}
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
			return errors.New("webhook host is not permitted")
		}
		if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast()) {
			return errors.New("webhook host is not publicly routable")
		}
	default:
		return fmt.Errorf("unsupported notification channel")
	}
	return nil
}
func severityMeetsMinimum(actual, minimum AlertSeverity) bool {
	rank := map[AlertSeverity]int{AlertCritical: 3, AlertHigh: 2, AlertMedium: 1}
	return rank[actual] > 0 && rank[minimum] > 0 && rank[actual] >= rank[minimum]
}

type NotificationAttempt struct {
	ID                int64     `json:"id"`
	DeliveryID        string    `json:"delivery_id"`
	AttemptNumber     int       `json:"attempt_number"`
	Outcome           string    `json:"outcome"`
	ProviderMessageID string    `json:"provider_message_id,omitempty"`
	ErrorCode         string    `json:"error_code,omitempty"`
	OccurredAt        time.Time `json:"occurred_at"`
}
type NotificationDeliveryStats struct {
	Pending    int64 `json:"pending"`
	Processing int64 `json:"processing"`
	Sent       int64 `json:"sent"`
	Failed     int64 `json:"failed"`
	DeadLetter int64 `json:"dead_letter"`
	Total      int64 `json:"total"`
}
