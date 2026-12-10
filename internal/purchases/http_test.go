package purchases

import (
	"context"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/transfers"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type testAuthStore struct {
	user    auth.User
	session auth.Session
}

func (s *testAuthStore) CreateUserWithSession(_ context.Context, u auth.User, ss auth.Session) (auth.User, error) {
	if u.Role == "customer" {
		verifiedAt := time.Now().UTC()
		u.PhoneE164 = "+967777454765"
		u.PhoneVerifiedAt = &verifiedAt
	}
	s.user = u
	s.session = ss
	return u, nil
}
func (s *testAuthStore) UserByEmail(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *testAuthStore) UserByID(context.Context, string) (auth.User, error)    { return s.user, nil }
func (s *testAuthStore) CreateSessionWithAudit(_ context.Context, ss auth.Session, _, _ string) error {
	s.session = ss
	return nil
}
func (s *testAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *testAuthStore) RevokeSessionWithAudit(context.Context, string, string) error { return nil }

type fakeExecutor struct {
	request transfers.Request
	result  transfers.Transfer
	err     error
	calls   int
}

func (f *fakeExecutor) Transfer(_ context.Context, r transfers.Request) (transfers.Transfer, error) {
	f.calls++
	f.request = r
	return f.result, f.err
}
func TestPurchaseRequiresCustomerAndStrictPointNumber(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "buyer@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{result: transfers.Transfer{ID: "purchase-1", Amount: "2500", Currency: "YER", Status: transfers.StatusApplied, CreatedAt: time.Now()}}
	h := NewHandler(a, exec)
	for _, body := range []string{"{\"source_wallet_id\":\"wallet-1\",\"point_number\":\"12345\",\"amount\":\"2500\",\"currency\":\"YER\"}", "{\"source_wallet_id\":\"wallet-1\",\"point_number\":\"123456\",\"amount\":\"0\",\"currency\":\"YER\"}", "{\"source_wallet_id\":\"wallet-1\",\"point_number\":\"123456\",\"amount\":\"2500\",\"currency\":\"EUR\"}", "{\"source_wallet_id\":\"wallet-1\",\"point_number\":\"123456\",\"amount\":\"2500\",\"currency\":\"YER\",\"actor_id\":\"victim\"}"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/purchases", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+login.Token)
		req.Header.Set("Idempotency-Key", "purchase-001")
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusBadRequest {
			t.Fatalf("body %s: expected 400 got %d %s", body, res.Code, res.Body.String())
		}
	}
	if exec.calls != 0 {
		t.Fatal("invalid purchase request reached ledger executor")
	}
}
func TestPurchasePassesAuthenticatedActorAndIdempotencyKey(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "buyer2@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{result: transfers.Transfer{ID: "p_1", Amount: "2500", Currency: "YER", Status: transfers.StatusApplied, FeeAmount: "250", MerchantNetAmount: "2250"}}
	h := NewHandler(a, exec)
	req := httptest.NewRequest(http.MethodPost, "/v1/purchases", strings.NewReader("{\"source_wallet_id\":\"wallet-1\",\"point_number\":\"123456789012\",\"amount\":\"2500\",\"currency\":\"YER\",\"description\":\"coffee\"}"))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	req.Header.Set("Idempotency-Key", "purchase-001")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusCreated {
		t.Fatalf("expected 201 got %d %s", res.Code, res.Body.String())
	}
	if got := res.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("purchase response must not be cached, got Cache-Control %q", got)
	}
	if exec.calls != 1 || exec.request.ActorID != login.User.ID || exec.request.DestinationWalletID != "123456789012" || exec.request.IdempotencyKey != "purchase-001" || !exec.request.ApplyMerchantFee {
		t.Fatalf("wrong execution request: %+v", exec.request)
	}
	for _, field := range []string{`"gross_amount":"2500"`, `"fee_amount":"250"`, `"merchant_net_amount":"2250"`} {
		if !strings.Contains(res.Body.String(), field) {
			t.Fatalf("purchase response omitted fee allocation field %s: %s", field, res.Body.String())
		}
	}
	for _, secret := range []string{"source_balance_id", "destination_balance_id", "reference", "blnk_transaction_id", "wallet-1"} {
		if strings.Contains(res.Body.String(), secret) {
			t.Fatalf("response leaked %q: %s", secret, res.Body.String())
		}
	}
}
func TestPurchaseRequiresAuthenticationAndIdempotencyKey(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	h := NewHandler(a, &fakeExecutor{})
	req := httptest.NewRequest(http.MethodPost, "/v1/purchases", strings.NewReader("{}"))
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 got %d", res.Code)
	}
	login, err := a.Register(context.Background(), "buyer3@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/v1/purchases", strings.NewReader("{\"source_wallet_id\":\"wallet-1\",\"point_number\":\"123456\",\"amount\":\"2500\",\"currency\":\"YER\"}"))
	h = NewHandler(a, &fakeExecutor{})
	req.Header.Set("Authorization", "Bearer "+login.Token)
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 missing idempotency key got %d", res.Code)
	}
}

