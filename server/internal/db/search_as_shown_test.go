package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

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
	up := func() { t.Helper(); migrateTo(t, databaseURL, 461) }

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
