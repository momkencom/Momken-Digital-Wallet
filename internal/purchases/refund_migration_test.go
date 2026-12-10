package purchases

import (
	"os"
	"strings"
	"testing"
)

func TestPurchaseRefundMigrationHasOneCompleteImmutableSchema(t *testing.T) {
	sql, err := os.ReadFile("../../migrations/0035_merchant_purchase_refunds.sql")
	if err != nil {
		t.Fatal(err)
	}
	migration := string(sql)
	if got := strings.Count(migration, "CREATE TABLE IF NOT EXISTS wallet_purchase_refunds"); got != 1 {
		t.Fatalf("migration must define the refund table exactly once, got %d", got)
	}
	for _, required := range []string{
		"reference TEXT NOT NULL UNIQUE CHECK (reference ~ '^purchase_refund_[0-9a-f]{32}$')",
		"FOREIGN KEY(currency,currency_policy_version) REFERENCES wallet_currency_policies(currency,version)",
		"CREATE OR REPLACE FUNCTION prevent_wallet_purchase_refund_financial_mutation()",
		"CREATE TRIGGER wallet_purchase_refunds_immutable_trigger",
		"BEFORE UPDATE OR DELETE ON wallet_purchase_refunds",
		"NEW.precise_amount IS DISTINCT FROM OLD.precise_amount",
		"OLD.status = 'initiating' AND NEW.status IN ('pending','unknown','applied','rejected')",
	} {
		if !strings.Contains(migration, required) {
			t.Errorf("migration is missing complete schema invariant %q", required)
		}
	}
	if strings.Contains(migration, "\n),\n") {
		t.Fatal("migration contains a detached duplicate table fragment")
	}
}
