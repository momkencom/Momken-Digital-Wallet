package ledger

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestCreateTransactionUsesScopedKeyAndExactMinorUnits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/transactions" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("X-Blnk-Key"); got != "scoped-test-key" {
			t.Fatalf("unexpected API key header: %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["precise_amount"] != float64(12345) {
			t.Fatalf("precise_amount must preserve minor units, got %#v", body["precise_amount"])
		}
		if body["reference"] != "wallet-transfer-001" {
			t.Fatalf("missing idempotency reference: %#v", body["reference"])
		}
		if body["allow_overdraft"] == true {
			t.Fatal("wallet transfer must not enable overdraft")
		}
		if body["skip_queue"] != true || body["inflight"] != true {
			t.Fatal("wallet transfer must synchronously create an inflight funds hold")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"transaction_id\":\"txn_test_001\",\"reference\":\"wallet-transfer-001\",\"status\":\"QUEUED\",\"precise_amount\":12345,\"precision\":100,\"currency\":\"USD\"}"))
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(parsed, "scoped-test-key")
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.CreateTransaction(TransactionRequest{
		PreciseAmount: big.NewInt(12345), Precision: 100, Currency: "USD",
		Reference: "wallet-transfer-001", Source: "bln_source", Destination: "bln_destination",
	})
	if err != nil {
		t.Fatalf("CreateTransaction returned error: %v", err)
	}
	if got.TransactionID != "txn_test_001" || got.Reference != "wallet-transfer-001" {
		t.Fatalf("unexpected transaction response: %+v", got)
	}
}

func TestCreateTransactionRejectsInvalidInputBeforeNetwork(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(parsed, "scoped-test-key")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.CreateTransaction(TransactionRequest{Precision: 100, Currency: "USD", Reference: "ref", Source: "a", Destination: "b"})
	if err == nil {
		t.Fatal("expected zero amount to be rejected")
	}
}

func TestReadsUseScopedKeyAndDocumentedEndpoints(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Blnk-Key") != "scoped-test-key" {
			t.Fatalf("missing scoped API key")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/transactions/reference/ref-lookup-001":
			_, _ = w.Write([]byte("{\"transaction_id\":\"txn_lookup_001\",\"reference\":\"ref-lookup-001\",\"status\":\"APPLIED\"}"))
		case "/balances/bln_test_balance":
			_, _ = w.Write([]byte("{\"balance_id\":\"bln_test_balance\",\"balance\":12345,\"precision\":100,\"currency\":\"USD\"}"))
		default:
			t.Fatalf("unexpected Blnk endpoint: %s", r.URL.Path)
		}
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(parsed, "scoped-test-key")
	if err != nil {
		t.Fatal(err)
	}

	transaction, err := client.GetTransactionByReference("ref-lookup-001")
	if err != nil {
		t.Fatalf("GetTransactionByReference returned error: %v", err)
	}
	if transaction.TransactionID != "txn_lookup_001" {
		t.Fatalf("unexpected transaction: %+v", transaction)
	}

	balance, err := client.GetBalance("bln_test_balance", true)
	if err != nil {
		t.Fatalf("GetBalance returned error: %v", err)
	}
	if balance.BalanceID != "bln_test_balance" || balance.Balance.Cmp(big.NewInt(12345)) != 0 {
		t.Fatalf("unexpected balance: %+v", balance)
	}
}

func TestCreateTransactionRejectsMalformedCurrencyAndBalanceIDs(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(parsed, "scoped-test-key")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		input TransactionRequest
	}{
		{name: "currency with surrounding whitespace", input: TransactionRequest{PreciseAmount: big.NewInt(10), Precision: 1, Currency: " USD", Reference: "ref-1", Source: "source", Destination: "destination"}},
		{name: "source with surrounding whitespace", input: TransactionRequest{PreciseAmount: big.NewInt(10), Precision: 1, Currency: "USD", Reference: "ref-2", Source: " source", Destination: "destination"}},
		{name: "same source and destination", input: TransactionRequest{PreciseAmount: big.NewInt(10), Precision: 1, Currency: "USD", Reference: "ref-3", Source: "same", Destination: "same"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := client.CreateTransaction(testCase.input); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("expected validation error before network call, got %v", err)
			}
		})
	}
}

