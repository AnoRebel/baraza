package search

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
)

const testRoom = "00000000-0000-7000-8000-0000000005ea"

// held is a service over a database with one room in it.
type held struct {
	*Service
	t *testing.T
}

func newHeld(t *testing.T) held {
	t.Helper()
	pool, err := db.Open(t.Context(), db.Config{URL: dbtest.URL(t, "search")}, dbtest.Logger())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(pool.Close)
	h := held{NewService(pool), t}
	// The suite's database outlives a run.
	h.run(`DELETE FROM rooms`)
	h.run(`INSERT INTO rooms (id, slug, slug_folded, name, kind, visibility, home_server)
		VALUES ($1, 'one', 'one', 'One', 'channel', 'public', 'this.example')`, testRoom)
	return h
}

func (h held) run(statement string, arguments ...any) {
	h.t.Helper()
	if _, err := h.pool.Exec(context.Background(), statement, arguments...); err != nil {
		h.t.Fatalf("%s: %v", statement, err)
	}
}

const insertEvent = `INSERT INTO events (id, room_id, sequence, sender_address, room_address, origin_server, type, content,
	content_hash, created_at, nonce, signature, key_id)
	VALUES ($1, $2, $3, 'asha@this.example', 'a room', 'this.example', $4, $5, 'digest', $3, $1, 'signature', 'key')`

func (h held) said(id string, sequence int64, body string) {
	h.t.Helper()
	h.run(insertEvent, id, testRoom, sequence, "message.sent", map[string]any{"body": body})
}

func (h held) edited(message string, sequence int64, body string) {
	h.t.Helper()
	h.run(insertEvent, fmt.Sprintf("%s edited %d", message, sequence), testRoom, sequence, "message.edited",
		map[string]any{"replaces": message, "body": body})
}

func (h held) index(message string) {
	h.t.Helper()
	if err := h.Index(context.Background(), message); err != nil {
		h.t.Fatal(err)
	}
}

// asBefore is a row as an earlier release writes it: whatever words it was
// given, and no sequence.
func (h held) asBefore(message, body string) {
	h.t.Helper()
	h.run(`INSERT INTO message_search (event_id, room_id, sender_address, body, sent_at)
		SELECT id, room_id, sender_address, $2, created_at FROM events WHERE id = $1
		ON CONFLICT (event_id) DO UPDATE SET body = EXCLUDED.body`, message, body)
}

// holds is what search holds of a message, and "nothing" where it has no row.
func (h held) holds(message string) string {
	h.t.Helper()
	var row string
	if err := h.pool.QueryRow(context.Background(), `SELECT COALESCE((SELECT body || ' at ' || COALESCE(sequence::text, 'no place')
		FROM message_search WHERE event_id = $1), 'nothing')`, message).Scan(&row); err != nil {
		h.t.Fatal(err)
	}
	return row
}

func (h held) want(message, row string) {
	h.t.Helper()
	if got := h.holds(message); got != row {
		h.t.Errorf("search holds %q of %q, want %q", got, message, row)
	}
}

func (h held) unchecked() (count int) {
	h.t.Helper()
	if err := h.pool.QueryRow(context.Background(), `SELECT count(*) FROM message_search WHERE sequence IS NULL`).Scan(&count); err != nil {
		h.t.Fatal(err)
	}
	return count
}

func (h held) catchUp(mayGoOn func() bool) int {
	h.t.Helper()
	corrected, err := h.CatchUp(context.Background(), dbtest.Logger(), mayGoOn)
	if err != nil {
		h.t.Fatal(err)
	}
	return corrected
}

func always() bool { return true }

