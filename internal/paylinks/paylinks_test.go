package paylinks

import (
	"context"
	"testing"
	"time"
)

type memoryStore struct {
	items  map[string]Link
	events map[string][]Event
}

func (m *memoryStore) Create(_ context.Context, l Link) (Link, error) {
	if m.items == nil {
		m.items = map[string]Link{}
	}
	m.items[l.ID] = l
	if m.events == nil {
		m.events = map[string][]Event{}
	}
	m.events[l.ID] = append(m.events[l.ID], Event{Type: "created", CreatedAt: l.CreatedAt})
	return l, nil
}
func (m *memoryStore) ListByOwner(_ context.Context, owner string) ([]Link, error) {
	out := []Link{}
	for _, l := range m.items {
		if l.OwnerUserID == owner {
			out = append(out, l)
		}
	}
	return out, nil
}
func (m *memoryStore) Get(_ context.Context, id string) (Link, error) {
	l, ok := m.items[id]
	if !ok {
		return Link{}, ErrNotFound
	}
	if l.Status == "unpaid" && !l.ExpiresAt.IsZero() && !time.Now().Before(l.ExpiresAt) {
		l.Status = "expired"
		m.items[id] = l
		if m.events == nil {
			m.events = map[string][]Event{}
		}
		m.events[id] = append(m.events[id], Event{Type: "expired", CreatedAt: time.Now().UTC()})
	}
	return l, nil
}
func (m *memoryStore) Transition(_ context.Context, owner, id, status string, now time.Time) (Link, error) {
	l, ok := m.items[id]
	if !ok || (owner != "" && l.OwnerUserID != owner) {
		return Link{}, ErrNotFound
	}
	if l.Status != "unpaid" || !l.Demo {
		return Link{}, ErrConflict
	}
	if !now.Before(l.ExpiresAt) {
		l.Status = "expired"
	} else if status == "paid" || status == "cancelled" {
		l.Status = status
	} else {
		return Link{}, ErrInvalid
	}
	m.items[id] = l
	if m.events == nil {
		m.events = map[string][]Event{}
	}
	eventType := map[string]string{"paid": "sandbox_paid", "cancelled": "cancelled", "expired": "expired"}[l.Status]
	m.events[id] = append(m.events[id], Event{Type: eventType, CreatedAt: now})
	return l, nil
}
func (m *memoryStore) RecordShared(_ context.Context, owner, id string, now time.Time) error {
	l, ok := m.items[id]
	if !ok || l.OwnerUserID != owner {
		return ErrNotFound
	}
	if m.events == nil {
		m.events = map[string][]Event{}
	}
	m.events[id] = append(m.events[id], Event{Type: "shared", CreatedAt: now})
	return nil
}

func (m *memoryStore) Events(_ context.Context, owner, id string) ([]Event, error) {
	l, ok := m.items[id]
	if !ok || l.OwnerUserID != owner {
		return nil, ErrNotFound
	}
	return append([]Event(nil), m.events[id]...), nil
}

func TestCreateProducesUnpredictableDemoLinkWithMinorUnits(t *testing.T) {
	s := NewService(&memoryStore{})
	l, err := s.Create(context.Background(), "customer-1", "Invoice", 2500, "yer", "Test")
	if err != nil {
		t.Fatal(err)
	}
	if l.ID == "" || l.AmountMinor != 2500 || l.Currency != "YER" || l.Status != "unpaid" || !l.Demo {
		t.Fatalf("unexpected link: %+v", l)
	}
	if len(l.ID) < 30 {
		t.Fatalf("id is not sufficiently random: %q", l.ID)
	}
}
func TestCreateRejectsInvalidAmountCurrencyAndTitle(t *testing.T) {
	s := NewService(&memoryStore{})
	for _, tc := range []struct {
		title    string
		amount   int64
		currency string
	}{{"", 1, "YER"}, {"ok", 0, "YER"}, {"ok", 1, "BTC"}, {string(make([]byte, 81)), 1, "YER"}} {
		if _, err := s.Create(context.Background(), "u", tc.title, tc.amount, tc.currency, ""); err != ErrInvalid {
			t.Fatalf("expected invalid input for %+v, got %v", tc, err)
		}
	}
}
func TestListOnlyReturnsOwnersLinks(t *testing.T) {
	m := &memoryStore{items: map[string]Link{"a": {ID: "a", OwnerUserID: "u1", CreatedAt: time.Now()}, "b": {ID: "b", OwnerUserID: "u2"}}}
	rows, err := NewService(m).List(context.Background(), "u1")
	if err != nil || len(rows) != 1 || rows[0].ID != "a" {
		t.Fatalf("unexpected rows: %+v, %v", rows, err)
	}
}

