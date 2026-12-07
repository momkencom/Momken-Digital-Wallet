package transfers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type fakeHistoryStore struct {
	actorID string
	list    []Transfer
	detail  Transfer
	found   bool
	limit   int
	cursor  *PageCursor
}

func (s *fakeHistoryStore) ListByActor(_ context.Context, actorID string, limit int, cursor *PageCursor) ([]Transfer, error) {
	s.actorID, s.limit, s.cursor = actorID, limit, cursor
	return s.list, nil
}
func (s *fakeHistoryStore) GetByActor(_ context.Context, actorID, id string) (Transfer, bool, error) {
	s.actorID = actorID
	return s.detail, s.found && s.detail.ID == id, nil
}

func historyHandler(t *testing.T, history *fakeHistoryStore) (http.Handler, string) {
	t.Helper()
	authStore := &transferAuthStore{}
	authService := auth.NewService(authStore, nil)
	login, err := authService.Register(context.Background(), "history@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(authService, nil, nil, history), login.Token
}

func TestTransferHistoryListsOnlyAuthenticatedActorsAndPaginates(t *testing.T) {
	created := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	history := &fakeHistoryStore{list: []Transfer{
		{ID: "tr_2", Amount: "200", Currency: "YER", Status: StatusApplied, CreatedAt: created},
		{ID: "tr_1", Amount: "100", Currency: "SAR", Status: StatusPending, CreatedAt: created.Add(-time.Hour)},
		{ID: "tr_0", Amount: "50", Currency: "USD", Status: StatusRejected, CreatedAt: created.Add(-2 * time.Hour)},
	}}
	handler, token := historyHandler(t, history)
	req := httptest.NewRequest(http.MethodGet, "/v1/transfers?limit=2", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", response.Code, response.Body.String())
	}
	if history.actorID == "" || history.limit != 3 {
		t.Fatalf("expected authenticated actor and limit+1 query, got actor=%q limit=%d", history.actorID, history.limit)
	}
	var body struct {
		Transfers  []map[string]any `json:"transfers"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Transfers) != 2 || body.NextCursor == "" {
		t.Fatalf("expected two rows and a next cursor: %+v", body)
	}
	for _, row := range body.Transfers {
		for _, forbidden := range []string{"actor_id", "source_wallet_id", "source_balance_id", "destination_balance_id", "blnk_transaction_id", "reference", "idempotency_key"} {
			if _, ok := row[forbidden]; ok {
				t.Fatalf("history response exposed %s", forbidden)
			}
		}
	}
}

func TestTransferHistoryRejectsInvalidCursorAndLimit(t *testing.T) {
	handler, token := historyHandler(t, &fakeHistoryStore{})
	for _, target := range []string{"/v1/transfers?limit=0", "/v1/transfers?limit=101", "/v1/transfers?cursor=not-a-cursor"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d", target, response.Code)
		}
	}
}

func TestTransferDetailIsScopedToAuthenticatedActor(t *testing.T) {
	history := &fakeHistoryStore{detail: Transfer{ID: "tr_owned", Amount: "300", Currency: "USD", Status: StatusApplied, CreatedAt: time.Now().UTC()}, found: true}
	handler, token := historyHandler(t, history)
	req := httptest.NewRequest(http.MethodGet, "/v1/transfers/tr_owned", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK || history.actorID == "" {
		t.Fatalf("expected scoped detail response, got %d: %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "blnk_transaction_id") || strings.Contains(response.Body.String(), "reference") {
		t.Fatal("detail response leaked ledger internals")
	}
}

func TestTransferDetailReturnsNotFoundForOtherActors(t *testing.T) {
	history := &fakeHistoryStore{detail: Transfer{ID: "tr_other"}, found: false}
	handler, token := historyHandler(t, history)
	req := httptest.NewRequest(http.MethodGet, "/v1/transfers/tr_other", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusNotFound {
		t.Fatalf("expected 404 to avoid confirming another user's transfer, got %d", response.Code)
	}
}

func TestTransferHistoryReturnsDirectionAndMaskedCounterparty(t *testing.T) {
	created := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	history := &fakeHistoryStore{list: []Transfer{{
		ID: "tr_incoming", Amount: "500", Currency: "YER", Status: StatusApplied,
		CreatedAt: created, Direction: "incoming", CounterpartyName: "Sender Name",
		CounterpartyAccountNumber: "123456789012",
	}}}
	handler, token := historyHandler(t, history)
	req := httptest.NewRequest(http.MethodGet, "/v1/transfers", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Transfers []struct {
			Direction    string `json:"direction"`
			Counterparty struct {
				DisplayName         string `json:"display_name"`
				AccountNumberMasked string `json:"account_number_masked"`
			} `json:"counterparty"`
		} `json:"transfers"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Transfers) != 1 {
		t.Fatalf("expected one transfer, got %d", len(body.Transfers))
	}
	item := body.Transfers[0]
	if item.Direction != "incoming" || item.Counterparty.DisplayName != "Sender Name" || item.Counterparty.AccountNumberMasked != "••••••••9012" {
		t.Fatalf("unexpected customer-facing transfer details: %+v", item)
	}
	if strings.Contains(response.Body.String(), "123456789012") {
		t.Fatal("full counterparty account number must not be exposed")
	}
}

func TestTransferHistoryRejectsNonCustomerAccounts(t *testing.T) {
	store := &transferAuthStore{}
	authService := auth.NewService(store, nil)
	login, err := authService.Register(context.Background(), "admin-history@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = "admin"
	handler := NewHandler(authService, nil, nil, &fakeHistoryStore{})
	for _, target := range []string{"/v1/transfers", "/v1/transfers/tr_any"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer "+login.Token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d", target, response.Code)
		}
	}
}

func TestCustomerHistoryRemainsAvailableWhenLedgerTransfersAreDisabled(t *testing.T) {
	history := &fakeHistoryStore{list: []Transfer{{ID: "tr_history_only", Amount: "100", Currency: "YER", Status: StatusApplied}}}
	handler, token := historyHandler(t, history)
	get := httptest.NewRequest(http.MethodGet, "/v1/transfers", nil)
	get.Header.Set("Authorization", "Bearer "+token)
	getResponse := httptest.NewRecorder()
	handler.ServeHTTP(getResponse, get)
	if getResponse.Code != http.StatusOK {
		t.Fatalf("history should remain available: %d %s", getResponse.Code, getResponse.Body.String())
	}
	post := httptest.NewRequest(http.MethodPost, "/v1/transfers", strings.NewReader(`{}`))
	post.Header.Set("Authorization", "Bearer "+token)
	post.Header.Set("Idempotency-Key", "disabled-ledger")
	postResponse := httptest.NewRecorder()
	handler.ServeHTTP(postResponse, post)
	if postResponse.Code != http.StatusServiceUnavailable {
		t.Fatalf("money movement must stay disabled: %d %s", postResponse.Code, postResponse.Body.String())
	}
}