func TestAMessageIsHeldAsItStands(t *testing.T) {
	h := newHeld(t)
	h.said("m", 1, "The **first** words")
	h.index("m")
	h.want("m", "The first words at 1")

	h.edited("m", 2, "later words")
	h.want("m", "The first words at no place")
	h.index("m")
	h.want("m", "later words at 2")

	h.edited("m", 3, "  ")
	h.index("m")
	h.want("m", "nothing")

	h.edited("m", 4, "words again")
	h.index("m")
	h.want("m", "words again at 4")

	// Only a message is found, whatever an edit from elsewhere says it changes.
	h.edited("m edited 4", 5, "of an edit")
	h.index("m edited 4")
	h.want("m edited 4", "nothing")
}

// Written late, the words of an earlier change do not replace a later one's.
func TestAnEarlierChangeNeverReplacesALaterOne(t *testing.T) {
	h := newHeld(t)
	h.said("m", 1, "first")
	h.edited("m", 2, "second")
	h.edited("m", 3, "third")
	for _, written := range []dbgen.IndexMessageParams{
		{EventID: "m", Body: "third", Sequence: 3}, {EventID: "m", Body: "second", Sequence: 2}, {EventID: "m", Body: "first", Sequence: 1},
	} {
		if err := h.queries.IndexMessage(t.Context(), written); err != nil {
			t.Fatal(err)
		}
	}
	h.want("m", "third at 3")
}

/*
A message that is changed or deleted while it is indexed is held as that left it.
Indexing waits before it reads: having read first, it would put back the words
that an edit to nothing, or a deletion, had taken away.
*/
func TestIndexingWaitsForAChangeUnderWay(t *testing.T) {
	h := newHeld(t)
	for message, meanwhile := range map[string]string{
		"edited to nothing": `INSERT INTO events (id, room_id, sequence, sender_address, room_address, origin_server, type, content,
				content_hash, created_at, nonce, signature, key_id)
			SELECT 'edit', room_id, 100, sender_address, room_address, origin_server, 'message.edited',
				jsonb_build_object('replaces', id, 'body', ''), 'digest', 1, 'edit', 'signature', 'key'
			FROM events WHERE id = $1`,
		"deleted": `UPDATE events SET content = '{}', redacted_at = NOW() WHERE id = $1`,
	} {
		t.Run(message, func(t *testing.T) {
			h := held{h.Service, t}
			h.said(message, int64(len(message)), "words")
			tx, err := h.pool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			// As whoever indexes or deletes it holds it.
			if _, err := tx.Exec(t.Context(), `SELECT 1 FROM events WHERE id = $1 FOR NO KEY UPDATE`, message); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(t.Context(), meanwhile, message); err != nil {
				t.Fatal(err)
			}

			indexed := make(chan error, 1)
			go func() { indexed <- h.Index(context.Background(), message) }()
			h.waitForALock()
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := <-indexed; err != nil {
				t.Fatal(err)
			}
			h.want(message, "nothing")
		})
	}
}

// emptyEdit empties an edit and leaves its message, within a transaction or not.
const emptyEdit = `UPDATE events SET content = '{}', redacted_at = NOW() WHERE id = $1`

/*
An edit that is emptied takes its words out of search in the same transaction,
and only its own: the words of a later change stay.
*/
func TestTheWordsOfAnEmptiedEditGoWithIt(t *testing.T) {
	h := newHeld(t)
	h.said("m", 1, "first")
	h.edited("m", 2, "second")
	h.edited("m", 3, "third")
	h.index("m")
	h.run(emptyEdit, "m edited 2")
	h.want("m", "third at 3")
	h.run(emptyEdit, "m edited 3")
	h.want("m", " at no place")
	if corrected := h.catchUp(always); corrected != 1 {
		t.Errorf("%d messages corrected, want 1", corrected)
	}
	h.want("m", "first at 1")

	// Whose words these are is not known, so they go as well.
	h.edited("m", 4, "fourth")
	h.asBefore("m", "fourth")
	h.run(emptyEdit, "m edited 4")
	h.want("m", " at no place")
}

