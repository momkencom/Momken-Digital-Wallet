package apidocs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestHandlerServesSwaggerUIAndOpenAPI(t *testing.T) {
	h := NewHandler()

	redirect := httptest.NewRecorder()
	h.ServeHTTP(redirect, httptest.NewRequest("GET", "/docs", nil))
	if redirect.Code != http.StatusPermanentRedirect || redirect.Header().Get("Location") != "/docs/" {
		t.Fatalf("unexpected docs redirect: %d %q", redirect.Code, redirect.Header().Get("Location"))
	}

	ui := httptest.NewRecorder()
	h.ServeHTTP(ui, httptest.NewRequest("GET", "/docs/", nil))
	if ui.Code != 200 || !strings.Contains(ui.Header().Get("Content-Type"), "text/html") || !strings.Contains(ui.Body.String(), "SwaggerUIBundle") || !strings.Contains(ui.Body.String(), "/openapi.yaml") {
		t.Fatalf("unexpected docs response: status=%d content-type=%q body=%s", ui.Code, ui.Header().Get("Content-Type"), ui.Body.String())
	}

	spec := httptest.NewRecorder()
	h.ServeHTTP(spec, httptest.NewRequest("GET", "/openapi.yaml", nil))
	if spec.Code != 200 || !strings.Contains(spec.Header().Get("Content-Type"), "yaml") {
		t.Fatalf("unexpected spec response: status=%d content-type=%q", spec.Code, spec.Header().Get("Content-Type"))
	}
	var document map[string]any
	if err := json.Unmarshal([]byte("{}"), &document); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(spec.Body.String(), "openapi: 3.1.0") || !strings.Contains(spec.Body.String(), "/v1/transfers") || !strings.Contains(spec.Body.String(), "/v1/auth/me/alternate-number") || !strings.Contains(spec.Body.String(), "bearerAuth") {
		t.Fatalf("OpenAPI document is missing required API contract sections")
	}
}

func TestHandlerRejectsUnknownPathsAndMethods(t *testing.T) {
	h := NewHandler()
	for _, tc := range []struct {
		method, path string
		want         int
	}{{"GET", "/unknown", 404}, {"POST", "/docs/", 405}, {"POST", "/openapi.yaml", 405}} {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(tc.method, tc.path, nil))
		if r.Code != tc.want {
			t.Errorf("%s %s: got %d want %d", tc.method, tc.path, r.Code, tc.want)
		}
	}
}

func TestOpenAPIExposesInteractiveInputsForClientAndAdminOperations(t *testing.T) {
	spec := httptest.NewRecorder()
	NewHandler().ServeHTTP(spec, httptest.NewRequest("GET", "/openapi.yaml", nil))
	body := spec.Body.String()
	for _, required := range []string{
		"/v1/auth/register:", "requestBody:", "email:", "password:",
		"/v1/auth/login:", "/v1/auth/refresh:", "/v1/auth/change-password:",
		"/v1/transfers:", "source_wallet_id:", "name: Idempotency-Key",
		"/v1/recipients/lookup:", "identifier:", "/v1/wallets/{id}/statement:",
		"name: id", "name: limit", "/v1/admin/staff/invitations:",
		"/v1/admin/staff/{id}/role:", "reason:",
		"/v1/paylinks:", "amount_minor:", "/v1/paylinks/{id}:", "/v1/paylinks/{id}/sandbox/pay:", "/v1/paylinks/{id}/cancel:", "/pay/{id}:",
		"/v1/merchant/application:", "/v1/merchant/points:", "/v1/merchant/points/{id}/status:",
		"/v1/admin/merchant-applications/{id}/review:",
	} {
		if !strings.Contains(body, required) {
			t.Errorf("OpenAPI is missing interactive input %q", required)
		}
	}
}