func TestCreateIdentityUsesProvisioningKeyAndStableApplicationReference(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/identities" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-Blnk-Key") != "provisioning-test-key" {
			t.Fatal("missing provisioning key")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["identity_type"] != "individual" || body["email_address"] != "customer@example.com" || body["category"] != "customer" {
			t.Fatalf("unexpected identity payload: %#v", body)
		}
		metadata, ok := body["meta_data"].(map[string]any)
		if !ok || metadata["momken_user_id"] != "user-123" {
			t.Fatalf("identity must carry stable internal user reference: %#v", body["meta_data"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"identity_id":"idt_00000000-0000-4000-8000-000000000001","identity_type":"individual","email_address":"customer@example.com","category":"customer"}`))
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(parsed, "provisioning-test-key")
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.CreateIdentity("user-123", "customer@example.com")
	if err != nil {
		t.Fatalf("CreateIdentity returned error: %v", err)
	}
	if got != "idt_00000000-0000-4000-8000-000000000001" {
		t.Fatalf("unexpected identity: %q", got)
	}
}

func TestCreateBalanceLinksIdentityAndUsesConfiguredLedger(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/balances" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-Blnk-Key") != "provisioning-test-key" {
			t.Fatal("missing provisioning key")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["ledger_id"] != "ldg_customer_wallets" || body["identity_id"] != "idt_00000000-0000-4000-8000-000000000001" || body["currency"] != "YER" {
			t.Fatalf("unexpected balance payload: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"balance_id":"bln_00000000-0000-4000-8000-000000000002","ledger_id":"ldg_customer_wallets","identity_id":"idt_00000000-0000-4000-8000-000000000001","currency":"YER","balance":0}`))
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(parsed, "provisioning-test-key")
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.CreateBalance("ldg_customer_wallets", "idt_00000000-0000-4000-8000-000000000001", "YER")
	if err != nil {
		t.Fatalf("CreateBalance returned error: %v", err)
	}
	if got != "bln_00000000-0000-4000-8000-000000000002" {
		t.Fatalf("unexpected balance ID: %q", got)
	}
}

func TestCreateBalanceRejectsNonZeroOpeningBalance(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"balance_id":"bln_unexpected","ledger_id":"ldg_customer_wallets","identity_id":"idt_00000000-0000-4000-8000-000000000001","currency":"YER","balance":100}`))
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(parsed, "provisioning-test-key")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CreateBalance("ldg_customer_wallets", "idt_00000000-0000-4000-8000-000000000001", "YER"); err == nil {
		t.Fatal("non-zero opening balance must never be accepted as a newly provisioned wallet")
	}
}

func TestCommitInflightUsesStableReferenceAndSynchronousSettlement(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/transactions/inflight/txn_hold_1" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["status"] != "commit" || body["skip_queue"] != true || body["reference"] != "wallet_ref_commit" {
			t.Fatalf("unexpected commit body: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"transaction_id":"txn_commit_1","reference":"wallet_ref_commit","status":"APPLIED"}`))
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(parsed, "scoped-test-key")
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.CommitInflight("txn_hold_1", "wallet_ref_commit")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "APPLIED" {
		t.Fatalf("expected APPLIED, got %s", got.Status)
	}
}