// Whichever comes first of indexing a message and emptying its edit, the other
// waits, and the words of the edit are gone after both.
func TestIndexingBesideAnEditThatIsEmptied(t *testing.T) {
	h := newHeld(t)
	for i, name := range []string{"indexed first", "emptied first"} {
		t.Run(name, func(t *testing.T) {
			h := held{h.Service, t}
			h.said(name, int64(10*i+1), "shown")
			h.edited(name, int64(10*i+2), "of the edit")
			edit := fmt.Sprintf("%s edited %d", name, 10*i+2)
			tx, err := h.pool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			indexing, emptying := func() error { return h.Index(context.Background(), name) }, func() error {
				_, err := h.pool.Exec(context.Background(), emptyEdit, edit)
				return err
			}
			second := emptying
			if name == "indexed first" {
				err = index(t.Context(), tx, name)
			} else {
				second = indexing
				_, err = tx.Exec(t.Context(), emptyEdit, edit)
			}
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- second() }()
			h.waitForALock()
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if held := h.holds(name); strings.Contains(held, "of the edit") {
				t.Errorf("search holds %q", held)
			}
			h.index(name)
			h.want(name, fmt.Sprintf("shown at %d", 10*i+1))
		})
	}
}

func (h held) waitForALock() {
	h.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var waiting bool
		if err := h.pool.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			h.t.Fatal(err)
		}
		if waiting {
			return
		}
	}
	h.t.Fatal("nothing waited")
}

/*
What was held from before is corrected in batches, newest first; a pass that is
stopped leaves the rest to the next; and once done there is nothing to do.
*/
func TestWhatWasHeldBeforeIsCorrected(t *testing.T) {
	h := newHeld(t)
	const messages = 2*catchUpBatch + 30
	for i := range int64(messages) {
		id := fmt.Sprintf("m%03d", i)
		h.said(id, i+1, "shown")
		h.asBefore(id, "before")
	}
	h.edited("m000", 1000, "as edited")
	h.edited("m001", 1001, "")

	asked := 0
	if corrected := h.catchUp(func() bool { asked++; return asked == 1 }); corrected != catchUpBatch {
		t.Fatalf("the first batch corrected %d messages, want %d", corrected, catchUpBatch)
	}
	h.want(fmt.Sprintf("m%03d", messages-1), fmt.Sprintf("shown at %d", messages))
	h.want("m000", "before at no place")

	// Stopped with the server, and gone on with by the next start.
	ctx, stop := context.WithCancel(context.Background())
	if _, err := h.CatchUp(ctx, dbtest.Logger(), func() bool { stop(); return true }); err == nil {
		t.Error("a pass whose server is stopping says it is done")
	}
	if corrected := h.catchUp(always); corrected != messages-catchUpBatch {
		t.Errorf("the next pass corrected %d messages, want %d", corrected, messages-catchUpBatch)
	}
	h.want("m000", "as edited at 1000")
	h.want("m001", "nothing")
	h.want("m002", "shown at 3")
	if left := h.unchecked(); left != 0 {
		t.Errorf("%d messages are left", left)
	}
	if corrected := h.catchUp(always); corrected != 0 {
		t.Errorf("a pass with nothing to do corrected %d messages", corrected)
	}
}

/*
A node of the release before goes on beside this one. What it stores has no
place, and what it changes loses the one it had, so both are corrected.
*/
func TestWhatAnEarlierReleaseStoresIsCorrected(t *testing.T) {
	h := newHeld(t)
	h.said("stored there", 1, "shown")
	h.asBefore("stored there", "before")
	h.said("changed there", 2, "first")
	h.index("changed there")
	h.edited("changed there", 3, "second")

	if corrected := h.catchUp(always); corrected != 2 {
		t.Errorf("%d messages corrected, want 2", corrected)
	}
	h.want("stored there", "shown at 1")
	h.want("changed there", "second at 3")
}

