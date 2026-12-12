package events

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// This integration test is opt-in. It uses a temporary table on one acquired
// connection so the test never touches the application's durable outbox table.
func TestAppendSharesCallerTransaction(t *testing.T) {
	dsn := os.Getenv("APP_DATABASE_URL")
	if dsn == "" {
		t.Skip("APP_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()

	_, err = conn.Exec(ctx, `CREATE TEMP TABLE wallet_event_outbox (
		event_id TEXT PRIMARY KEY,
		event_type TEXT NOT NULL,
		schema_version INTEGER NOT NULL,
		occurred_at TIMESTAMPTZ NOT NULL,
		producer TEXT NOT NULL,
		aggregate_type TEXT NOT NULL,
		aggregate_id TEXT NOT NULL,
		aggregate_version BIGINT NOT NULL,
		correlation_id TEXT NOT NULL,
		causation_id TEXT,
		payload JSONB NOT NULL,
		metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		published_at TIMESTAMPTZ,
		attempts INTEGER NOT NULL DEFAULT 0,
		next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		lease_until TIMESTAMPTZ,
		last_error TEXT NOT NULL DEFAULT ''
	) ON COMMIT PRESERVE ROWS`)
	if err != nil {
		t.Fatal(err)
	}

	event := Event{
		EventID: "evt_atomicity_test", EventType: "merchant.paylink.created",
		SchemaVersion: 1, OccurredAt: time.Now().UTC(), Producer: "merchant",
		AggregateType: "paylink", AggregateID: "pl_atomicity_test",
		AggregateVersion: 1, CorrelationID: "req_atomicity_test",
		Payload: json.RawMessage(`{"paylink_id":"pl_atomicity_test"}`),
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := Append(ctx, tx, event); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM wallet_event_outbox WHERE event_id=$1`, event.EventID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("outbox row survived caller rollback: count=%d", count)
	}

	tx, err = conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := Append(ctx, tx, event); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM wallet_event_outbox WHERE event_id=$1`, event.EventID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("committed outbox row missing: count=%d", count)
	}

	tx, err = conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := Append(ctx, tx, event); err == nil {
		_ = tx.Rollback(ctx)
		t.Fatal("duplicate event id must be rejected by the database")
	}
	_ = tx.Rollback(ctx)
}
