package events

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Execer is deliberately transaction-scoped. Callers must pass the same
// pgx.Tx that persists the aggregate; this package never opens a transaction.
type Execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

type Event struct {
	EventID         string          `json:"event_id"`
	EventType       string          `json:"event_type"`
	SchemaVersion   int             `json:"schema_version"`
	OccurredAt      time.Time       `json:"occurred_at"`
	Producer        string          `json:"producer"`
	AggregateType   string          `json:"aggregate_type"`
	AggregateID     string          `json:"aggregate_id"`
	AggregateVersion int64          `json:"aggregate_version"`
	CorrelationID   string          `json:"correlation_id"`
	CausationID     string          `json:"causation_id,omitempty"`
	Payload         json.RawMessage `json:"payload"`
	Metadata        json.RawMessage `json:"metadata,omitempty"`
}

func NewID() (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate event id: %w", err)
	}
	return "evt_" + base64.RawURLEncoding.EncodeToString(raw), nil
}

func (e Event) Validate() error {
	required := map[string]string{
		"event_id": e.EventID, "event_type": e.EventType, "producer": e.Producer,
		"aggregate_type": e.AggregateType, "aggregate_id": e.AggregateID,
		"correlation_id": e.CorrelationID,
	}
	for field, value := range required {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s is required", field)
		}
	}
	if e.SchemaVersion < 1 {
		return errors.New("schema_version must be positive")
	}
	if e.OccurredAt.IsZero() {
		return errors.New("occurred_at is required")
	}
	if e.AggregateVersion < 1 {
		return errors.New("aggregate_version must be positive")
	}
	if !isJSONObject(e.Payload) {
		return errors.New("payload must be a valid JSON object")
	}
	if len(e.Metadata) > 0 && !isJSONObject(e.Metadata) {
		return errors.New("metadata must be a valid JSON object")
	}
	return nil
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return len(trimmed) > 1 && trimmed[0] == '{' && json.Valid(raw)
}

// Append inserts an immutable event using the caller's existing transaction.
// A successful return does not mean the event is committed until that
// transaction commits.
func Append(ctx context.Context, tx Execer, event Event) error {
	if tx == nil {
		return errors.New("event outbox transaction is required")
	}
	if err := event.Validate(); err != nil {
		return err
	}
	metadata := event.Metadata
	if len(metadata) == 0 {
		metadata = json.RawMessage(`{}`)
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO wallet_event_outbox (
			event_id,event_type,schema_version,occurred_at,producer,
			aggregate_type,aggregate_id,aggregate_version,correlation_id,
			causation_id,payload,metadata
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),$11::jsonb,$12::jsonb)
	`, event.EventID, event.EventType, event.SchemaVersion, event.OccurredAt.UTC(),
		event.Producer, event.AggregateType, event.AggregateID, event.AggregateVersion,
		event.CorrelationID, event.CausationID, string(event.Payload), string(metadata))
	if err != nil {
		return fmt.Errorf("append event %s: %w", event.EventID, err)
	}
	return nil
}