func TestSandboxPaymentAndCancellationAreOneWayTransitions(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	store := &memoryStore{}
	service := NewService(store)
	service.now = func() time.Time { return now }
	paid, err := service.Create(context.Background(), "owner", "Paid demo", 100, "YER", "")
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := service.Create(context.Background(), "owner", "Cancelled demo", 200, "YER", "")
	if err != nil {
		t.Fatal(err)
	}
	paid, err = service.SimulatePayment(context.Background(), paid.ID)
	if err != nil || paid.Status != "paid" {
		t.Fatalf("simulate payment: %+v %v", paid, err)
	}
	if _, err = service.Cancel(context.Background(), "owner", paid.ID); err != ErrConflict {
		t.Fatalf("paid link must be terminal, got %v", err)
	}
	cancelled, err = service.Cancel(context.Background(), "owner", cancelled.ID)
	if err != nil || cancelled.Status != "cancelled" {
		t.Fatalf("cancel: %+v %v", cancelled, err)
	}
	if _, err = service.SimulatePayment(context.Background(), cancelled.ID); err != ErrConflict {
		t.Fatalf("cancelled link must be terminal, got %v", err)
	}
}

func TestPaylinkExpiresAfterTwentyFourHoursAndCannotBePaid(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	store := &memoryStore{}
	service := NewService(store)
	service.now = func() time.Time { return now }
	link, err := service.Create(context.Background(), "owner", "Expiring demo", 100, "YER", "")
	if err != nil {
		t.Fatal(err)
	}
	if !link.ExpiresAt.Equal(now.Add(24 * time.Hour)) {
		t.Fatalf("unexpected expiry: %s", link.ExpiresAt)
	}
	now = link.ExpiresAt
	if _, err = service.SimulatePayment(context.Background(), link.ID); err != ErrConflict {
		t.Fatalf("expired payment attempt must conflict, got %v", err)
	}
	got, err := service.Get(context.Background(), link.ID)
	if err != nil || got.Status != "expired" {
		t.Fatalf("expiry must still be persisted: %+v %v", got, err)
	}
}

func TestSandboxPayerCanPaySharedLinkButOnlyOwnerCanCancel(t *testing.T) {
	store := &memoryStore{}
	service := NewService(store)
	link, err := service.Create(context.Background(), "owner-1", "Owned demo", 100, "YER", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Cancel(context.Background(), "owner-2", link.ID); err != ErrNotFound {
		t.Fatalf("expected not found for non-owner cancellation, got %v", err)
	}
	if paid, err := service.SimulatePayment(context.Background(), link.ID); err != nil || paid.Status != "paid" {
		t.Fatalf("authenticated sandbox payer should be able to settle shared demo link: %+v %v", paid, err)
	}
}

func TestNonDemoPaylinkCannotUseSandboxSettlement(t *testing.T) {
	store := &memoryStore{items: map[string]Link{"live-link": {ID: "live-link", OwnerUserID: "owner", Status: "unpaid", Demo: false, ExpiresAt: time.Now().Add(time.Hour)}}}
	if _, err := NewService(store).SimulatePayment(context.Background(), "live-link"); err != ErrConflict {
		t.Fatalf("non-demo link must be rejected by sandbox, got %v", err)
	}
}

func TestPaylinkTimelineReturnsCreationAndTerminalEventsOnlyToOwner(t *testing.T) {
	store := &memoryStore{items: map[string]Link{"timeline-123": {ID: "timeline-123", OwnerUserID: "owner", Status: "unpaid", Demo: true, ExpiresAt: time.Now().Add(time.Hour)}}, events: map[string][]Event{"timeline-123": {{Type: "created", CreatedAt: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)}, {Type: "sandbox_paid", CreatedAt: time.Date(2026, 12, 9, 0, 1, 0, 0, time.UTC)}}}}
	events, err := NewService(store).Events(context.Background(), "owner", "timeline-123")
	if err != nil || len(events) != 2 || events[0].Type != "created" || events[1].Type != "sandbox_paid" {
		t.Fatalf("unexpected timeline: %+v %v", events, err)
	}
	if _, err := NewService(store).Events(context.Background(), "intruder", "timeline-123"); err != ErrNotFound {
		t.Fatalf("timeline must be owner-only, got %v", err)
	}
}

func TestPaylinkTimelineIncludesExpiryEvent(t *testing.T) {
	now := time.Date(2026, 12, 9, 6, 0, 0, 0, time.UTC)
	store := &memoryStore{items: map[string]Link{"expiry-timeline": {ID: "expiry-timeline", OwnerUserID: "owner", Status: "unpaid", Demo: true, ExpiresAt: now.Add(-time.Minute)}}}
	service := NewService(store)
	service.now = func() time.Time { return now }
	got, err := service.Get(context.Background(), "expiry-timeline")
	if err != nil || got.Status != "expired" {
		t.Fatalf("expected expired link, got %+v err=%v", got, err)
	}
	events, err := service.Events(context.Background(), "owner", "expiry-timeline")
	if err != nil || len(events) != 1 || events[0].Type != "expired" {
		t.Fatalf("expected expiry event, got %+v err=%v", events, err)
	}
}
