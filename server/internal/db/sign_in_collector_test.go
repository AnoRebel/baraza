package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
)

// TestSignInsInProgressEndWithTheUpgrade checks that a server with people in the
// middle of signing in through a provider is upgraded, and goes back again.
func TestSignInsInProgressEndWithTheUpgrade(t *testing.T) {
	ctx := context.Background()
	databaseURL := dbtest.URL(t, "sign_in_collector")
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	for range 2 {
		migrateTo(t, databaseURL, 463)
		if _, err := conn.Exec(ctx, `
			WITH began AS (
				INSERT INTO oauth_authorizations (id, state_hash, verifier, provider, expires_at)
				VALUES (gen_random_uuid(), '\x01', 'v', 'testing', now() + interval '1 hour')
			)
			INSERT INTO oauth_outcomes (id, handle_hash, status, expires_at, state_hash)
			VALUES (gen_random_uuid(), '\x01', 'new-account', now() + interval '1 hour', '\x01')`); err != nil {
			t.Fatalf("a sign-in in progress: %v", err)
		}
		if err := db.Migrate(ctx, databaseURL, dbtest.Logger()); err != nil {
			t.Fatalf("upgrading: %v", err)
		}
		var left int
		if err := conn.QueryRow(ctx,
			`SELECT (SELECT count(*) FROM oauth_authorizations) + (SELECT count(*) FROM oauth_outcomes)`).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left != 0 {
			t.Errorf("%d are left", left)
		}
	}
}
