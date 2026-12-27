package db_test

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
)

/*
TestTheChangesOfEmptiedMessagesAreEmptiedByTheUpgrade checks an upgrade of a
server whose emptied messages left their edits behind: those go, those of
messages still there stay, and one naming two messages goes too.
*/
func TestTheChangesOfEmptiedMessagesAreEmptiedByTheUpgrade(t *testing.T) {
	ctx := context.Background()
	databaseURL := dbtest.URL(t, "emptied_changes")
	migrateTo(t, databaseURL, 456)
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

	const room, other = "00000000-0000-7000-8000-00000000e001", "00000000-0000-7000-8000-00000000e002"
	run(`DELETE FROM rooms`)
	run(`INSERT INTO rooms (id, slug, slug_folded, name, kind, visibility, home_server) VALUES
		('` + room + `', 'one', 'one', 'One', 'channel', 'public', 'this.example'),
		('` + other + `', 'two', 'two', 'Two', 'channel', 'public', 'this.example')`)
	run(`INSERT INTO events (id, room_id, sequence, sender_address, room_address, origin_server, type, content, content_hash, created_at, nonce, signature, key_id, redacted_at)
		SELECT id, room::uuid, sequence, 'asha@this.example', 'a room', 'this.example', type, content::jsonb, 'digest', 1, id, 'signature', 'key',
			CASE WHEN content = '{}' THEN NOW() END
		FROM (VALUES
			('emptied',         '` + room + `',  1, 'message.sent',    '{}'),
			('there',           '` + room + `',  2, 'message.sent',    '{"body":"there"}'),
			('its edit',        '` + room + `',  3, 'message.edited',  '{"replaces":"emptied","body":"left"}'),
			('its update',      '` + room + `',  4, 'message.updated', '{"updates":"emptied","body":"left"}'),
			('another edit',    '` + room + `',  5, 'message.edited',  '{"replaces":"there","body":"kept"}'),
			('names two',       '` + room + `',  6, 'message.updated', '{"updates":"there","replaces":"emptied"}'),
			('wrong key',       '` + room + `',  7, 'message.edited',  '{"updates":"emptied","body":"left"}'),
			('its deletion',    '` + room + `',  8, 'message.deleted', '{"redacts":"emptied"}'),
			('from elsewhere',  '` + other + `', 1, 'message.edited',  '{"replaces":"emptied","body":"kept"}')
		) AS held (id, room, sequence, type, content)`)
	run(`INSERT INTO message_interactions (event_id, room_id, version, body) VALUES
		('emptied', '` + room + `', 1, 'left'), ('there', '` + room + `', 1, 'kept')`)
	run(`INSERT INTO message_search (event_id, room_id, sender_address, body, sent_at) VALUES
		('emptied', '` + room + `', 'asha@this.example', 'left', 1), ('there', '` + room + `', 'asha@this.example', 'kept', 1)`)

	if err := db.Migrate(ctx, databaseURL, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("upgrading: %v", err)
	}

	for id, gone := range map[string]bool{
		"its edit": true, "its update": true, "names two": true, "wrong key": true,
		"there": false, "another edit": false, "its deletion": false, "from elsewhere": false,
	} {
		var emptied, marked bool
		if err := conn.QueryRow(ctx, `SELECT content = '{}'::jsonb, redacted_at IS NOT NULL FROM events WHERE id = $1`, id).
			Scan(&emptied, &marked); err != nil {
			t.Fatal(err)
		}
		if emptied != gone || marked != gone {
			t.Errorf("%q: emptied %t, marked %t, want %t", id, emptied, marked, gone)
		}
	}
	for _, table := range []string{"message_interactions", "message_search"} {
		var kept string
		if err := conn.QueryRow(ctx, `SELECT string_agg(event_id, ',') FROM `+table).Scan(&kept); err != nil || kept != "there" {
			t.Errorf("%s holds something of %q (%v), want there", table, kept, err)
		}
	}
}
