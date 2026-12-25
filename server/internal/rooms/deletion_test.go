package rooms_test

import (
	"context"
	"strconv"
	"sync"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
)

/*
A deletion and its event are written together, whoever deletes, and nobody is
told of one that was not.
*/
func TestADeletionIsWrittenWholeOrNotAtAll(t *testing.T) {
	service, queries, pool := newTestService(t)
	ctx := context.Background()
	author := makeUser(t, queries, "amina")
	room := makeRoom(t, service, author.ID, "general")
	root, err := service.SendMessage(ctx, room.ID, author.ID, "a question", "")
	if err != nil {
		t.Fatal(err)
	}
	told := 0
	service.OnAppended(func(context.Context, dbgen.Event) { told++ })

	for name, remove := range map[string]func(string) (dbgen.Event, error){
		"by its author":    func(id string) (dbgen.Event, error) { return service.DeleteMessage(ctx, room.ID, author.ID, id, false) },
		"with its program": func(id string) (dbgen.Event, error) { return service.RemoveAsOperator(ctx, id, author) },
	} {
		t.Run(name, func(t *testing.T) {
			reply, err := service.ReplyInThread(ctx, room.ID, author.ID, root.ID, "still here", "")
			if err != nil {
				t.Fatal(err)
			}
			for _, statement := range []string{
				`CREATE OR REPLACE FUNCTION refuse_for_test() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'refused for the test'; END $$ LANGUAGE plpgsql`,
				`CREATE OR REPLACE TRIGGER refuse_for_test BEFORE INSERT OR UPDATE ON events FOR EACH ROW
					WHEN (NEW.id = '` + reply.ID + `') EXECUTE FUNCTION refuse_for_test()`,
			} {
				if _, err := pool.Exec(ctx, statement); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() { _, _ = pool.Exec(ctx, "DROP FUNCTION IF EXISTS refuse_for_test CASCADE") })
			before, _ := queries.LatestRoomSequence(ctx, room.ID)
			told = 0

			if _, err := remove(reply.ID); err == nil {
				t.Fatal("a deletion the database refused was reported as done")
			}
			held, err := queries.GetEventByID(ctx, reply.ID)
			if err != nil || held.RedactedAt != nil {
				t.Errorf("the message is no longer whole (%v)", err)
			}
			if after, _ := queries.LatestRoomSequence(ctx, room.ID); after != before || told != 0 {
				t.Errorf("a deletion that failed wrote %d events and told of %d", after-before, told)
			}

			if _, err := pool.Exec(ctx, "DROP FUNCTION refuse_for_test CASCADE"); err != nil {
				t.Fatal(err)
			}
			deletion, err := remove(reply.ID)
			if err != nil {
				t.Fatal(err)
			}
			if held, _ := queries.GetEventByID(ctx, reply.ID); held.RedactedAt == nil || told != 1 {
				t.Errorf("deleted, the message is emptied: %v, and %d were told of, want one", held.RedactedAt != nil, told)
			}
			if deletion.ThreadRootID == nil || *deletion.ThreadRootID != root.ID {
				t.Error("the deletion of a reply is not in its thread")
			}
		})
	}
}

// Whichever comes second waits for the first, and neither waits for ever.
func TestAnEditAndADeletionAtOnce(t *testing.T) {
	service, queries, pool := newTestService(t)
	ctx := context.Background()
	author := makeUser(t, queries, "amina")
	room := makeRoom(t, service, author.ID, "general")

	for round := range 25 {
		message, err := service.SendMessage(ctx, room.ID, author.ID, "wording", "")
		if err != nil {
			t.Fatal(err)
		}
		var working sync.WaitGroup
		for n := range 3 {
			working.Go(func() {
				if _, err := service.EditMessage(ctx, room.ID, author.ID, message.ID, "wording "+strconv.Itoa(n)); err != nil {
					t.Errorf("round %d: editing: %v", round, err)
				}
			})
		}
		for range 2 {
			working.Go(func() {
				if _, err := service.DeleteMessage(ctx, room.ID, author.ID, message.ID, false); err != nil {
					t.Errorf("round %d: deleting: %v", round, err)
				}
			})
		}
		working.Wait()
	}

	var left int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM events WHERE content::text LIKE '%wording%'").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d events still hold what was said (%v)", left, err)
	}
}