func TestListTransactionsForBalanceUsesAppliedSourceAndDestinationFilters(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != http.MethodPost || r.URL.Path != "/transactions/filter" {
			t.Fatalf("unexpected Blnk request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-Blnk-Key") != "statement-read-test-key" {
			t.Fatal("statement feed must use its dedicated scoped read key")
		}
		var body struct {
			LogicalOperator string `json:"logical_operator"`
			Filters         []struct {
				Field    string `json:"field"`
				Operator string `json:"operator"`
				Value    string `json:"value"`
			} `json:"filters"`
			Limit        int    `json:"limit"`
			Offset       int    `json:"offset"`
			SortBy       string `json:"sort_by"`
			SortOrder    string `json:"sort_order"`
			IncludeCount bool   `json:"include_count"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.LogicalOperator != "and" || len(body.Filters) != 4 ||
			body.Filters[0].Value != "bln_wallet_1" || body.Filters[1].Field != "status" || body.Filters[1].Value != "APPLIED" ||
			body.Filters[2].Field != "created_at" || body.Filters[2].Operator != "gte" || body.Filters[2].Value != "2026-12-01T00:00:00Z" || body.Filters[3].Field != "created_at" || body.Filters[3].Operator != "lte" || body.Filters[3].Value != "2026-12-31T23:59:59Z" {
			t.Fatalf("each direction must be AND-filtered to applied wallet transactions: %#v", body)
		}
		if body.Limit != 50 || body.Offset != 0 || body.SortBy != "created_at" || body.SortOrder != "desc" || !body.IncludeCount {
			t.Fatalf("unexpected bounded pagination request: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		if body.Filters[0].Field == "source" {
			_, _ = w.Write([]byte("{\"data\":[{\"transaction_id\":\"txn_private_1\",\"parent_transaction\":\"txn_parent_1\",\"reference\":\"wallet_ref_debit\",\"precise_amount\":12345678901234567890,\"precision\":100,\"currency\":\"YER\",\"source\":\"bln_wallet_1\",\"destination\":\"bln_other\",\"status\":\"APPLIED\",\"description\":\"Wallet debit\",\"created_at\":\"2026-12-10T04:00:00Z\"}],\"total_count\":1}"))
			return
		}
		if body.Filters[0].Field == "destination" {
			_, _ = w.Write([]byte("{\"data\":[{\"transaction_id\":\"txn_private_2\",\"reference\":\"wallet_ref_credit_commit\",\"precise_amount\":900,\"precision\":100,\"currency\":\"YER\",\"source\":\"bln_other\",\"destination\":\"bln_wallet_1\",\"status\":\"APPLIED\",\"description\":\"Wallet credit\",\"created_at\":\"2026-12-10T05:00:00Z\"}],\"total_count\":1}"))
			return
		}
		t.Fatalf("unexpected filter field %q", body.Filters[0].Field)
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(baseURL, "statement-read-test-key")
	if err != nil {
		t.Fatal(err)
	}
	got, total, err := client.ListTransactionsForBalance("bln_wallet_1", 25, 0, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || total != 2 || len(got) != 2 {
		t.Fatalf("expected two directional filters and two returned records: requests=%d total=%d rows=%#v", requests, total, got)
	}
	if got[0].Reference != "wallet_ref_credit" || got[1].Reference != "wallet_ref_debit" {
		t.Fatalf("merged wallet page must be sorted newest first: %#v", got)
	}
	if got[1].PreciseAmount != "12345678901234567890" || got[1].Source != "bln_wallet_1" || got[1].Status != "APPLIED" || got[1].ParentTransactionID != "txn_parent_1" {
		t.Fatalf("precise amount or transaction fields were not preserved: %#v", got[1])
	}
}

func TestListTransactionsForBalanceRejectsInvalidBoundsBeforeNetwork(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(baseURL, "statement-read-test-key")
	if err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		balanceID string
		limit     int
		offset    int
	}{
		{"", 20, 0},
		{"bln_wallet", 0, 0},
		{"bln_wallet", 101, 0},
		{"bln_wallet", 20, -1},
		{"bln_wallet", 20, 1001},
		{" bln_wallet", 20, 0},
	} {
		if _, _, err := client.ListTransactionsForBalance(testCase.balanceID, testCase.limit, testCase.offset, time.Time{}, time.Time{}); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("expected invalid request for %#v, got %v", testCase, err)
		}
	}
}

func TestListTransactionsForBalancePaginatesBothDirectionsWithinBound(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var body struct {
			Filters []struct {
				Field string `json:"field"`
				Value string `json:"value"`
			} `json:"filters"`
			Limit  int `json:"limit"`
			Offset int `json:"offset"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Limit < 1 || body.Limit > 100 || (body.Offset != 0 && body.Offset != 100) {
			t.Fatalf("unbounded Blnk page request: %#v", body)
		}
		if len(body.Filters) < 2 || (body.Filters[0].Field != "source" && body.Filters[0].Field != "destination") {
			t.Fatalf("unexpected wallet direction filter: %#v", body.Filters)
		}
		direction := body.Filters[0].Field
		rows := make([]map[string]any, body.Limit)
		for i := range rows {
			index := body.Offset + i
			created := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC).Add(-time.Duration(index) * time.Second)
			source, destination := "bln_peer", "bln_wallet_1"
			if direction == "source" {
				source, destination = "bln_wallet_1", "bln_peer"
			}
			rows[i] = map[string]any{
				"transaction_id": fmt.Sprintf("internal-%s-%d", direction, index),
				"reference":      fmt.Sprintf("%s-%03d", direction, index),
				"precise_amount": int64(index + 1), "precision": 100, "currency": "YER",
				"source": source, "destination": destination, "status": "APPLIED",
				"created_at": created.Format(time.RFC3339Nano),
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"data": rows, "total_count": 200}); err != nil {
			t.Fatal(err)
		}
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(baseURL, "statement-read-test-key")
	if err != nil {
		t.Fatal(err)
	}
	got, total, err := client.ListTransactionsForBalance("bln_wallet_1", 10, 150, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if requests != 4 || total != 400 || len(got) != 10 {
		t.Fatalf("expected four bounded directional page reads and ten merged rows: requests=%d total=%d rows=%d", requests, total, len(got))
	}
}

func TestListTransactionsForBalanceDoesNotFollowRedirects(t *testing.T) {
	targetCalls := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetCalls++
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/collect", http.StatusFound)
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(baseURL, "statement-read-test-key")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.ListTransactionsForBalance("bln_wallet_1", 10, 0, time.Time{}, time.Time{}); err == nil {
		t.Fatal("statement client must reject redirects rather than forwarding its scoped API key")
	}
	if targetCalls != 0 {
		t.Fatalf("statement API key was forwarded to redirect target %d times", targetCalls)
	}
}

func TestGetTransactionByReferenceReturnsTypedNotFound(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(baseURL, "scoped-test-key")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.GetTransactionByReference("settlement-source-ref"); !errors.Is(err, ErrTransactionNotFound) {
		t.Fatalf("Blnk 404 must be distinguishable from provider failure: %v", err)
	}
}

func TestNewClientRejectsCredentialsAndQueryInBaseURL(t *testing.T) {
	for _, raw := range []string{
		"https://user:password@blnk.example.test",
		"https://blnk.example.test?api_key=secret",
		"https://blnk.example.test#fragment",
	} {
		baseURL, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := NewClient(baseURL, "scoped-test-key"); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("expected unsafe Blnk base URL to be rejected (%s), got %v", raw, err)
		}
	}
}

func TestListTransactionsForBalanceFailsClosedWithoutPreciseAmount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"data\":[{\"reference\":\"wallet_ref\",\"amount\":12.34,\"precision\":100,\"currency\":\"YER\",\"source\":\"bln_wallet_1\",\"destination\":\"bln_peer\",\"status\":\"APPLIED\",\"created_at\":\"2026-12-10T04:00:00Z\"}],\"total_count\":1}"))
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(baseURL, "statement-read-test-key")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.ListTransactionsForBalance("bln_wallet_1", 10, 0, time.Time{}, time.Time{}); err == nil {
		t.Fatal("statement must reject floating-point-only transaction amounts")
	}
}

