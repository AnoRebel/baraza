package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/coder/websocket"
)

/*
A conversation's notifications go once it is in front of somebody, and not when
it is only marked as read: that also happens as messages arrive in a window
beside the one being used.
*/
func TestNotificationsGoWhenTheirConversationIsInFront(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	service := New()
	if _, err := service.UseServer(server.URL); err != nil {
		t.Fatal(err)
	}
	var opened []string
	OnOpened(service, func(at, room, thread string) {
		if at != server.URL {
			t.Errorf("it was said of %q", at)
		}
		opened = append(opened, room+"/"+thread)
	})
	bridge := NewLiveBridge(service, func(string, ...any) bool { return true }, nil)
	looking := func(room string) {
		// It has no connection, which does not matter here.
		_ = bridge.Send(json.RawMessage(`{"action":"viewing","room":"` + room + `"}`))
	}
	post := func(path string) {
		_, _ = service.Send(t.Context(), Request{Method: http.MethodPost, Path: path, As: "me@one.test"})
	}
	service.SignedInAs("me@one.test", "")

	for _, step := range []struct {
		name string
		do   func()
		want []string
	}{
		{"opened", func() { looking("r1") }, []string{"r1/"}},
		{"a thread read in it", func() { post("/api/rooms/r1/threads/$t1/read") }, []string{"r1/$t1"}},
		{"another window in front", func() { looking("") }, nil},
		{"read as they arrive", func() { post("/api/rooms/r1/read") }, nil},
		{"and in the thread", func() { post("/api/rooms/r1/threads/$t1/read") }, nil},
		{"in front again", func() { looking("r1") }, []string{"r1/", "r1/$t1"}},
		{"and again, the thread not read since", func() { looking("r1") }, []string{"r1/"}},
		{"something else said", func() { _ = bridge.Send(json.RawMessage(`{"action":"ping","room":"r1"}`)) }, nil},
	} {
		opened = nil
		step.do()
		if !slices.Equal(opened, step.want) {
			t.Errorf("%s: %q, want %q", step.name, opened, step.want)
		}
	}
}

/*
Nothing is shown about what somebody is reading, on the baraza they are reading
it on. A thread of it may be open or not, which the interface says a moment
later.
*/
func TestNothingIsShownForWhatIsInFront(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		for err == nil {
			_, _, err = conn.Read(r.Context())
		}
	}))
	defer server.Close()
	bridge, spy := bridgeWith(t, "me@example.test")
	if _, err := bridge.service.UseServer(server.URL); err != nil {
		t.Fatal(err)
	}
	if err := bridge.Connect(); err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	in := func(at, room, thread string) (int, bool) {
		spy.shown = nil
		bridge.notify(at, messageFrame("someone@example.test", "hello", func(frame map[string]any) {
			frame["roomId"], frame["room"] = room, directRoom
			if thread != "" {
				payload, _ := frame["payload"].(map[string]any)
				payload["threadRoot"] = thread
			}
		}))
		return len(spy.shown), len(spy.shown) == 1 && spy.shown[0].how.Beside
	}
	if shown, beside := in(server.URL, "r1", ""); shown != 1 || beside {
		t.Error("nothing was in front, and it was not shown")
	}
	if err := bridge.Send(json.RawMessage(`{"action":"viewing","room":"r1"}`)); err != nil {
		t.Fatal(err)
	}
	if shown, _ := in(server.URL, "r1", ""); shown != 0 {
		t.Error("what is in front was shown")
	}
	if shown, beside := in(server.URL, "r1", "$t"); shown != 1 || !beside {
		t.Error("a thread beside it was not shown as one")
	}
	if shown, beside := in(server.URL, "r2", "$t"); shown != 1 || beside {
		t.Error("another conversation was not shown")
	}
	if shown, _ := in("https://other.example", "r1", ""); shown != 1 {
		t.Error("the same name on another baraza was not shown")
	}
	// The window is not in use any more, whatever the interface said last.
	LookAway(bridge.service)
	if shown, _ := in(server.URL, "r1", ""); shown != 1 {
		t.Error("with the window left it was still thought to be in front")
	}
	if err := bridge.Send(json.RawMessage(`{"action":"viewing","room":"r1"}`)); err != nil {
		t.Fatal(err)
	}
	if shown, _ := in(server.URL, "r1", ""); shown != 0 {
		t.Error("in use again, what is in front was shown")
	}
	// The interface says again what is in front once it is connected again,
	// and says nothing if by then nothing is.
	if err := bridge.Connect(); err != nil {
		t.Fatal(err)
	}
	if shown, _ := in(server.URL, "r1", ""); shown != 1 {
		t.Error("connected again, it is still thought to be in front")
	}
}