// One message that cannot be corrected keeps no other from it, nor the pass
// from ending.
func TestAMessageThatCannotBeCorrectedIsLeft(t *testing.T) {
	h := newHeld(t)
	h.said("older", 1, "older")
	h.said("cannot", 2, "cannot")
	h.said("newer", 3, "newer")
	for _, id := range []string{"older", "cannot", "newer"} {
		h.asBefore(id, "before")
	}
	h.run(`ALTER TABLE message_search ADD CONSTRAINT refused CHECK (body <> 'cannot')`)
	defer h.run(`ALTER TABLE message_search DROP CONSTRAINT refused`)

	if corrected := h.catchUp(always); corrected != 2 {
		t.Errorf("%d messages corrected, want 2", corrected)
	}
	h.want("older", "older at 1")
	h.want("cannot", "before at no place")
	h.want("newer", "newer at 3")
}

// Two nodes starting at once: one does the work and the other goes without, and
// the lock is let go of for the next pass.
func TestOneNodeAtATimeCorrects(t *testing.T) {
	h := newHeld(t)
	for i := range int64(10) {
		id := fmt.Sprintf("m%d", i)
		h.said(id, i+1, "shown")
		h.asBefore(id, "before")
	}
	other := newOther(t)

	working := false
	corrected := h.catchUp(func() bool {
		if !working {
			working = true
			if meanwhile := other.catchUp(func() bool { t.Error("the other node works too"); return false }); meanwhile != 0 {
				t.Errorf("the other node corrected %d messages", meanwhile)
			}
		}
		return true
	})
	if corrected != 10 || h.unchecked() != 0 {
		t.Errorf("%d messages corrected and %d left, want 10 and none", corrected, h.unchecked())
	}

	h.asBefore("m0", "before")
	h.run(`UPDATE message_search SET sequence = NULL WHERE event_id = 'm0'`)
	if corrected := other.catchUp(always); corrected != 1 {
		t.Errorf("the other node then corrected %d messages, want 1", corrected)
	}
}

// newOther is another node over the same database.
func newOther(t *testing.T) held {
	t.Helper()
	pool, err := db.Open(t.Context(), db.Config{URL: dbtest.URL(t, "search")}, dbtest.Logger())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(pool.Close)
	return held{NewService(pool), t}
}

// A pass keeps a connection for as long as it lasts, so a server that has only one
// is left it.
func TestNothingIsCorrectedOnTheOnlyConnection(t *testing.T) {
	h := newHeld(t)
	h.said("m", 1, "shown")
	h.asBefore("m", "before")
	pool, err := db.Open(t.Context(), db.Config{URL: dbtest.URL(t, "search"), MaxConnections: 1}, dbtest.Logger())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var logged strings.Builder
	log := slog.New(slog.NewTextHandler(&logged, nil))
	service := NewService(pool)
	for range 2 {
		if corrected, err := service.CatchUp(t.Context(), log, always); corrected != 0 || err != nil {
			t.Errorf("%d corrected (%v), want none", corrected, err)
		}
	}
	if lines := strings.Count(logged.String(), "\n"); lines != 1 || !strings.Contains(logged.String(), "database.max_connections") {
		t.Errorf("%d lines are logged, want one that names the setting: %s", lines, logged.String())
	}
	h.want("m", "before at no place")
}

// Looking for what is left to correct reads the index of exactly that.
func TestLookingForWhatIsLeftReadsItsIndex(t *testing.T) {
	h := newHeld(t)
	conn, err := h.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = conn.Exec(context.Background(), `RESET enable_seqscan`) }()
	var plan strings.Builder
	rows, err := conn.Query(t.Context(), `EXPLAIN SELECT event_id, sent_at FROM message_search
		WHERE sequence IS NULL AND (sent_at, event_id) < (9223372036854775807, '') ORDER BY sent_at DESC, event_id DESC LIMIT 100`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line + "\n")
	}
	if !strings.Contains(plan.String(), "message_search_unchecked_idx") || strings.Contains(plan.String(), "Sort") {
		t.Errorf("the plan is\n%s", plan.String())
	}
}
