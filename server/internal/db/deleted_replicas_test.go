package db_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
)

/*
TestMessagesDeletedElsewhereAreEmptiedByTheUpgrade checks an upgrade of a
server holding deletions that arrived before one emptied its message: each
empties the message it names in its own room, and no other.
*/
func TestMessagesDeletedElsewhereAreEmptiedByTheUpgrade(t *testing.T) {
	ctx := context.Background()
	databaseURL := dbtest.URL(t, "deleted_replicas")
	migrateTo(t, databaseURL, 455)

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

	const replica, private = "00000000-0000-7000-8000-00000000d001", "00000000-0000-7000-8000-00000000d002"
	// The suite's database outlives a run, so the last run's rooms go first.
	run(`DELETE FROM rooms`)
	run(`INSERT INTO rooms (id, slug, slug_folded, name, kind, visibility, home_server) VALUES
		('` + replica + `', 'shared', 'shared', 'Shared', 'channel', 'public', 'home.example'),
		('` + private + `', 'hidden', 'hidden', 'Hidden', 'channel', 'private', 'this.example')`)
	run(`INSERT INTO events (id, room_id, sequence, sender_address, room_address, origin_server, type, content, content_hash, created_at, nonce, signature, key_id)
		SELECT id, room::uuid, sequence, sender, 'a room', split_part(sender, '@', 2), type, content::jsonb, 'digest', 1, id, 'signature', 'key'
		FROM (VALUES
			('deleted',        '` + replica + `', 1, 'amina@home.example',  'message.sent',    '{"body":"gone"}'),
			('kept',           '` + replica + `', 2, 'amina@home.example',  'message.sent',    '{"body":"kept"}'),
			('elsewhere',      '` + private + `', 1, 'asha@this.example',   'message.sent',    '{"body":"kept"}'),
			('own',            '` + replica + `', 3, 'esi@third.example',   'message.sent',    '{"body":"gone"}'),
			('by the home',    '` + replica + `', 4, 'amina@home.example',  'message.deleted', '{"redacts":"deleted"}'),
			('another room''s', '` + replica + `', 5, 'amina@home.example', 'message.deleted', '{"redacts":"elsewhere"}'),
			('not theirs',     '` + replica + `', 6, 'esi@third.example',   'message.deleted', '{"redacts":"kept"}'),
			('their own',      '` + replica + `', 7, 'esi@third.example',   'message.deleted', '{"redacts":"own"}')
		) AS held (id, room, sequence, sender, type, content)`)
	run(`INSERT INTO message_search (event_id, room_id, sender_address, body, sent_at)
		SELECT id, room_id, sender_address, content->>'body', 1 FROM events WHERE type = 'message.sent'`)
	run(`INSERT INTO attachments (id, storage_key, uploader_address, room_id, event_id, filename, content_type, size_bytes, origin_server)
		SELECT gen_random_uuid(), id, sender_address, room_id, id, 'a.png', 'image/png', 1, 'home.example' FROM events WHERE type = 'message.sent'`)

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := db.Migrate(ctx, databaseURL, quiet); err != nil {
		t.Fatalf("upgrading: %v", err)
	}

	for id, gone := range map[string]bool{"deleted": true, "own": true, "kept": false, "elsewhere": false} {
		var emptied, found, hasFile bool
		if err := conn.QueryRow(ctx, `SELECT redacted_at IS NOT NULL AND content = '{}'::jsonb,
			EXISTS (SELECT 1 FROM message_search WHERE event_id = $1),
			EXISTS (SELECT 1 FROM attachments WHERE event_id = $1)
			FROM events WHERE id = $1`, id).Scan(&emptied, &found, &hasFile); err != nil {
			t.Fatal(err)
		}
		if emptied != gone || found == gone || hasFile == gone {
			t.Errorf("message %q: emptied %t, found by search %t, has its file %t; want it gone to be %t", id, emptied, found, hasFile, gone)
		}
	}
	var files int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM attachments`).Scan(&files); err != nil || files != 4 {
		t.Errorf("%d file records remain (%v), want all 4 for the sweep to decide about", files, err)
	}
}

// migrateTo brings a suite's database to a version, up or down.
func migrateTo(t *testing.T, databaseURL string, version uint) {
	t.Helper()
	source, err := iofs.New(os.DirFS("migrations"), ".")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	migrator, err := migrate.NewWithSourceInstance("iofs", source, pgx5(t, databaseURL))
	if err != nil {
		t.Fatalf("open migrator: %v", err)
	}
	if err := migrator.Migrate(version); err != nil {
		t.Fatalf("migrating to %d: %v", version, err)
	}
	if sourceErr, dbErr := migrator.Close(); sourceErr != nil || dbErr != nil {
		t.Fatalf("closing migrator: %v, %v", sourceErr, dbErr)
	}
}
