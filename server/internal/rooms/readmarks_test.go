package rooms_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
)

// explaining runs each statement and keeps how the database went about it.
type explaining struct {
	pgx.Tx
	plan string
}

func (e *explaining) Exec(ctx context.Context, statement string, args ...any) (pgconn.CommandTag, error) {
	rows, err := e.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+statement, args...)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	e.plan = strings.Join(lines, "\n")
	return pgconn.CommandTag{}, err
}

/*
Moving a read mark is among the commonest things asked of the server, and most
marks pass no message with a lifetime. It goes from the few there are to their
messages, and never through the messages passed, however many those are: with
the values known when it is planned, and without, as a statement kept prepared
is.
*/
func TestMovingAReadMarkDoesNotWalkTheMessages(t *testing.T) {
	service, queries, pool := newTestService(t)
	ctx := t.Context()
	sender, reader := makeUser(t, queries, "asha"), makeUser(t, queries, "juma")
	room, other := makeRoom(t, service, sender.ID, "general"), makeRoom(t, service, sender.ID, "other")
	if err := service.Join(ctx, room.ID, reader.ID); err != nil {
		t.Fatal(err)
	}
	// Never committed, since taking so many away again would take far longer.
	filled, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = filled.Rollback(context.Background()) }()
	// Many lifetimes elsewhere, which are none of this channel's business.
	if _, err := filled.Exec(ctx, `
		WITH elsewhere AS (
			INSERT INTO events (id, room_id, sequence, sender_id, sender_address, room_address,
				origin_server, type, content, created_at, signature, key_id)
			SELECT '$other' || n, $1, 1000 + n, $2, 'asha@here', 'other@here', 'here', 'message.sent', '{}', n, '', ''
			FROM generate_series(1, 5000) n RETURNING id, room_id, sender_id
		)
		INSERT INTO message_lifetimes (event_id, room_id, sender_id, kind, seconds)
		SELECT id, room_id, sender_id, 'after_seeing', 60 FROM elsewhere`, other.ID, sender.ID); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		// A hundred thousand messages, every tenth in one thread.
		`INSERT INTO events (id, room_id, sequence, sender_id, sender_address, room_address,
			origin_server, type, content, created_at, signature, key_id, thread_root_id)
		SELECT '$' || n, $1, 1000 + n, $2, 'asha@here', 'general@here', 'here', 'message.sent', '{}', n, '', '',
			CASE WHEN n % 10 = 0 THEN '$1' END
		FROM generate_series(1, 100000) n`,
		`INSERT INTO message_lifetimes (event_id, room_id, sender_id, kind, seconds)
		SELECT '$' || n, $1, $2, 'after_seeing', 60 FROM generate_series(4995, 99900, 4995) n`,
	} {
		if _, err := filled.Exec(ctx, statement, room.ID, sender.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := filled.Exec(ctx, "ANALYZE events, message_lifetimes, room_members"); err != nil {
		t.Fatal(err)
	}

	for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
		for name, move := range map[string]func(*dbgen.Queries) error{
			"channel": func(q *dbgen.Queries) error {
				return q.SetReadPosition(ctx, dbgen.SetReadPositionParams{RoomID: room.ID, UserID: reader.ID, Sequence: 101_000})
			},
			"thread": func(q *dbgen.Queries) error {
				return q.MarkThreadRead(ctx, dbgen.MarkThreadReadParams{
					RoomID: room.ID, UserID: reader.ID, RootEventID: "$1", ReadSequence: 101_000,
				})
			},
		} {
			t.Run(name+" "+mode, func(t *testing.T) {
				tx, err := filled.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = tx.Rollback(context.Background()) }()
				if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode = "+mode); err != nil {
					t.Fatal(err)
				}
				asked := &explaining{Tx: tx}
				if err := move(dbgen.New(asked)); err != nil {
					t.Fatal(err)
				}
				t.Log(asked.plan)
				if strings.Contains(asked.plan, "Seq Scan on events") ||
					strings.Contains(asked.plan, "events_room_") || strings.Contains(asked.plan, "events_thread_") ||
					strings.Contains(asked.plan, "Seq Scan on message_lifetimes") || !strings.Contains(asked.plan, "events_pkey") {
					t.Errorf("moving the mark goes through the messages:\n%s", asked.plan)
				}
				var seen int
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM message_views WHERE viewer_id = $1", reader.ID).Scan(&seen); err != nil {
					t.Fatal(err)
				}
				if seen != 10 {
					t.Errorf("%d messages were seen, want the ten with a lifetime there", seen)
				}
			})
		}
	}
}
