package rooms_test

import (
	"context"
	"testing"
	"time"
	"uuid"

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
	failing, err := service.Schedule(ctx, first.ID, amina.ID, "Habari", []uuid.UUID{}, "", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Schedule(ctx, second.ID, juma.ID, "Karibu", []uuid.UUID{}, "", time.Now().Add(time.Hour)); err != nil {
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
