package events

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func validEvent() Event {
	return Event{
		EventID: "evt_test_1", EventType: "merchant.paylink.created", SchemaVersion: 1,
		OccurredAt: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		Producer: "merchant", AggregateType: "paylink", AggregateID: "pl_test",
		AggregateVersion: 1, CorrelationID: "req_test",
		Payload: json.RawMessage(`{"paylink_id":"pl_test","status":"unpaid"}`),
	}
}

func TestValidateAcceptsCompleteEvent(t *testing.T) {
	if err := validEvent().Validate(); err != nil {
		t.Fatalf("valid event rejected: %v", err)
	}
}

func TestValidateRejectsMissingRequiredFields(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Event)
	}{
		{"event id", func(e *Event) { e.EventID = "" }},
		{"event type", func(e *Event) { e.EventType = "" }},
		{"schema version", func(e *Event) { e.SchemaVersion = 0 }},
		{"occurred at", func(e *Event) { e.OccurredAt = time.Time{} }},
		{"producer", func(e *Event) { e.Producer = "" }},
		{"aggregate type", func(e *Event) { e.AggregateType = "" }},
		{"aggregate id", func(e *Event) { e.AggregateID = "" }},
		{"aggregate version", func(e *Event) { e.AggregateVersion = 0 }},
		{"correlation id", func(e *Event) { e.CorrelationID = "" }},
		{"payload", func(e *Event) { e.Payload = nil }},
		{"invalid payload", func(e *Event) { e.Payload = json.RawMessage(`{"broken"`) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event := validEvent()
			test.edit(&event)
			if err := event.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestAppendRequiresTransaction(t *testing.T) {
	if err := Append(context.Background(), nil, validEvent()); err == nil {
		t.Fatal("expected nil transaction to be rejected")
	}
}
