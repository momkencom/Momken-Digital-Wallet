package paylinks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

func TestExpiredCancellationReturnsConflictAndRecordsExpiry(t *testing.T) {
	now := time.Now().UTC()
	store := &memoryStore{}
	service := NewService(store)
	service.now = func() time.Time { return now }
	link, err := service.Create(context.Background(), "owner", "Expiring cancellation", 100, "YER", "")
	if err != nil {
		t.Fatal(err)
	}

	now = link.ExpiresAt
	if _, err := service.Cancel(context.Background(), "owner", link.ID); err != ErrConflict {
		t.Fatalf("expired cancellation must conflict, got %v", err)
	}
	got, err := service.Get(context.Background(), link.ID)
	if err != nil || got.Status != "expired" {
		t.Fatalf("expiry must remain persisted, got %+v err=%v", got, err)
	}
	events, err := service.Events(context.Background(), "owner", link.ID)
	if err != nil || len(events) != 2 || events[1].Type != "expired" {
		t.Fatalf("expected creation and expiry events, got %+v err=%v", events, err)
	}
}

func TestExpiredSandboxPaymentReturnsHTTPConflict(t *testing.T) {
	a := auth.NewService(&authStore{}, nil)
	login, err := a.Register(context.Background(), "expired-paylink@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	service := NewService(&memoryStore{})
	service.now = func() time.Time { return now }
	link, err := service.Create(context.Background(), login.User.ID, "Expired demo", 500, "YER", "")
	if err != nil {
		t.Fatal(err)
	}
	now = link.ExpiresAt

	handler := NewHandler(a, service)
	req := httptest.NewRequest(http.MethodPost, "/v1/paylinks/"+link.ID+"/sandbox/pay", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)

	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "already terminal or expired") {
		t.Fatalf("expired sandbox payment must return 409, got %d %s", response.Code, response.Body.String())
	}
}