func TestCreateTransactionSupportsExactMultiDestinationFeeSplit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/transactions" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Source        string  `json:"source"`
			Destination   string  `json:"destination"`
			PreciseAmount float64 `json:"precise_amount"`
			Destinations  []struct {
				Identifier          string `json:"identifier"`
				PreciseDistribution string `json:"precise_distribution"`
			} `json:"destinations"`
			Inflight bool `json:"inflight"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Source != "bln-customer" || body.Destination != "" || body.PreciseAmount != 10000 ||
			len(body.Destinations) != 2 || body.Destinations[0].Identifier != "bln-merchant" ||
			body.Destinations[0].PreciseDistribution != "9733" ||
			body.Destinations[1].Identifier != "bln-fees" ||
			body.Destinations[1].PreciseDistribution != "267" || !body.Inflight {
			t.Fatalf("unexpected exact split transaction body: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"transaction_id\":\"txn_split\",\"reference\":\"purchase-split\",\"status\":\"INFLIGHT\"}"))
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(parsed, "scoped-test-key")
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.CreateTransaction(TransactionRequest{
		PreciseAmount: big.NewInt(10000), Precision: 100, Currency: "YER",
		Reference: "purchase-split", Source: "bln-customer",
		Destinations: []DestinationLeg{
			{BalanceID: "bln-merchant", PreciseAmount: big.NewInt(9733)},
			{BalanceID: "bln-fees", PreciseAmount: big.NewInt(267)},
		},
	})
	if err != nil || got == nil || got.TransactionID != "txn_split" {
		t.Fatalf("expected exact split transaction: %+v err=%v", got, err)
	}
}

func TestCreateTransactionRejectsUnbalancedOrDuplicateSplitBeforeNetwork(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(parsed, "scoped-test-key")
	if err != nil {
		t.Fatal(err)
	}
	tests := []TransactionRequest{
		{PreciseAmount: big.NewInt(10000), Precision: 100, Currency: "YER", Reference: "split-a", Source: "source",
			Destinations: []DestinationLeg{{BalanceID: "merchant", PreciseAmount: big.NewInt(9000)}, {BalanceID: "fees", PreciseAmount: big.NewInt(999)}}},
		{PreciseAmount: big.NewInt(10000), Precision: 100, Currency: "YER", Reference: "split-b", Source: "source",
			Destinations: []DestinationLeg{{BalanceID: "merchant", PreciseAmount: big.NewInt(9000)}, {BalanceID: "merchant", PreciseAmount: big.NewInt(1000)}}},
		{PreciseAmount: big.NewInt(10000), Precision: 100, Currency: "YER", Reference: "split-c", Source: "source", Destination: "merchant",
			Destinations: []DestinationLeg{{BalanceID: "fees", PreciseAmount: big.NewInt(10000)}}},
	}
	for _, input := range tests {
		if _, err := client.CreateTransaction(input); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("invalid split request reached Blnk: %+v err=%v", input, err)
		}
	}
}

func TestCreateTransactionSplitUsesAtomicExactDestinationLegs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Atomic       bool   `json:"atomic"`
			Destination  string `json:"destination"`
			Destinations []struct {
				Identifier          string `json:"identifier"`
				PreciseDistribution string `json:"precise_distribution"`
			} `json:"destinations"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !body.Atomic || body.Destination != "" || len(body.Destinations) != 2 ||
			body.Destinations[0].Identifier != "bln-merchant" || body.Destinations[0].PreciseDistribution != "9733" ||
			body.Destinations[1].Identifier != "bln-fees" || body.Destinations[1].PreciseDistribution != "267" {
			t.Fatalf("split posting must be atomic and preserve exact destination legs: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"transaction_id":"txn_split_1","reference":"purchase_split_1","status":"INFLIGHT"}`))
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(baseURL, "scoped-test-key")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.CreateTransaction(TransactionRequest{
		PreciseAmount: big.NewInt(10000), Precision: 100, Currency: "YER",
		Reference: "purchase_split_1", Source: "bln-customer",
		Destinations: []DestinationLeg{
			{BalanceID: "bln-merchant", PreciseAmount: big.NewInt(9733)},
			{BalanceID: "bln-fees", PreciseAmount: big.NewInt(267)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCreateTransactionMultiSourceRefundUsesAtomicExactSourceLegs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Atomic      bool   `json:"atomic"`
			Source      string `json:"source"`
			Destination string `json:"destination"`
			Sources     []struct {
				Identifier          string `json:"identifier"`
				PreciseDistribution string `json:"precise_distribution"`
			} `json:"sources"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !body.Atomic || body.Source != "" || body.Destination != "bln-customer" || len(body.Sources) != 2 ||
			body.Sources[0].Identifier != "bln-merchant" || body.Sources[0].PreciseDistribution != "5840" ||
			body.Sources[1].Identifier != "bln-fees" || body.Sources[1].PreciseDistribution != "160" {
			t.Fatalf("refund split must atomically source merchant net and platform fee: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"transaction_id":"txn_refund_split_1","reference":"refund_split_1","status":"INFLIGHT"}`))
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(baseURL, "scoped-test-key")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.CreateTransaction(TransactionRequest{
		PreciseAmount: big.NewInt(6000), Precision: 100, Currency: "YER",
		Reference: "refund_split_1", Destination: "bln-customer",
		Sources: []SourceLeg{
			{BalanceID: "bln-merchant", PreciseAmount: big.NewInt(5840)},
			{BalanceID: "bln-fees", PreciseAmount: big.NewInt(160)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestListTransactionsForBalanceAggregatesAtomicSplitLegsBeforePagination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Filters []struct {
				Field string `json:"field"`
			} `json:"filters"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		if body.Filters[0].Field == "source" {
			_, _ = w.Write([]byte(`{"data":[
				{"transaction_id":"leg-1","parent_transaction":"txn-root","reference":"purchase_1","precise_amount":9733,"precision":100,"currency":"YER","source":"bln-customer","destination":"bln-merchant","status":"APPLIED","created_at":"2026-12-10T12:00:00Z"},
				{"transaction_id":"leg-2","parent_transaction":"txn-root","reference":"purchase_2","precise_amount":267,"precision":100,"currency":"YER","source":"bln-customer","destination":"bln-fees","status":"APPLIED","created_at":"2026-12-10T12:00:00Z"}
			],"total_count":2}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[],"total_count":0}`))
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(baseURL, "statement-read-test-key")
	if err != nil {
		t.Fatal(err)
	}
	got, total, err := client.ListTransactionsForBalance("bln-customer", 10, 0, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(got) != 1 || got[0].PreciseAmount != "10000" ||
		got[0].ParentTransactionID != "txn-root" || got[0].Source != "bln-customer" || got[0].Destination != "" {
		t.Fatalf("split legs must become one exact gross wallet movement: total=%d rows=%#v", total, got)
	}
}

func TestCreateIdentityForPhoneDoesNotInventEmail(t *testing.T) {
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if r.Method!=http.MethodPost || r.URL.Path!="/identities" {t.Fatalf("unexpected request: %s %s",r.Method,r.URL.Path)}
		if r.Header.Get("X-Blnk-Key")!="provisioning-test-key" {t.Fatal("missing provisioning key")}
		var body map[string]any
		if err:=json.NewDecoder(r.Body).Decode(&body);err!=nil {t.Fatal(err)}
		if body["identity_type"]!="individual" || body["phone_number"]!="+967777454765" || body["category"]!="customer" {
			t.Fatalf("unexpected phone identity payload: %#v",body)
		}
		if _,exists:=body["email_address"];exists {t.Fatalf("phone-only identity must omit email, got %#v",body)}
		metadata,ok:=body["meta_data"].(map[string]any)
		if !ok || metadata["momken_user_id"]!="phone-user-1" {t.Fatalf("missing stable app reference: %#v",body["meta_data"])}
		w.Header().Set("Content-Type","application/json")
		_,_=w.Write([]byte("{\"identity_id\":\"idt_00000000-0000-4000-8000-000000000003\",\"identity_type\":\"individual\",\"phone_number\":\"+967777454765\"}"))
	}))
	defer server.Close()
	parsed,err:=url.Parse(server.URL);if err!=nil {t.Fatal(err)}
	client,err:=NewClient(parsed,"provisioning-test-key");if err!=nil {t.Fatal(err)}
	got,err:=client.CreateIdentityForPhone("phone-user-1","+967777454765")
	if err!=nil {t.Fatalf("phone-only identity creation failed: %v",err)}
	if got!="idt_00000000-0000-4000-8000-000000000003" {t.Fatalf("unexpected identity ID: %q",got)}
	if _,err:=client.CreateIdentityForPhone("phone-user-1","967777454765");!errors.Is(err,ErrInvalidRequest) {t.Fatalf("non-E.164 phone must fail before request: %v",err)}
}
