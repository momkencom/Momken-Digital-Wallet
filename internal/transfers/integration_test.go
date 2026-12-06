package transfers

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
)

func TestTransferServiceIntegratesWithBlnkInflightHTTPFlow(t *testing.T) {
	createCalls, commitCalls := 0, 0
	createReference := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/transactions":
			createCalls++
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["inflight"] != true || body["skip_queue"] != true || body["allow_overdraft"] == true {
				t.Fatalf("create must hold funds synchronously without overdraft: %#v", body)
			}
			if body["inflight_expiry_date"] == nil {
				t.Fatal("inflight hold must have a bounded expiry")
			}
			createReference, _ = body["reference"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{"transaction_id": "txn_hold_1", "reference": createReference, "status": "INFLIGHT"})
		case r.Method == http.MethodPut && r.URL.Path == "/transactions/inflight/txn_hold_1":
			commitCalls++
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["status"] != "commit" || body["skip_queue"] != true || body["reference"] != createReference+"_commit" {
				t.Fatalf("unexpected inflight commit request: %#v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"transaction_id": "txn_applied_1", "reference": createReference + "_commit", "status": "APPLIED"})
		default:
			t.Fatalf("unexpected Blnk request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	blnk, err := ledger.NewClient(baseURL, "dedicated-transfer-test-key")
	if err != nil {
		t.Fatal(err)
	}

	store := &fakeStore{}
	service := NewService(store, blnk, fakeAuthorizer{source: "bln_source", destination: "bln_destination"}, testPolicy())
	got, err := service.Transfer(context.Background(), Request{
		ActorID: "customer-1", IdempotencyKey: "integration-1", SourceWalletID: "wallet-source",
		DestinationWalletID: "wallet-destination", Amount: big.NewInt(1250), Currency: "YER",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusApplied || got.BlnkTransactionID != "txn_applied_1" {
		t.Fatalf("unexpected settled transfer: %+v", got)
	}
	if createCalls != 1 || commitCalls != 1 || store.transfer.Status != StatusApplied {
		t.Fatalf("expected one hold and one commit; create=%d commit=%d persisted=%s", createCalls, commitCalls, store.transfer.Status)
	}
}
