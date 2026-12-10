package settlements

import (
	"context"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	blnkgo "github.com/blnkfinance/blnk-go"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type settlementAuthStore struct {
	user    auth.User
	session auth.Session
}

func (s *settlementAuthStore) CreateUserWithSession(_ context.Context, u auth.User, v auth.Session) (auth.User, error) {
	s.user = u
	s.session = v
	return u, nil
}
func (s *settlementAuthStore) UserByID(context.Context, string) (auth.User, error) {
	return s.user, nil
}
func (s *settlementAuthStore) CreateSessionWithAudit(_ context.Context, v auth.Session, _, _ string) error {
	s.session = v
	return nil
}
func (s *settlementAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *settlementAuthStore) RevokeSessionWithAudit(context.Context, string, string) error {
	return nil
}

type settlementChecker struct{}

func (settlementChecker) HasAdminPermission(_ context.Context, role, _ string) (bool, error) {
	return role == "admin", nil
}

func settlementToken(t *testing.T, role string) (*auth.Service, string) {
	t.Helper()
	store := &settlementAuthStore{}
	service := auth.NewService(store, nil)
	login, err := service.Register(context.Background(), role+"@example.test", "long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = role
	store.session.ExpiresAt = time.Now().Add(time.Hour)
	return service, login.Token
}

func TestMerchantSettlementAPIRequiresAdminAndNoStore(t *testing.T) {
	service, token := settlementToken(t, "customer")
	handler := NewHandlerWithAuthorization(service, NewService(&fakeStore{}, nil), settlementChecker{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/merchant-settlements", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusForbidden {
		t.Fatalf("customer must not read settlement batches: %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("settlement response must not be cached: %q", response.Header().Get("Cache-Control"))
	}
}

func TestMerchantSettlementAPIUsesAuthenticatedMakerAndRequiresIndependentChecker(t *testing.T) {
	service, token := settlementToken(t, "admin")
	store := &fakeStore{batch: Batch{ID: "batch-1", CreatedBy: "admin-1", Status: "draft"}}
	handler := NewHandlerWithAuthorization(service, NewService(store, fixedClock{now: time.Now().UTC()}), settlementChecker{})
	body := `{"merchant_user_id":"merchant-1","currency":"YER","cutoff_at":"2026-12-10T10:00:00Z"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/merchant-settlements", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", "settle-1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusCreated {
		t.Fatalf("create settlement draft: %d %s", response.Code, response.Body.String())
	}
	if store.createCalls != 1 {
		t.Fatalf("authenticated admin must create exactly one batch: %d", store.createCalls)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("settlement mutation must not be cached")
	}
}

func TestMerchantSettlementReconciliationAPIRequiresPermissionAndPersistsRun(t *testing.T) {
	adminService, adminToken := settlementToken(t, "admin")
	repository := &fakeReconciliationRepository{
		fakeStore: &fakeStore{},
		batch:     Batch{ID: "batch-reconcile", Status: "approved", Currency: "YER", AmountPrecision: 2},
		sources: []ReconciliationSource{{
			Item:            Item{ID: "item-1", BatchID: "batch-reconcile", AllocationStatus: "allocated", SourceType: "purchase", SourceID: "purchase-1", SourceReference: "purchase-ref", GrossAmount: "100", FeeAmount: "0", MerchantNetAmount: "100", AmountPrecision: 2, Currency: "YER"},
			SourceBalanceID: "customer-balance", DestinationBalanceID: "merchant-balance", SourceStatus: "applied", StoredReference: "purchase-ref",
		}},
	}
	ledger := &fakeSettlementLedger{transactions: map[string]*blnkgo.Transaction{
		"purchase-ref_commit": {ParentTransaction: blnkgo.ParentTransaction{Reference: "purchase-ref_commit", PreciseAmount: big.NewInt(100), Precision: 2, Currency: "YER", Source: "customer-balance", Destination: "merchant-balance", Status: blnkgo.PryTransactionStatus("APPLIED")}, TransactionID: "txn-1"},
	}}
	handler := NewHandlerWithAuthorization(adminService, NewServiceWithLedger(repository, ledger, fixedClock{now: time.Now().UTC()}), settlementChecker{})
	unauth := httptest.NewRecorder()
	handler.ServeHTTP(unauth, httptest.NewRequest(http.MethodPost, "/v1/admin/merchant-settlements/batch-reconcile/reconcile", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("reconciliation must require a bearer session: %d", unauth.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/merchant-settlements/batch-reconcile/reconcile", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusCreated || !strings.Contains(response.Body.String(), `"status":"matched"`) {
		t.Fatalf("reconciliation run should be created and returned: %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("reconciliation evidence must not be cached")
	}
	listReq := httptest.NewRequest(http.MethodGet, "/v1/admin/merchant-settlements/batch-reconcile/reconciliations", nil)
	listReq.Header.Set("Authorization", "Bearer "+adminToken)
	listResponse := httptest.NewRecorder()
	handler.ServeHTTP(listResponse, listReq)
	if listResponse.Code != http.StatusOK || !strings.Contains(listResponse.Body.String(), repository.saved.ID) {
		t.Fatalf("reconciliation history should be readable: %d %s", listResponse.Code, listResponse.Body.String())
	}
	detailReq := httptest.NewRequest(http.MethodGet, "/v1/admin/merchant-settlements/batch-reconcile/reconciliations/"+repository.saved.ID, nil)
	detailReq.Header.Set("Authorization", "Bearer "+adminToken)
	detailResponse := httptest.NewRecorder()
	handler.ServeHTTP(detailResponse, detailReq)
	if detailResponse.Code != http.StatusOK || !strings.Contains(detailResponse.Body.String(), "txn-1") {
		t.Fatalf("reconciliation details should retain ledger evidence: %d %s", detailResponse.Code, detailResponse.Body.String())
	}
	customerService, customerToken := settlementToken(t, "customer")
	customerHandler := NewHandlerWithAuthorization(customerService, NewServiceWithLedger(repository, ledger, nil), settlementChecker{})
	customerReq := httptest.NewRequest(http.MethodPost, "/v1/admin/merchant-settlements/batch-reconcile/reconcile", nil)
	customerReq.Header.Set("Authorization", "Bearer "+customerToken)
	customerResponse := httptest.NewRecorder()
	customerHandler.ServeHTTP(customerResponse, customerReq)
	if customerResponse.Code != http.StatusForbidden {
		t.Fatalf("customer must not reconcile merchant settlements: %d", customerResponse.Code)
	}
}

func TestMerchantSettlementReconciliationFailsClosedWithoutLedger(t *testing.T) {
	service, token := settlementToken(t, "admin")
	handler := NewHandlerWithAuthorization(service, NewService(&fakeStore{}, nil), settlementChecker{})
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/merchant-settlements/batch-1/reconcile", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("reconciliation must fail closed without a configured ledger: %d %s", response.Code, response.Body.String())
	}
}
