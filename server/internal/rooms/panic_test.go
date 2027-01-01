package rooms_test

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

/*
One scheduled message that panics is recorded as not sent, as one that is
refused is, and the others of its pass go out.
*/
func TestAScheduledMessageThatPanicsDoesNotHoldUpTheRest(t *testing.T) {
	service, queries, pool := newTestService(t)
	ctx := context.Background()
	amina, juma := makeUser(t, queries, "amina"), makeUser(t, queries, "juma")
	first, second := makeRoom(t, service, amina.ID, "first"), makeRoom(t, service, juma.ID, "second")
	failing, err := service.Schedule(ctx, first.ID, amina.ID, "Habari", nil, []uuid.UUID{}, "", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Schedule(ctx, second.ID, juma.ID, "Karibu", nil, []uuid.UUID{}, "", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE scheduled_messages SET send_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}

	sent, err := service.DeliverDue(ctx, 50, rooms.ScheduledDelivery{
		MayPost: func(_ context.Context, _, sender uuid.UUID) error {
			if sender == amina.ID {
				panic("permissions that cannot be read")
			}
			return nil
		},
	}, dbtest.Logger())
	if err != nil || sent != 1 {
		t.Errorf("sent %d, %v; want the other one", sent, err)
	}
	var reason string
	if err := pool.QueryRow(ctx, `SELECT failed_reason FROM scheduled_messages WHERE id = $1`, failing.ID).Scan(&reason); err != nil || reason == "" {
		t.Errorf("the one that failed says %q, %v; its sender is to see that it did not go", reason, err)
	}
}

/*
What goes wrong once the message is in the conversation does not make it one that
was not sent: its writer would write it again. The others are told of it, too.
*/
func TestAScheduledMessageWhoseFilesPanicIsStillSent(t *testing.T) {
	service, queries, pool := newTestService(t)
	ctx := context.Background()
	amina := makeUser(t, queries, "amina")
	room := makeRoom(t, service, amina.ID, "files")
	row, err := service.Schedule(ctx, room.ID, amina.ID, "Habari", nil, []uuid.UUID{uuid.New()}, "", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE scheduled_messages SET send_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}

	told := 0
	sent, err := service.DeliverDue(ctx, 50, rooms.ScheduledDelivery{
		Bind: func(context.Context, string, uuid.UUID, uuid.UUID, []uuid.UUID) (int64, error) {
			panic("files that cannot be tied to it")
		},
		Sent: func(context.Context, dbgen.Event, dbgen.ScheduledMessage) { told++ },
	}, dbtest.Logger())
	if err != nil || sent != 1 || told != 1 {
		t.Errorf("sent %d, told of %d, %v; want one of each", sent, told, err)
	}
	var recorded bool
	if err := pool.QueryRow(ctx, `SELECT sent_event_id IS NOT NULL AND failed_reason = '' FROM scheduled_messages WHERE id = $1`, row.ID).Scan(&recorded); err != nil || !recorded {
		t.Errorf("recorded as sent: %v, %v", recorded, err)
	}
}
