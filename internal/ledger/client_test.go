package ledger

import (
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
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
		if body["skip_queue"] == true {
			t.Fatal("wallet transfer must remain queued for asynchronous processing")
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
