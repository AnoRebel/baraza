package rooms_test

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/moderation"
)

/*
TestAnEditIsEmptiedBesideADeletionOfItsMessage empties a moderator's edit while
the message it changed is being deleted, which empties the edit from the message
it holds. Whoever empties the edit waits for the message before touching the
edit, so neither waits for the other for good.
*/
func TestAnEditIsEmptiedBesideADeletionOfItsMessage(t *testing.T) {
	service, queries, pool := newTestService(t)
	for name, empty := range map[string]func(ctx context.Context, moderator uuid.UUID, room uuid.UUID, edit string) error{
		"the moderator is erased": func(ctx context.Context, moderator, _ uuid.UUID, _ string) error {
			_, err := service.Erase(ctx, moderator)
			return err
		},
		"the edit is deleted": func(ctx context.Context, moderator, room uuid.UUID, edit string) error {
			_, err := service.DeleteMessage(ctx, room, moderator, edit, true)
			return err
		},
		"the edit expires before its message": func(ctx context.Context, _, _ uuid.UUID, edit string) error {
			if _, err := pool.Exec(ctx, `UPDATE events SET created_at = 1 WHERE id = $1`, edit); err != nil {
				return err
			}
			_, err := queries.ExpireEvents(ctx, dbgen.ExpireEventsParams{DefaultSeconds: 3600, BatchSize: 100})
			return err
		},
		"the edit has a lifetime of its own": func(ctx context.Context, moderator, room uuid.UUID, edit string) error {
			seconds, due := int32(1), time.Now().Add(-time.Hour)
			if _, err := queries.SetMessageLifetime(ctx, dbgen.SetMessageLifetimeParams{
				EventID: edit, RoomID: room, SenderID: &moderator,
				Kind: string(moderation.LifetimeAfterSending), Seconds: &seconds, ExpiresAt: &due,
			}); err != nil {
				return err
			}
			_, err := queries.ExpireMessagesByLifetime(ctx, 100)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			author, moderator := makeUser(t, queries, "a"+uuid.New().String()[24:]), makeUser(t, queries, "m"+uuid.New().String()[24:])
			room := makeRoom(t, service, author.ID, "r"+uuid.New().String()[24:])
			if err := service.Join(ctx, room.ID, moderator.ID); err != nil {
				t.Fatal(err)
			}
			message, err := service.SendMessage(ctx, room.ID, author.ID, "as said", "")
			if err != nil {
				t.Fatal(err)
			}
			edit, err := service.EditMessageAs(ctx, room.ID, moderator.ID, message.ID, "as changed", true)
			if err != nil {
				t.Fatal(err)
			}

			deletion, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = deletion.Rollback(context.Background()) }()
			if _, err := deletion.Exec(ctx, `SELECT 1 FROM events WHERE id = $1 FOR NO KEY UPDATE`, message.ID); err != nil {
				t.Fatal(err)
			}
			emptied := make(chan error, 1)
			go func() { emptied <- empty(ctx, moderator.ID, room.ID, edit.ID) }()
			waitForALock(t, pool)
			if _, err := deletion.Exec(ctx, `UPDATE events SET content = '{}', redacted_at = NOW() WHERE id = $1`, message.ID); err != nil {
				t.Errorf("the deletion: %v", err)
			}
			if err := deletion.Commit(ctx); err != nil {
				t.Errorf("the deletion: %v", err)
			}
			if err := <-emptied; err != nil {
				t.Errorf("beside it: %v", err)
			}
			var left int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE id IN ($1, $2) AND redacted_at IS NULL`,
				message.ID, edit.ID).Scan(&left); err != nil || left != 0 {
				t.Errorf("%d of the message and its edit are left (%v)", left, err)
			}
		})
	}
}

func waitForALock(t *testing.T, pool *db.Pool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var waiting bool
		if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
	}
	t.Fatal("nothing waited")
}
