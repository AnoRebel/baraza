package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
)

// TestRegisteredDevicesAreKeptByTheUpgrade checks that a device registered by
// somebody who is signed in is still sent to after an upgrade, and goes back.
func TestRegisteredDevicesAreKeptByTheUpgrade(t *testing.T) {
	ctx := context.Background()
	databaseURL := dbtest.URL(t, "push_ends")
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	migrateTo(t, databaseURL, 464)
	// The database is used again by the next run.
	if _, err := conn.Exec(ctx, `DELETE FROM users WHERE username_folded = 'asha'`); err != nil {
		t.Fatalf("clear up after the last run: %v", err)
	}
	if _, err := conn.Exec(ctx, `
		WITH person AS (
			INSERT INTO users (id, username, username_folded, display_name)
			VALUES (gen_random_uuid(), 'asha', 'asha', 'Asha') RETURNING id
		), session AS (
			INSERT INTO sessions (id, user_id, token_hash, user_agent, expires_at)
			SELECT gen_random_uuid(), id, '\x01', 'Firefox/140.0', now() + interval '1 day' FROM person
		)
		INSERT INTO push_subscriptions (id, user_id, endpoint, p256dh_key, auth_key, user_agent)
		SELECT gen_random_uuid(), id, 'https://push.example.test/' || device, 'key', 'secret', device
		FROM person, unnest(ARRAY['Firefox/141.0', 'Chrome/141.0']) device`); err != nil {
		t.Fatalf("registered devices: %v", err)
	}
	for range 2 {
		if err := db.Migrate(ctx, databaseURL, dbtest.Logger()); err != nil {
			t.Fatalf("upgrading: %v", err)
		}
		var kept string
		if err := conn.QueryRow(ctx, `SELECT string_agg(user_agent, ',') FROM push_subscriptions
			JOIN live_push_subscriptions live USING (id)`).Scan(&kept); err != nil {
			t.Fatal(err)
		}
		if kept != "Firefox/141.0" {
			t.Errorf("sent to are %s", kept)
		}
		migrateTo(t, databaseURL, 464)
	}
}
