package realtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"github.com/coder/websocket"
)

// failingPresence panics when a connection says it is still there.
type failingPresence struct{ gone chan uuid.UUID }

func (failingPresence) Connected(context.Context, uuid.UUID) error { return nil }
func (failingPresence) Touch(context.Context, uuid.UUID) error     { panic("presence cannot be read") }
func (f failingPresence) Disconnected(_ context.Context, person uuid.UUID) error {
	f.gone <- person
	return nil
}

/*
A connection whose writer panics is closed as on any error: its client is told,
so that it connects again, and nobody is left present with nothing reaching them.
*/
func TestAWriterThatPanicsClosesOnlyItsConnection(t *testing.T) {
	hub := NewHub(newStubMembership(), discardLogger())
	presence := failingPresence{gone: make(chan uuid.UUID, 1)}
	server := NewServer(hub, nil, presence, 20*time.Millisecond, discardLogger())
	person := uuid.New()
	listener := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = server.Handle(w, r, NewConnection(person), nil)
	}))
	defer listener.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	socket, _, err := websocket.Dial(ctx, listener.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	for err == nil {
		_, _, err = socket.Read(ctx)
	}
	if ctx.Err() != nil {
		t.Fatal("the client was left waiting on a connection nothing writes to")
	}
	select {
	case left := <-presence.gone:
		if left != person {
			t.Errorf("%s was said to be gone, not %s", left, person)
		}
	case <-ctx.Done():
		t.Fatal("the person is still said to be connected")
	}
	if held := hub.Count(); held != 0 {
		t.Errorf("the hub still holds %d connections", held)
	}
}
