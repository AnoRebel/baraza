package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/AnoRebel/baraza/apps/desktop/internal/api"
	"github.com/AnoRebel/baraza/apps/desktop/internal/notify"
	"github.com/AnoRebel/baraza/apps/desktop/internal/shell"
)

/*
A pressed notification is somebody asking to see something, and the window may
be hidden in the tray by then.
*/
func TestAPressedNotificationBringsUpTheWindow(t *testing.T) {
	for _, c := range []struct {
		name   string
		target notify.Target
		want   []any
	}{
		{"about a message", notify.Target{Server: "https://a.example", Room: "r1", Message: "m1", Thread: "t1", Who: "me@a.example", Text: "yes"}, []any{
			"shown", shell.EventOpenConversation,
			map[string]string{"server": "https://a.example", "room": "r1", "message": "m1",
				"thread": "t1", "who": "me@a.example", "text": "yes"},
		}},
		{"about an update", notify.Target{Update: true}, []any{"shown"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []any
			opened(c.target,
				func() { got = append(got, "shown") },
				func(event string, data ...any) bool {
					got = append(append(got, event), data...)
					return true
				})
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("it did %v, want %v", got, c.want)
			}
		})
	}
}

/*
Words typed in a notification either arrive or come back: in a notification
that says they did not, or in the window if that cannot be shown.
*/
func TestAReplyThatIsNotSentKeepsItsWords(t *testing.T) {
	code := http.StatusCreated
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
	}))
	defer server.Close()
	service := api.New()
	if _, err := service.UseServer(server.URL); err != nil {
		t.Fatal(err)
	}
	service.SignedInAs("me@a.example")

	target := notify.Target{Server: server.URL, Room: "r1", Message: "$m1", Thread: "$t1", Who: "me@a.example"}
	unsent := target
	unsent.Text = "on my way"

	for _, c := range []struct {
		name   string
		kind   string
		code   int
		cannot error
		want   []any
	}{
		{"sent", notify.ActionReply, http.StatusCreated, nil, nil},
		{"refused", notify.ActionReply, http.StatusForbidden, nil,
			[]any{"Your reply wasn't sent", "Open the conversation to try again", unsent}},
		{"refused, and nothing can be shown", notify.ActionReply, http.StatusForbidden, errors.New("no notifications"),
			[]any{"Your reply wasn't sent", "Open the conversation to try again", unsent, "opened", unsent}},
		{"marking as read refused", notify.ActionRead, http.StatusNotFound, nil, nil},
		{"declining refused", notify.ActionDecline, http.StatusNotFound, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			code = c.code
			var got []any
			acted(notify.Action{Kind: c.kind, Text: "on my way", Target: target}, service,
				func(title, body string, target notify.Target) error {
					got = append(got, title, body, target)
					return c.cannot
				},
				func(target notify.Target) { got = append(got, "opened", target) })
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("it did %v, want %v", got, c.want)
			}
		})
	}
}
