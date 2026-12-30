package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/AnoRebel/baraza/server/internal/settings"
)

/*
What one person's queue of call frames cannot pass on is left out, and the next
is still taken: the queue is kept for as long as the server runs.
*/
func TestACallFrameThatPanicsDoesNotEndTheQueue(t *testing.T) {
	var out bytes.Buffer
	// Without settings or keys, every delivery panics.
	server := &Server{log: slog.New(slog.NewTextHandler(&out, nil))}
	queue := make(chan remoteDelivery, 2)
	queue <- remoteDelivery{peer: "elsewhere.example"}
	queue <- remoteDelivery{peer: "elsewhere.example"}
	close(queue)

	server.deliverRemotely(queue)
	if panics := strings.Count(out.String(), "background work panicked"); panics != 2 {
		t.Errorf("%d of two deliveries were tried: %s", panics, out.String())
	}
}

// A sweep that panics is made again at its usual time.
func TestACallSweepThatPanicsIsMadeAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		// Settings with nothing behind them cannot be read.
		server := &Server{log: slog.New(slog.NewTextHandler(&out, nil)), settings: &settings.Service{}}
		ctx, cancel := context.WithTimeout(t.Context(), 2*callSweepInterval+time.Second)
		defer cancel()
		server.sweepCallsPeriodically(ctx)
		if panics := strings.Count(out.String(), "background work panicked"); panics != 2 {
			t.Errorf("%d of two sweeps were made: %s", panics, out.String())
		}
	})
}
