package db_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
)

// The index that finds the changes of a message holds a name of any length, so
// an upgrade does not stop at one, and is what the lookup uses.
func TestTheChangesOfAMessageAreFoundWhateverItsNamesLength(t *testing.T) {
	ctx := context.Background()
	databaseURL := dbtest.URL(t, "refers_to_index")
	migrateTo(t, databaseURL, 452)
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	const room = "00000000-0000-7000-8000-00000000f001"
	for _, statement := range []string{
		`DELETE FROM rooms`,
		`INSERT INTO rooms (id, slug, slug_folded, name, kind, visibility, home_server)
			VALUES ('` + room + `', 'one', 'one', 'One', 'channel', 'public', 'this.example')`,
		// Digests, since a name that repeats itself is stored in little room.
		`INSERT INTO events (id, room_id, sequence, sender_address, room_address, origin_server, type, content, content_hash, created_at, nonce, signature, key_id)
			SELECT 'long', '` + room + `', 1, 'asha@this.example', 'a room', 'this.example', 'message.edited',
				jsonb_build_object('body', 'kept', 'replaces', (SELECT string_agg(md5(n::text), '') FROM generate_series(1, 400) n)),
				'digest', 1, 'long', 'signature', 'key'`,
	} {
		if _, err := conn.Exec(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := db.Migrate(ctx, databaseURL, dbtest.Logger()); err != nil {
		t.Fatalf("upgrading: %v", err)
	}

	if _, err := conn.Exec(ctx, "SET enable_seqscan = off"); err != nil {
		t.Fatal(err)
	}
	rows, err := conn.Query(ctx, `EXPLAIN SELECT id FROM events
		WHERE type IN ('message.edited', 'message.updated', 'message.deleted')
		  AND COALESCE(content->>'replaces', content->>'updates', content->>'redacts') = ANY(ARRAY['one', 'two'])`)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || !strings.Contains(strings.Join(plan, "\n"), "events_refers_to_idx") {
		t.Errorf("the changes of a page of messages are not found by the index (%v):\n%s", err, strings.Join(plan, "\n"))
	}
}
