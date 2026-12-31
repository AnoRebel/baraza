package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
)

/*
TestSearchRowsAreCheckedAfterTheUpgrade takes a table with rows in it up, down
and up again: the rows stay, and each time up none of them is known to hold what
its conversation shows. A change of a message says the same of its row, and of
no other.
*/
func TestSearchRowsAreCheckedAfterTheUpgrade(t *testing.T) {
	ctx := context.Background()
	databaseURL := dbtest.URL(t, "search_as_shown")
	migrateTo(t, databaseURL, 460)
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	run := func(statement string) {
		t.Helper()
		if _, err := conn.Exec(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	event := func(id, room string, sequence, kind, content string) {
		t.Helper()
		run(`INSERT INTO events (id, room_id, sequence, sender_address, room_address, origin_server, type, content, content_hash, created_at, nonce, signature, key_id)
			VALUES ('` + id + `', '` + room + `', ` + sequence + `, 'asha@this.example', 'a room', 'this.example', '` + kind + `', '` + content + `', 'digest', 1, '` + id + `', 'signature', 'key')`)
	}

	const room, other = "00000000-0000-7000-8000-00000000f001", "00000000-0000-7000-8000-00000000f002"
	run(`DELETE FROM rooms`)
	run(`INSERT INTO rooms (id, slug, slug_folded, name, kind, visibility, home_server) VALUES
		('` + room + `', 'one', 'one', 'One', 'channel', 'public', 'this.example'),
		('` + other + `', 'two', 'two', 'Two', 'channel', 'public', 'this.example')`)
	event("first", room, "1", "message.sent", `{"body":"first"}`)
	event("second", room, "2", "message.sent", `{"body":"second"}`)
	run(`INSERT INTO message_search (event_id, room_id, sender_address, body, sent_at)
		SELECT id, room_id, sender_address, content->>'body', 1 FROM events`)

	unchecked := func(want string) {
		t.Helper()
		var got string
		if err := conn.QueryRow(ctx, `SELECT COALESCE(string_agg(event_id, ',' ORDER BY event_id), '')
			FROM message_search WHERE sequence IS NULL`).Scan(&got); err != nil || got != want {
			t.Errorf("not checked are %q (%v), want %q", got, err, want)
		}
	}
	up := func() { t.Helper(); migrateTo(t, databaseURL, 462) }

	up()
	unchecked("first,second")
	run(`UPDATE message_search SET sequence = 2`)
	event("elsewhere", other, "1", "message.edited", `{"replaces":"first","body":"x"}`)
	event("wrong key", room, "3", "message.edited", `{"updates":"first","body":"x"}`)
	unchecked("")
	event("an edit", room, "4", "message.edited", `{"replaces":"first","body":"x"}`)
	unchecked("first")
	event("an update", room, "5", "message.updated", `{"updates":"second","body":"x"}`)
	unchecked("first,second")

	run(`UPDATE message_search SET sequence = 5`)
	migrateTo(t, databaseURL, 460)
	// And without it changes are stored as before.
	event("a later edit", room, "6", "message.edited", `{"replaces":"first","body":"x"}`)
	up()
	unchecked("first,second")
}

/*
TestMessagesAreDeletedWhileTheServerUpgrades has another node delete a message
while the migrations wait for the log it is writing to: the deletion goes on to
the message's row in search, and neither ends the other.
*/
func TestMessagesAreDeletedWhileTheServerUpgrades(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	databaseURL := dbtest.URL(t, "search_beside")
	node, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = node.Close(context.Background()) }()
	const room = "00000000-0000-7000-8000-00000000f003"
	run := func(on interface {
		Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	}, statement string) {
		t.Helper()
		if _, err := on.Exec(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	migrateTo(t, databaseURL, 460)
	run(node, `DELETE FROM rooms`)
	run(node, `INSERT INTO rooms (id, slug, slug_folded, name, kind, visibility, home_server) VALUES
		('`+room+`', 'one', 'one', 'One', 'channel', 'public', 'this.example')`)
	run(node, `INSERT INTO events (id, room_id, sequence, sender_address, room_address, origin_server, type, content, content_hash, created_at, nonce, signature, key_id)
		SELECT id, '`+room+`', place, 'asha@this.example', 'a room', 'this.example', 'message.sent', '{"body":"x"}', 'digest', 1, id, 'signature', 'key'
		FROM (VALUES ('up', 1), ('down', 2), ('kept', 3)) AS said (id, place)`)
	run(node, `INSERT INTO message_search (event_id, room_id, sender_address, body, sent_at)
		SELECT id, room_id, sender_address, 'x', 1 FROM events`)

	for _, way := range []struct {
		message string
		migrate func() error
	}{
		{"up", func() error { return db.Migrate(ctx, databaseURL, dbtest.Logger()) }},
		{"down", func() error { migrateTo(t, databaseURL, 460); return nil }},
	} {
		tx, err := node.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// The deletion's own event, before the message is emptied.
		run(tx, `UPDATE events SET nonce = nonce WHERE id = 'kept'`)
		migrated := make(chan error, 1)
		go func() { migrated <- way.migrate() }()
		for waiting := false; !waiting; time.Sleep(20 * time.Millisecond) {
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE NOT granted
				AND relation = 'events'::regclass)`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE events SET content = '{}', redacted_at = NOW() WHERE id = $1`, way.message); err != nil {
			t.Errorf("going %s, the deletion failed: %v", way.message, err)
			_ = tx.Rollback(ctx)
		} else if err := tx.Commit(ctx); err != nil {
			t.Error(err)
		}
		if err := <-migrated; err != nil {
			t.Fatalf("going %s: %v", way.message, err)
		}
	}
	var held string
	if err := node.QueryRow(ctx, `SELECT string_agg(event_id, ',') FROM message_search`).Scan(&held); err != nil || held != "kept" {
		t.Errorf("search holds %q (%v), want the one message that stayed", held, err)
	}
}
