package webhooks

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/delivery"
)

// oneDelivery is a queue of one, kept as the database keeps it.
type oneDelivery struct {
	Store

	mu           sync.Mutex
	job          dbgen.WebhookDelivery
	subscription dbgen.WebhookSubscription
	attempts     []dbgen.FinishWebhookAttemptParams
	sweeps       int

	claimPanics, sweepPanics, readPanics int
}

func (o *oneDelivery) ClaimWebhookDeliveries(context.Context, int32) ([]dbgen.WebhookDelivery, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.claimPanics > 0 {
		o.claimPanics--
		panic("a claim that cannot be read")
	}
	if o.job.State != "pending" || o.job.NextAttemptAt.After(time.Now()) {
		return nil, nil
	}
	o.job.State = "delivering"
	o.job.Attempts++
	return []dbgen.WebhookDelivery{o.job}, nil
}

func (o *oneDelivery) GetWebhookSubscription(context.Context, uuid.UUID) (dbgen.WebhookSubscription, error) {
	return o.subscription, nil
}

func (o *oneDelivery) GetEventByID(context.Context, string) (dbgen.Event, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.readPanics > 0 {
		o.readPanics--
		panic("an event that cannot be read")
	}
	return dbgen.Event{}, nil
}

func (o *oneDelivery) FinishWebhookAttempt(_ context.Context, attempt dbgen.FinishWebhookAttemptParams) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.attempts = append(o.attempts, attempt)
	o.job.State = attempt.State
	if attempt.NextAttemptAt != nil {
		o.job.NextAttemptAt = *attempt.NextAttemptAt
	}
	return nil
}

func (o *oneDelivery) ReleaseStaleWebhookDeliveries(context.Context, *time.Time) (int64, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sweeps++
	if o.sweepPanics > 0 {
		o.sweepPanics--
		panic("a sweep that fails")
	}
	return 0, nil
}

func (o *oneDelivery) PruneWebhookDeliveries(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func (o *oneDelivery) states() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	states := []string{}
	for _, each := range o.attempts {
		states = append(states, each.Outcome+", "+each.State)
	}
	return states
}

func newOneDelivery() *oneDelivery {
	event, subscription := "event-1", uuid.New()
	return &oneDelivery{
		job: dbgen.WebhookDelivery{
			ID: uuid.New(), SubscriptionID: &subscription, EventID: &event, Kind: "message.sent", State: "pending",
		},
		subscription: dbgen.WebhookSubscription{ID: subscription, State: "active"},
	}
}

func queueOf(store *oneDelivery, send func() delivery.Outcome) *Service {
	return New(store, Config{
		CanRead: func(context.Context, uuid.UUID, uuid.UUID) bool { return true },
		Send: func(context.Context, string, string, string, []byte, []byte) delivery.Outcome {
			return send()
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

/*
A delivery that panics is a try that failed: recorded, waited after, and made
again by the same worker. With one place in the pool, a worker or a place lost
to the panic would leave the second try unmade.
*/
func TestADeliveryThatPanicsIsRetried(t *testing.T) {
	for name, fails := range map[string]func(*oneDelivery, *int){
		"while sending": func(_ *oneDelivery, sendPanics *int) { *sendPanics = 1 },
		"before it":     func(o *oneDelivery, _ *int) { o.readPanics = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := newOneDelivery()
				sendPanics := 0
				fails(store, &sendPanics)
				service := queueOf(store, func() delivery.Outcome {
					if sendPanics > 0 {
						sendPanics--
						panic("an answer that cannot be read")
					}
					return delivery.Outcome{Delivered: true, Status: 200}
				})
				ctx, stop := context.WithCancel(context.Background())
				ended := make(chan struct{})
				go func() { defer close(ended); service.Run(ctx) }()

				time.Sleep(30 * time.Second)
				if got := store.states(); !slices.Equal(got, []string{"failed, pending"}) {
					t.Fatalf("after the panic: %q", got)
				}
				time.Sleep(time.Minute)
				if got := store.states(); !slices.Equal(got, []string{"failed, pending", "delivered, delivered"}) {
					t.Fatalf("a minute later: %q", got)
				}
				stop()
				<-ended
			})
		})
	}
}

// One that panics every time is given up on where any other would be.
func TestADeliveryThatAlwaysPanicsIsGivenUpOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newOneDelivery()
		store.job.Attempts = 11
		store.readPanics = 1
		service := queueOf(store, func() delivery.Outcome { return delivery.Outcome{Delivered: true} })
		ctx, stop := context.WithCancel(context.Background())
		ended := make(chan struct{})
		go func() { defer close(ended); service.Run(ctx) }()
		time.Sleep(time.Hour)
		if got := store.states(); !slices.Equal(got, []string{"failed, abandoned"}) {
			t.Errorf("the twelfth try: %q", got)
		}
		stop()
		<-ended
	})
}

// A pass that panics is missed; the next is made when it would have been.
func TestAPassThatPanicsIsFollowedByTheNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newOneDelivery()
		store.sweepPanics, store.claimPanics = 1, 3
		service := queueOf(store, func() delivery.Outcome { return delivery.Outcome{Delivered: true} })
		ctx, stop := context.WithCancel(context.Background())
		ended := make(chan struct{})
		go func() { defer close(ended); service.Run(ctx) }()

		time.Sleep(sweepInterval / 2)
		if store.mu.Lock(); store.sweeps != 1 {
			t.Errorf("%d sweeps before the interval was over; one that panics must wait for it", store.sweeps)
		}
		store.mu.Unlock()
		if got := store.states(); !slices.Equal(got, []string{"delivered, delivered"}) {
			t.Errorf("claiming did not go on after three panics: %q", got)
		}
		time.Sleep(sweepInterval)
		if store.mu.Lock(); store.sweeps != 2 {
			t.Errorf("%d sweeps after the interval, want the second", store.sweeps)
		}
		store.mu.Unlock()
		stop()
		<-ended
	})
}