func TestPurchaseReturnsAcceptedForUnknownLedgerOutcome(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "buyer4@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{result: transfers.Transfer{ID: "p_unknown", Amount: "2500", Currency: "YER", Status: transfers.StatusUnknown}, err: transfers.ErrOutcomeUnknown}
	h := NewHandler(a, exec)
	req := httptest.NewRequest(http.MethodPost, "/v1/purchases", strings.NewReader("{\"source_wallet_id\":\"wallet-1\",\"point_number\":\"123456\",\"amount\":\"2500\",\"currency\":\"YER\"}"))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	req.Header.Set("Idempotency-Key", "purchase-unknown")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusAccepted || !strings.Contains(res.Body.String(), "unknown") {
		t.Fatalf("ambiguous ledger result must be accepted for reconciliation: %d %s", res.Code, res.Body.String())
	}
}
func TestPurchaseRejectsMerchantSession(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "merchant4@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = "merchant"
	exec := &fakeExecutor{}
	h := NewHandler(a, exec)
	req := httptest.NewRequest(http.MethodPost, "/v1/purchases", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden || exec.calls != 0 {
		t.Fatalf("merchant account must not pay as a customer: %d calls=%d", res.Code, exec.calls)
	}
}

func TestPurchaseReturnsUnavailableWhenLedgerExecutorIsNotConfigured(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "purchase-unavailable@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(a, nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/purchases", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("authenticated request without ledger executor must fail closed with 503, got %d", res.Code)
	}
}

func TestPurchaseRequiresAuthenticationBeforeCheckingUnavailableExecutor(t *testing.T) {
	h := NewHandler(auth.NewService(&testAuthStore{}, nil), nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/purchases", strings.NewReader("{}"))
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request must return 401 even when executor is disabled, got %d", res.Code)
	}
}

func TestMerchantRefundRequiresAuthenticationBeforeCheckingUnavailableExecutor(t *testing.T) {
	h := NewRefundHandler(auth.NewService(&testAuthStore{}, nil), nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/merchant/purchases/purchase-1/refund", strings.NewReader("{}"))
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated refund must return 401 even when executor is disabled, got %d", res.Code)
	}
}

func TestMerchantRefundRequiresMerchantAndPassesPurchaseScopedCommand(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "merchant-refund@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	verifiedAt := time.Now().UTC()
	store.user.Role = "merchant"
	store.user.PhoneVerifiedAt = &verifiedAt
	exec := &fakeExecutor{result: transfers.Transfer{ID: "refund-1", Amount: "2500", Currency: "YER", Status: transfers.StatusApplied, CreatedAt: verifiedAt}}
	h := NewRefundHandler(a, exec)
	req := httptest.NewRequest(http.MethodPost, "/v1/merchant/purchases/purchase-1/refund", strings.NewReader(`{"source_wallet_id":"merchant-wallet","amount":"2500","currency":"YER"}`))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	req.Header.Set("Idempotency-Key", "refund-request-1")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusCreated {
		t.Fatalf("expected applied refund, got %d %s", res.Code, res.Body.String())
	}
	if exec.calls != 1 || exec.request.ActorID != login.User.ID || exec.request.SourceWalletID != "merchant-wallet" ||
		exec.request.DestinationWalletID != "purchase-1" || exec.request.ReferencePrefix != "purchase_refund_" || exec.request.ParentOperationID != "purchase-1" ||
		exec.request.IdempotencyKey != "refund-request-1" {
		t.Fatalf("refund command is not scoped to the authenticated merchant and purchase: %+v", exec.request)
	}
	if got := res.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("refund response must not be cached, got %q", got)
	}
	for _, secret := range []string{"source_balance_id", "destination_balance_id", "reference", "blnk_transaction_id", "merchant-wallet"} {
		if strings.Contains(res.Body.String(), secret) {
			t.Fatalf("refund response leaked %q: %s", secret, res.Body.String())
		}
	}
}

