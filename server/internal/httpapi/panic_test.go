package httpapi

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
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