func TestOpenAPIAuthenticationSecurityMatchesAuthEndpointPolicy(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("serve OpenAPI: %d", response.Code)
	}
	var document struct {
		Security []map[string][]string `yaml:"security"`
		Paths    map[string]map[string]struct {
			Security []map[string][]string `yaml:"security"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatalf("parse OpenAPI: %v", err)
	}
	if len(document.Security) != 1 || document.Security[0]["bearerAuth"] == nil {
		t.Fatal("OpenAPI must default to bearer authentication")
	}
	protected := map[string][]string{
		"/v1/auth/sessions":               {"get"},
		"/v1/auth/sessions/{sessionID}":   {"delete"},
		"/v1/auth/logout":                 {"post"},
		"/v1/auth/sessions/revoke-others": {"post"},
		"/v1/auth/logout-all":             {"post"},
		"/v1/auth/change-password":        {"post"},
		"/v1/auth/me":                     {"get", "patch"},
		"/v1/auth/me/alternate-number":    {"post"},
		"/v1/auth/phone/otp":              {"post"},
		"/v1/auth/phone/verify":           {"post"},
	}
	for path, methods := range protected {
		for _, method := range methods {
			op, ok := document.Paths[path][method]
			if !ok || len(op.Security) != 1 || op.Security[0]["bearerAuth"] == nil {
				t.Errorf("%s %s must explicitly require bearerAuth", method, path)
			}
		}
	}
	public := map[string][]string{
		"/health/live":                        {"get"},
		"/health/ready":                       {"get"},
		"/pay/{id}":                           {"get"},
		"/v1/paylinks/{id}":                   {"get"},
		"/v1/auth/register":                   {"post"},
		"/v1/individual/register":             {"post"},
		"/v1/auth/login":                      {"post"},
		"/v1/auth/refresh":                    {"post"},
		"/v1/auth/password/recovery/request":  {"post"},
		"/v1/auth/password/recovery/complete": {"post"},
		"/v1/auth/phone/login/otp":            {"post"},
		"/v1/auth/phone/login/verify":         {"post"},
		"/v1/auth/accept-invitation":          {"post"},
	}
	for path, methods := range public {
		for _, method := range methods {
			op, ok := document.Paths[path][method]
			if !ok || op.Security == nil || len(op.Security) != 0 {
				t.Errorf("%s %s must explicitly be public", method, path)
			}
		}
	}
	for path, operations := range document.Paths {
		for method, op := range operations {
			if op.Security == nil || len(op.Security) != 0 {
				continue
			}
			allowed := false
			for _, expectedMethod := range public[path] {
				if method == expectedMethod {
					allowed = true
					break
				}
			}
			if !allowed {
				t.Errorf("unexpected public operation %s %s; protected API operations must inherit bearerAuth", method, path)
			}
		}
	}
}

func TestOpenAPIEnrollmentAndRefundContractsAreTyped(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("serve OpenAPI: %d", response.Code)
	}
	var document struct {
		Paths map[string]map[string]struct {
			RequestBody struct {
				Content map[string]struct {
					Schema struct {
						Ref string `yaml:"$ref"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"requestBody"`
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Ref string `yaml:"$ref"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"paths"`
		Components struct {
			Schemas map[string]struct {
				Required   []string       `yaml:"required"`
				Properties map[string]any `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatalf("parse OpenAPI: %v", err)
	}
	requestRefs := map[string]string{
		"/v1/individual/register": "#/components/schemas/IndividualRegistrationRequest",
		"/v1/merchant/register":   "#/components/schemas/MerchantRegistrationRequest",
		"/v1/partner/register":    "#/components/schemas/PartnerRegistrationRequest",
	}
	for path, want := range requestRefs {
		operation, ok := document.Paths[path]["post"]
		if !ok {
			t.Errorf("missing POST %s", path)
			continue
		}
		got := operation.RequestBody.Content["application/json"].Schema.Ref
		if got != want {
			t.Errorf("POST %s request schema = %q, want %q", path, got, want)
		}
	}
	individual := document.Components.Schemas["IndividualRegistrationRequest"]
	for _, field := range []string{"phone", "password", "first_name", "last_name", "gender"} {
		if _, ok := individual.Properties[field]; !ok {
			t.Errorf("individual registration schema missing %q", field)
		}
	}
	refund, ok := document.Paths["/v1/merchant/purchases/{id}/refund"]["post"]
	if !ok {
		t.Fatal("missing merchant purchase refund operation")
	}
	for _, status := range []string{"201", "202"} {
		if got := refund.Responses[status].Content["application/json"].Schema.Ref; got != "#/components/schemas/PurchaseRefundResponse" {
			t.Errorf("refund response %s schema = %q", status, got)
		}
	}
	for _, status := range []string{"400", "401", "403", "409", "422", "429", "500", "503"} {
		if got := refund.Responses[status].Content["application/json"].Schema.Ref; got != "#/components/schemas/APIError" {
			t.Errorf("refund error response %s schema = %q", status, got)
		}
	}
	if _, ok := document.Components.Schemas["PurchaseRefund"]; !ok {
		t.Fatal("PurchaseRefund schema is missing")
	}
}

