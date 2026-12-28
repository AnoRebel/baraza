package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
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
		_, _ = service.Send(t.Context(), Request{Method: http.MethodPost, Path: path})
	}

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
