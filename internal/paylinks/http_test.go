package paylinks

import (
	"context"
	"encoding/json"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type authStore struct {
	user    auth.User
	session auth.Session
}

func (s *authStore) CreateUserWithSession(_ context.Context, u auth.User, ss auth.Session) (auth.User, error) {
	now := time.Now().UTC()
	u.PhoneVerifiedAt = &now
	u.PhoneE164 = "+967777454765"
	s.user = u
	s.session = ss
	return u, nil
}
func (s *authStore) UserByEmail(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *authStore) UserByID(context.Context, string) (auth.User, error)    { return s.user, nil }
func (s *authStore) CreateSessionWithAudit(_ context.Context, ss auth.Session, _, _ string) error {
	s.session = ss
	return nil
}
func (s *authStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *authStore) RevokeSessionWithAudit(context.Context, string, string) error { return nil }
func TestHandlerCreatesListsAndPubliclyResolvesOpaqueLink(t *testing.T) {
	a := auth.NewService(&authStore{}, nil)
	login, err := a.Register(context.Background(), "paylink@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	repo := NewService(&memoryStore{})
	h := NewHandler(a, repo)
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodPost, "/v1/paylinks", strings.NewReader(`{"title":"Invoice","amount_minor":500,"currency":"YER"}`)))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauth.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/paylinks", strings.NewReader(`{"title":"Invoice","amount_minor":500,"currency":"YER","description":"Demo"}`))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	created := httptest.NewRecorder()
	h.ServeHTTP(created, req)
	if created.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", created.Code, created.Body.String())
	}
	var l Link
	if err := json.Unmarshal(created.Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	if l.ID == "" || l.OwnerUserID != "" || !l.Demo {
		t.Fatalf("bad public response: %+v", l)
	}
	listReq := httptest.NewRequest(http.MethodGet, "/v1/paylinks", nil)
	listReq.Header.Set("Authorization", "Bearer "+login.Token)
	listed := httptest.NewRecorder()
	h.ServeHTTP(listed, listReq)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), l.ID) {
		t.Fatalf("list: %d %s", listed.Code, listed.Body.String())
	}
	public := httptest.NewRecorder()
	h.ServeHTTP(public, httptest.NewRequest(http.MethodGet, "/v1/paylinks/"+l.ID, nil))
	if public.Code != http.StatusOK || !strings.Contains(public.Body.String(), "Invoice") || !strings.Contains(public.Body.String(), `"can_cancel":false`) {
		t.Fatalf("public resolve should not grant owner controls: %d %s", public.Code, public.Body.String())
	}
	ownerResolve := httptest.NewRecorder()
	ownerReq := httptest.NewRequest(http.MethodGet, "/v1/paylinks/"+l.ID, nil)
	ownerReq.Header.Set("Authorization", "Bearer "+login.Token)
	h.ServeHTTP(ownerResolve, ownerReq)
	if ownerResolve.Code != http.StatusOK || !strings.Contains(ownerResolve.Body.String(), `"can_cancel":true`) {
		t.Fatalf("owner resolve should expose cancel control: %d %s", ownerResolve.Code, ownerResolve.Body.String())
	}

	payerAuth := auth.NewService(&authStore{}, nil)
	payerLogin, err := payerAuth.Register(context.Background(), "sandbox-payer@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	payerHandler := NewHandler(payerAuth, repo)
	payerResolve := httptest.NewRecorder()
	payerGet := httptest.NewRequest(http.MethodGet, "/v1/paylinks/"+l.ID, nil)
	payerGet.Header.Set("Authorization", "Bearer "+payerLogin.Token)
	payerHandler.ServeHTTP(payerResolve, payerGet)
	if payerResolve.Code != http.StatusOK || !strings.Contains(payerResolve.Body.String(), `"can_cancel":false`) {
		t.Fatalf("payer must not receive owner cancel permission: %d %s", payerResolve.Code, payerResolve.Body.String())
	}
	payerSettle := httptest.NewRecorder()
	payerPost := httptest.NewRequest(http.MethodPost, "/v1/paylinks/"+l.ID+"/sandbox/pay", nil)
	payerPost.Header.Set("Authorization", "Bearer "+payerLogin.Token)
	payerHandler.ServeHTTP(payerSettle, payerPost)
	if payerSettle.Code != http.StatusOK || !strings.Contains(payerSettle.Body.String(), `"status":"paid"`) {
		t.Fatalf("authenticated non-owner payer should be able to simulate payment: %d %s", payerSettle.Code, payerSettle.Body.String())
	}
}
func TestHandlerRejectsUnknownFieldsAndInvalidAmounts(t *testing.T) {
	a := auth.NewService(&authStore{}, nil)
	login, err := a.Register(context.Background(), "badpaylink@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(a, NewService(&memoryStore{}))
	for _, body := range []string{`{"title":"x","amount_minor":1,"currency":"YER","status":"paid"}`, `{"title":"x","amount_minor":-1,"currency":"YER"}`, `{"title":"x","amount_minor":1,"currency":"BTC"}`} {
		req := httptest.NewRequest(http.MethodPost, "/v1/paylinks", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+login.Token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s: got %d", body, rec.Code)
		}
	}
}

func TestPublicWebPageRendersSafeDemoRequestAndAppDeepLink(t *testing.T) {
	repo := NewService(&memoryStore{})
	link, err := repo.Create(context.Background(), "owner", `<img src=x onerror=alert(1)>`, 1234, "USD", `<script>alert(1)</script>`)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(nil, repo)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/pay/"+link.ID, nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("unexpected page response: %d %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	if !strings.Contains(body, "momkenwallet://pay/"+link.ID) || !strings.Contains(body, "DEMO · NO PAYMENT COLLECTED") {
		t.Fatalf("missing deep link or demo notice: %s", body)
	}
	if strings.Contains(body, `<img src=x`) || strings.Contains(body, `<script>alert`) {
		t.Fatalf("user content was not escaped: %s", body)
	}
}

func TestHandlerSandboxPaymentAndCancellationRequireOwnerSession(t *testing.T) {
	a := auth.NewService(&authStore{}, nil)
	login, err := a.Register(context.Background(), "sandbox-paylink@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	repo := NewService(&memoryStore{})
	h := NewHandler(a, repo)
	create := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/paylinks", strings.NewReader(`{"title":"Sandbox invoice","amount_minor":500,"currency":"YER"}`))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	h.ServeHTTP(create, req)
	if create.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var link Link
	if err := json.Unmarshal(create.Body.Bytes(), &link); err != nil {
		t.Fatal(err)
	}

	unauthorized := httptest.NewRecorder()
	h.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodPost, "/v1/paylinks/"+link.ID+"/sandbox/pay", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("sandbox payment must require auth, got %d", unauthorized.Code)
	}

	paid := httptest.NewRecorder()
	payReq := httptest.NewRequest(http.MethodPost, "/v1/paylinks/"+link.ID+"/sandbox/pay", nil)
	payReq.Header.Set("Authorization", "Bearer "+login.Token)
	h.ServeHTTP(paid, payReq)
	if paid.Code != http.StatusOK || !strings.Contains(paid.Body.String(), `"status":"paid"`) {
		t.Fatalf("sandbox payment: %d %s", paid.Code, paid.Body.String())
	}

	duplicate := httptest.NewRecorder()
	duplicateReq := httptest.NewRequest(http.MethodPost, "/v1/paylinks/"+link.ID+"/sandbox/pay", nil)
	duplicateReq.Header.Set("Authorization", "Bearer "+login.Token)
	h.ServeHTTP(duplicate, duplicateReq)
	if duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate settlement must conflict, got %d %s", duplicate.Code, duplicate.Body.String())
	}
}