func TestMerchantRefundRejectsCustomerAndUnverifiedMerchant(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "customer-refund@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{}
	h := NewRefundHandler(a, exec)
	req := httptest.NewRequest(http.MethodPost, "/v1/merchant/purchases/purchase-1/refund", strings.NewReader(`{"source_wallet_id":"merchant-wallet","amount":"2500","currency":"YER"}`))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	req.Header.Set("Idempotency-Key", "refund-request-2")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden || exec.calls != 0 {
		t.Fatalf("customer must not initiate merchant refund: status=%d calls=%d", res.Code, exec.calls)
	}

	store.user.Role = "merchant"
	store.user.PhoneVerifiedAt = nil
	req = httptest.NewRequest(http.MethodPost, "/v1/merchant/purchases/purchase-1/refund", strings.NewReader(`{"source_wallet_id":"merchant-wallet","amount":"2500","currency":"YER"}`))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	req.Header.Set("Idempotency-Key", "refund-request-3")
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized || exec.calls != 0 {
		t.Fatalf("unverified merchant must not initiate refund: status=%d calls=%d", res.Code, exec.calls)
	}
}

func TestMerchantRefundRequiresIdempotencyAndPositiveMinorUnitAmount(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "merchant-refund-validation@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	verifiedAt := time.Now().UTC()
	store.user.Role = "merchant"
	store.user.PhoneVerifiedAt = &verifiedAt
	exec := &fakeExecutor{}
	h := NewRefundHandler(a, exec)
	for _, tc := range []struct {
		body string
		key  string
	}{
		{`{"source_wallet_id":"merchant-wallet","amount":"0","currency":"YER"}`, "refund-0"},
		{`{"source_wallet_id":"merchant-wallet","amount":"1.0","currency":"YER"}`, "refund-decimal"},
		{`{"source_wallet_id":"merchant-wallet","amount":"100","currency":"EUR"}`, "refund-currency"},
		{`{"source_wallet_id":"merchant-wallet","amount":"100","currency":"YER"}`, ""},
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/merchant/purchases/purchase-1/refund", strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+login.Token)
		if tc.key != "" {
			req.Header.Set("Idempotency-Key", tc.key)
		}
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusBadRequest {
			t.Fatalf("invalid refund body/key should return 400, got %d %s", res.Code, res.Body.String())
		}
	}
	if exec.calls != 0 {
		t.Fatal("invalid refund requests must not reach the ledger executor")
	}
}

func TestMerchantRefundReturnsAcceptedForAmbiguousLedgerOutcome(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "merchant-refund-unknown@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	verifiedAt := time.Now().UTC()
	store.user.Role = "merchant"
	store.user.PhoneVerifiedAt = &verifiedAt
	exec := &fakeExecutor{result: transfers.Transfer{ID: "refund-unknown", Amount: "2500", Currency: "YER", Status: transfers.StatusUnknown}, err: transfers.ErrOutcomeUnknown}
	h := NewRefundHandler(a, exec)
	req := httptest.NewRequest(http.MethodPost, "/v1/merchant/purchases/purchase-1/refund", strings.NewReader(`{"source_wallet_id":"merchant-wallet","amount":"2500","currency":"YER"}`))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	req.Header.Set("Idempotency-Key", "refund-unknown-key")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusAccepted || !strings.Contains(res.Body.String(), "unknown") {
		t.Fatalf("ambiguous refund must remain pending reconciliation, got %d %s", res.Code, res.Body.String())
	}
}

func TestMerchantRefundMapsFinancialGuardsToClientErrors(t *testing.T) {
	store := &testAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "merchant-refund-errors@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	verifiedAt := time.Now().UTC()
	store.user.Role = "merchant"
	store.user.PhoneVerifiedAt = &verifiedAt
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"over refund", ErrRefundLimitExceeded, http.StatusUnprocessableEntity},
		{"precision changed", ErrRefundPolicyMismatch, http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec := &fakeExecutor{err: tc.err}
			h := NewRefundHandler(a, exec)
			req := httptest.NewRequest(http.MethodPost, "/v1/merchant/purchases/purchase-1/refund", strings.NewReader(`{"source_wallet_id":"merchant-wallet","amount":"100","currency":"YER"}`))
			req.Header.Set("Authorization", "Bearer "+login.Token)
			req.Header.Set("Idempotency-Key", "refund-error-"+tc.name)
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != tc.want {
				t.Fatalf("expected %d, got %d %s", tc.want, res.Code, res.Body.String())
			}
		})
	}
}