func TestOpenAPIDocumentsObservedAuthenticationAndValidationFailures(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("serve OpenAPI: %d", response.Code)
	}
	var document struct {
		Security []map[string][]string `yaml:"security"`
		Paths    map[string]map[string]struct {
			Security  *([]map[string][]string) `yaml:"security"`
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Ref string `yaml:"$ref"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatalf("parse OpenAPI: %v", err)
	}
	for path, operations := range document.Paths {
		for method, operation := range operations {
			protected := document.Security != nil
			if operation.Security != nil {
				protected = len(*operation.Security) > 0
			}
			if protected {
				unauthorized, ok := operation.Responses["401"]
				if !ok {
					t.Errorf("%s %s is bearer-protected but does not document 401", method, path)
					continue
				}
				if got := unauthorized.Content["application/json"].Schema.Ref; got != "#/components/schemas/APIError" {
					t.Errorf("%s %s 401 schema = %q, want APIError", method, path, got)
				}
			}
		}
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/v1/individual/register"},
		{http.MethodPost, "/v1/auth/register"},
		{http.MethodPost, "/v1/auth/login"},
		{http.MethodPost, "/v1/auth/refresh"},
		{http.MethodPost, "/v1/auth/phone/login/verify"},
		{http.MethodPost, "/v1/auth/accept-invitation"},
	} {
		badRequest, ok := document.Paths[route.path][strings.ToLower(route.method)].Responses["400"]
		if !ok {
			t.Errorf("%s %s must document observed validation response 400", route.method, route.path)
			continue
		}
		if got := badRequest.Content["application/json"].Schema.Ref; got != "#/components/schemas/APIError" {
			t.Errorf("%s %s 400 schema = %q, want APIError", route.method, route.path, got)
		}
	}
}

func TestOpenAPIWalletProvisioningDocumentsRateLimitResponse(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	var document struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Ref string `yaml:"$ref"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	limited, ok := document.Paths["/v1/wallets/provision"]["post"].Responses["429"]
	if !ok {
		t.Fatal("wallet provisioning must document observed 429 rate-limit response")
	}
	if got := limited.Content["application/json"].Schema.Ref; got != "#/components/schemas/APIError" {
		t.Fatalf("429 schema = %q, want APIError", got)
	}
}

func TestOpenAPIRateLimitedOperationsDocumentTyped429And503(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	var document struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Ref string `yaml:"$ref"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"/v1/auth/login", "/v1/auth/register", "/v1/auth/refresh", "/v1/auth/change-password",
		"/v1/auth/password/recovery/request", "/v1/auth/password/recovery/complete", "/v1/auth/me/alternate-number",
		"/v1/auth/phone/otp", "/v1/auth/phone/verify", "/v1/auth/phone/login/otp", "/v1/auth/phone/login/verify",
		"/v1/recipients/lookup", "/v1/transfers", "/v1/wallets/provision",
	} {
		operation, ok := document.Paths[path]["post"]
		if !ok {
			t.Errorf("missing POST %s", path)
			continue
		}
		for _, status := range []string{"429", "503"} {
			response, ok := operation.Responses[status]
			if !ok {
				t.Errorf("POST %s missing %s rate-limit response", path, status)
				continue
			}
			if got := response.Content["application/json"].Schema.Ref; got != "#/components/schemas/APIError" {
				t.Errorf("POST %s %s schema = %q, want APIError", path, status, got)
			}
		}
	}
}

func TestOpenAPIAdminOperationsDocumentTypedForbiddenResponses(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	var document struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Ref string `yaml:"$ref"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	for path, operations := range document.Paths {
		if !strings.HasPrefix(path, "/v1/admin/") {
			continue
		}
		for method, operation := range operations {
			forbidden, ok := operation.Responses["403"]
			if !ok {
				t.Errorf("%s %s must document permission-denied 403", method, path)
				continue
			}
			if got := forbidden.Content["application/json"].Schema.Ref; got != "#/components/schemas/APIError" {
				t.Errorf("%s %s 403 schema = %q, want APIError", method, path, got)
			}
		}
	}
}

func TestOpenAPICoreSDKOperationsHaveTypedSuccessResponses(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	var document struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Ref  string `yaml:"$ref"`
						Type string `yaml:"type"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	expected := []struct{ method, path, status, mediaType, schema string }{
		{"get", "/health/live", "200", "application/json", ""},
		{"get", "/health/ready", "200", "application/json", "#/components/schemas/HealthReadyResponse"},
		{"get", "/v1/paylinks", "200", "application/json", "#/components/schemas/PaylinkListResponse"},
		{"post", "/v1/paylinks", "201", "application/json", "#/components/schemas/Paylink"},
		{"get", "/pay/{id}", "200", "text/html", ""},
		{"get", "/v1/paylinks/{id}", "200", "application/json", "#/components/schemas/Paylink"},
		{"get", "/v1/paylinks/{id}/events", "200", "application/json", "#/components/schemas/PaylinkEventsResponse"},
		{"post", "/v1/paylinks/{id}/events/shared", "201", "application/json", "#/components/schemas/ShareRecordedResponse"},
		{"post", "/v1/paylinks/{id}/sandbox/pay", "200", "application/json", "#/components/schemas/Paylink"},
		{"post", "/v1/paylinks/{id}/cancel", "200", "application/json", "#/components/schemas/Paylink"},
		{"post", "/v1/purchases", "201", "application/json", "#/components/schemas/PurchaseResponse"},
		{"post", "/v1/purchases", "202", "application/json", "#/components/schemas/PurchaseResponse"},
		{"post", "/v1/merchant/application", "201", "application/json", "#/components/schemas/MerchantApplicationResponse"},
		{"get", "/v1/merchant/application", "200", "application/json", "#/components/schemas/MerchantApplicationResponse"},
		{"get", "/v1/merchant/points", "200", "application/json", "#/components/schemas/MerchantPointsResponse"},
		{"post", "/v1/merchant/points", "201", "application/json", "#/components/schemas/MerchantPointResponse"},
		{"patch", "/v1/merchant/points/{id}/status", "200", "application/json", "#/components/schemas/MerchantPointStatusResponse"},
		{"get", "/v1/partner/application", "200", "application/json", "#/components/schemas/PartnerApplicationResponse"},
		{"post", "/v1/auth/register", "201", "application/json", "#/components/schemas/RegistrationSessionResponse"},
		{"post", "/v1/auth/login", "200", "application/json", "#/components/schemas/AuthResult"},
		{"post", "/v1/auth/login", "202", "application/json", "#/components/schemas/AuthLoginAcceptedResponse"},
		{"post", "/v1/auth/refresh", "200", "application/json", "#/components/schemas/AuthResult"},
		{"get", "/v1/auth/sessions", "200", "application/json", "#/components/schemas/AuthSessionsResponse"},
		{"post", "/v1/auth/sessions/revoke-others", "200", "application/json", "#/components/schemas/RevokedSessionsResponse"},
		{"get", "/v1/auth/me", "200", "application/json", "#/components/schemas/AuthUserResponse"},
		{"patch", "/v1/auth/me", "200", "application/json", "#/components/schemas/AuthUserResponse"},
		{"post", "/v1/auth/me/alternate-number", "200", "application/json", "#/components/schemas/AuthUserResponse"},
		{"post", "/v1/auth/password/recovery/request", "202", "application/json", "#/components/schemas/RecoveryChallengeResponse"},
		{"post", "/v1/auth/password/recovery/complete", "200", "application/json", "#/components/schemas/PasswordResetResponse"},
		{"post", "/v1/auth/phone/otp", "202", "application/json", "#/components/schemas/PhoneOTPRequestResponse"},
		{"post", "/v1/auth/phone/verify", "200", "application/json", "#/components/schemas/PhoneVerifiedResponse"},
		{"post", "/v1/auth/phone/login/verify", "200", "application/json", "#/components/schemas/AuthResult"},
		{"get", "/v1/wallets", "200", "application/json", "#/components/schemas/WalletListResponse"},
		{"post", "/v1/wallets/provision", "201", "application/json", "#/components/schemas/WalletListResponse"},
		{"post", "/v1/recipients/lookup", "200", "application/json", "#/components/schemas/RecipientLookupResponse"},
		{"post", "/v1/transfers", "201", "application/json", "#/components/schemas/TransferResponse"},
		{"get", "/v1/transfers", "200", "application/json", "#/components/schemas/TransferListResponse"},
		{"get", "/v1/transfers/{id}", "200", "application/json", "#/components/schemas/TransferResponse"},
		{"post", "/v1/kyc/cases", "201", "application/json", "#/components/schemas/KYCCaseResponse"},
		{"get", "/v1/kyc/cases/current", "200", "application/json", "#/components/schemas/KYCCaseResponse"},
		{"get", "/v1/admin/kyc/cases", "200", "application/json", "#/components/schemas/KYCCaseListResponse"},
		{"get", "/v1/admin/kyc/cases/{id}", "200", "application/json", "#/components/schemas/KYCCaseResponse"},
	}
	for _, item := range expected {
		t.Run(strings.ToUpper(item.method)+" "+item.path+" "+item.status, func(t *testing.T) {
			operation, ok := document.Paths[item.path][item.method]
			if !ok {
				t.Fatal("operation missing from OpenAPI")
			}
			content, ok := operation.Responses[item.status].Content[item.mediaType]
			if !ok {
				t.Fatalf("missing %s response content", item.mediaType)
			}
			if item.schema != "" && content.Schema.Ref != item.schema {
				t.Fatalf("schema ref = %q, want %q", content.Schema.Ref, item.schema)
			}
			if item.path == "/pay/{id}" && content.Schema.Type != "string" {
				t.Fatalf("HTML response schema type = %q, want string", content.Schema.Type)
			}
		})
	}
}

func TestOpenAPIAdminPolicyAndSettlementResponsesAreTyped(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	var document struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Ref string `yaml:"$ref"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	expected := map[string]map[string]map[string]string{
		"/v1/admin/currency-policies":                                                                     {"get": {"200": "CurrencyPolicyListResponse"}, "post": {"201": "CurrencyPolicyResponse"}},
		"/v1/admin/currency-policies/{currency}/{version}/approve":                                        {"post": {"200": "CurrencyPolicyResponse"}},
		"/v1/admin/merchant-fee-policies":                                                                 {"get": {"200": "MerchantFeePolicyListResponse"}, "post": {"201": "MerchantFeePolicyResponse"}},
		"/v1/admin/merchant-fee-policies/{currency}/{version}/approve":                                    {"post": {"200": "MerchantFeePolicyResponse"}},
		"/v1/admin/transaction-limit-policies":                                                            {"get": {"200": "TransactionLimitPolicyListResponse"}, "post": {"201": "TransactionLimitPolicyResponse"}},
		"/v1/admin/transaction-limit-policies/{currency}/{actor_role}/{operation_type}/{version}/approve": {"post": {"200": "TransactionLimitPolicyResponse"}},
		"/v1/admin/merchant-settlements":                                                                  {"get": {"200": "MerchantSettlementListResponse"}, "post": {"201": "MerchantSettlementResponse"}},
		"/v1/admin/merchant-settlements/{id}":                                                             {"get": {"200": "MerchantSettlementDetailResponse"}},
		"/v1/admin/merchant-settlements/{id}/approve":                                                     {"post": {"200": "MerchantSettlementResponse"}},
		"/v1/admin/merchant-settlements/{id}/cancel":                                                      {"post": {"200": "MerchantSettlementResponse"}},
		"/v1/admin/merchant-settlements/{id}/reconciliations/{runID}":                                     {"get": {"200": "MerchantSettlementReconciliationResult"}},
		"/v1/admin/merchant-beneficiaries":                                                                {"get": {"200": "MerchantBeneficiaryListResponse"}, "post": {"201": "MerchantBeneficiaryResponse"}},
		"/v1/admin/merchant-beneficiaries/{id}":                                                           {"get": {"200": "MerchantBeneficiaryResponse"}},
		"/v1/admin/merchant-beneficiaries/{id}/events":                                                    {"get": {"200": "MerchantBeneficiaryEventsResponse"}},
		"/v1/admin/merchant-beneficiaries/{id}/verify":                                                    {"post": {"200": "MerchantBeneficiaryResponse"}},
		"/v1/admin/merchant-beneficiaries/{id}/disable":                                                   {"post": {"200": "MerchantBeneficiaryResponse"}},
		"/v1/admin/merchant-payouts":                                                                      {"get": {"200": "MerchantPayoutListResponse"}, "post": {"201": "MerchantPayoutResult"}},
		"/v1/admin/merchant-payouts/{id}":                                                                 {"get": {"200": "MerchantPayoutResult"}},
		"/v1/admin/merchant-payouts/{id}/approve":                                                         {"post": {"200": "MerchantPayoutResult"}},
	}
	for path, methods := range expected {
		for method, statuses := range methods {
			for status, schema := range statuses {
				operation, ok := document.Paths[path][method]
				if !ok {
					t.Errorf("missing %s %s", method, path)
					continue
				}
				content, ok := operation.Responses[status].Content["application/json"]
				if !ok {
					t.Errorf("%s %s %s missing JSON response", method, path, status)
					continue
				}
				want := "#/components/schemas/" + schema
				if content.Schema.Ref != want {
					t.Errorf("%s %s %s schema = %q, want %q", method, path, status, content.Schema.Ref, want)
				}
			}
		}
	}
}

func TestOpenAPIAdminDirectoryAndStatementResponsesAreTyped(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	var document struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Ref string `yaml:"$ref"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	expected := map[string]map[string]map[string]string{
		"/v1/admin/merchant-applications":             {"get": {"200": "MerchantApplicationsResponse"}},
		"/v1/admin/merchant-applications/{id}/review": {"post": {"200": "MerchantApplicationReviewResponse"}},
		"/v1/admin/wallets":                           {"get": {"200": "AdminWalletListResponse"}},
		"/v1/admin/customers":                         {"get": {"200": "AdminCustomerListResponse"}},
		"/v1/admin/customers/{id}":                    {"get": {"200": "AdminCustomerDetailResponse"}},
		"/v1/admin/staff":                             {"get": {"200": "AdminStaffListResponse"}},
		"/v1/admin/staff/invitations":                 {"get": {"200": "AdminStaffInvitationListResponse"}, "post": {"201": "AdminStaffInvitationCreatedResponse"}},
		"/v1/admin/staff/{id}/role":                   {"patch": {"200": "AdminStaffRoleChangedResponse"}},
		"/v1/admin/staff/{id}/status":                 {"patch": {"200": "AdminStaffStatusChangedResponse"}},
		"/v1/auth/accept-invitation":                  {"post": {"201": "AdminStaffAcceptedResponse"}},
		"/v1/admin/roles":                             {"get": {"200": "AdminRolesResponse"}},
		"/v1/admin/roles/{role}/permissions":          {"post": {"200": "AdminRolePermissionChangedResponse"}},
		"/v1/admin/permissions":                       {"get": {"200": "AdminPermissionsResponse"}},
		"/v1/admin/audit-events":                      {"get": {"200": "AdminAuditEventsResponse"}},
		"/v1/admin/synthetic-fundings":                {"post": {"201": "SyntheticFundingResponse"}},
		"/v1/admin/transfers":                         {"get": {"200": "AdminTransferListResponse"}},
		"/v1/wallets/balances":                        {"get": {"200": "WalletBalancesResponse"}},
		"/v1/wallets/{id}/statement":                  {"get": {"200": "WalletStatementResponse"}},
		"/v1/admin/wallets/{id}/statement":            {"get": {"200": "WalletStatementResponse"}},
	}
	for path, methods := range expected {
		for method, statuses := range methods {
			for status, schema := range statuses {
				operation, ok := document.Paths[path][method]
				if !ok {
					t.Errorf("missing %s %s", method, path)
					continue
				}
				content, ok := operation.Responses[status].Content["application/json"]
				if !ok {
					t.Errorf("%s %s %s missing JSON response", method, path, status)
					continue
				}
				if got, want := content.Schema.Ref, "#/components/schemas/"+schema; got != want {
					t.Errorf("%s %s %s schema = %q, want %q", method, path, status, got, want)
				}
			}
		}
	}
}

func TestOpenAPIReconciliationResponsesMatchActualHandlerShapes(t *testing.T) {
	response := httptest.NewRecorder()
	NewHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	var document struct {
		Paths map[string]map[string]struct {
			RequestBody *struct{} `yaml:"requestBody"`
			Parameters  []struct {
				Name     string `yaml:"name"`
				Required bool   `yaml:"required"`
			} `yaml:"parameters"`
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Ref  string `yaml:"$ref"`
						Type string `yaml:"type"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	expected := map[string]map[string]map[string]string{
		"/v1/admin/transfers/reconciliation":                              {"get": {"200": "TransferReconciliationListResponse"}},
		"/v1/admin/transfers/reconciliation/{id}":                         {"post": {"200": "ReconciliationItemResult"}},
		"/v1/admin/purchases/reconciliation":                              {"get": {"200": "TransferReconciliationListResponse"}},
		"/v1/admin/purchases/reconciliation/{id}":                         {"post": {"200": "ReconciliationItemResult"}},
		"/v1/admin/purchase-refunds/reconciliation":                       {"get": {"200": "TransferReconciliationListResponse"}},
		"/v1/admin/purchase-refunds/reconciliation/{id}":                  {"post": {"200": "ReconciliationItemResult"}},
		"/v1/admin/reconciliation/preview":                                {"get": {"200": "ReconciliationPreview"}},
		"/v1/admin/reconciliation/runs":                                   {"get": {"200": "ReconciliationRunsResponse"}, "post": {"201": "SavedReconciliationRun"}},
		"/v1/admin/reconciliation/alerts":                                 {"get": {"200": "ReconciliationAlertsResponse"}},
		"/v1/admin/reconciliation/alerts/policies":                        {"get": {"200": "ReconciliationAlertPoliciesResponse"}},
		"/v1/admin/reconciliation/alerts/{id}/acknowledge":                {"post": {"200": "ReconciliationAlert"}},
		"/v1/admin/reconciliation/reports/daily":                          {"get": {"200": "ReconciliationDailyReport"}},
		"/v1/admin/reconciliation/reports/compare":                        {"get": {"200": "ReconciliationRunComparison"}},
		"/v1/admin/reconciliation/schedule/runs":                          {"get": {"200": "ReconciliationScheduleRunsResponse"}},
		"/v1/admin/reconciliation/notifications/recipients":               {"get": {"200": "NotificationRecipientsResponse"}, "post": {"201": "NotificationRecipient"}},
		"/v1/admin/reconciliation/notifications/deliveries":               {"get": {"200": "NotificationDeliveriesResponse"}},
		"/v1/admin/reconciliation/notifications/deliveries/stats":         {"get": {"200": "NotificationDeliveryStats"}},
		"/v1/admin/reconciliation/notifications/deliveries/{id}/attempts": {"get": {"200": "NotificationAttemptsResponse"}},
		"/v1/admin/kyc/cases/{id}/review":                                 {"post": {"200": "KYCCaseResponse"}},
		"/v1/admin/kyc/cases/{id}/approve":                                {"post": {"200": "KYCCaseResponse"}},
	}
	for path, methods := range expected {
		for method, statuses := range methods {
			for status, schema := range statuses {
				operation, ok := document.Paths[path][method]
				if !ok {
					t.Errorf("missing %s %s", method, path)
					continue
				}
				content, ok := operation.Responses[status].Content["application/json"]
				if !ok {
					t.Errorf("%s %s %s missing JSON content", method, path, status)
					continue
				}
				if got, want := content.Schema.Ref, "#/components/schemas/"+schema; got != want {
					t.Errorf("%s %s %s schema = %q, want %q", method, path, status, got, want)
				}
			}
		}
	}
	preview := document.Paths["/v1/admin/reconciliation/preview"]["get"].Responses["200"].Content
	daily := document.Paths["/v1/admin/reconciliation/reports/daily"]["get"].Responses["200"].Content
	if _, ok := preview["text/csv"]; !ok {
		t.Error("reconciliation preview must document its CSV representation")
	}
	if _, ok := daily["text/csv"]; !ok {
		t.Error("daily reconciliation report must document its CSV representation")
	}
	if document.Paths["/v1/admin/reconciliation/runs"]["post"].RequestBody != nil {
		t.Error("reconciliation run creation does not consume a request body")
	}
	for _, path := range []string{"/v1/admin/reconciliation/notifications/recipients/{id}/disable", "/v1/admin/reconciliation/notifications/recipients/{id}/enable"} {
		if _, ok := document.Paths[path]["post"].Responses["204"]; !ok {
			t.Errorf("%s must document the actual 204 no-content response", path)
		}
	}
	if _, ok := document.Paths["/v1/admin/reconciliation/notifications/deliveries/{id}/retry"]["post"].Responses["202"]; !ok {
		t.Error("delivery retry must document its 202 accepted response")
	}
}