func TestPublicPaylinkPageDisplaysTerminalStatus(t *testing.T) {
	repo := NewService(&memoryStore{})
	link, err := repo.Create(context.Background(), "owner", "Status demo", 900, "YER", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.Cancel(context.Background(), "owner", link.ID); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	NewHandler(nil, repo).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/pay/"+link.ID, nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Status: cancelled") || strings.Contains(response.Body.String(), "Open in Momken Wallet") {
		t.Fatalf("terminal page should show status and hide CTA: %d %s", response.Code, response.Body.String())
	}
}

func TestPaylinkEventsEndpointIsAuthenticatedAndOwnerOnly(t *testing.T) {
	a := auth.NewService(&authStore{}, nil)
	login, err := a.Register(context.Background(), "timeline-owner@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	repo := NewService(&memoryStore{})
	link, err := repo.Create(context.Background(), login.User.ID, "Timeline", 100, "YER", "")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(a, repo)
	noAuth := httptest.NewRecorder()
	h.ServeHTTP(noAuth, httptest.NewRequest(http.MethodGet, "/v1/paylinks/"+link.ID+"/events", nil))
	if noAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected auth, got %d", noAuth.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/paylinks/"+link.ID+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	got := httptest.NewRecorder()
	h.ServeHTTP(got, req)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"type":"created"`) {
		t.Fatalf("owner timeline: %d %s", got.Code, got.Body.String())
	}
	shareReq := httptest.NewRequest(http.MethodPost, "/v1/paylinks/"+link.ID+"/events/shared", nil)
	shareReq.Header.Set("Authorization", "Bearer "+login.Token)
	shared := httptest.NewRecorder()
	h.ServeHTTP(shared, shareReq)
	if shared.Code != http.StatusCreated {
		t.Fatalf("record successful share: %d %s", shared.Code, shared.Body.String())
	}
	listAgain := httptest.NewRecorder()
	h.ServeHTTP(listAgain, req)
	if listAgain.Code != http.StatusOK || !strings.Contains(listAgain.Body.String(), `"type":"shared"`) {
		t.Fatalf("shared event missing from timeline: %d %s", listAgain.Code, listAgain.Body.String())
	}
}
