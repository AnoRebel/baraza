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
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

/*
A pressed notification is somebody asking to see something, and the window may
be hidden in the tray by then.
*/
func TestAPressedNotificationBringsUpTheWindow(t *testing.T) {
	about := notify.Target{Server: "https://a.example", Room: "r1", Message: "m1", Thread: "t1", Who: "me@a.example"}
	for _, c := range []struct {
		name    string
		target  notify.Target
		want    []string
		waiting *notify.Target
	}{
		{"about a message", about, []string{"shown", shell.EventOpenConversation}, &about},
		{"about an update", notify.Target{Update: true}, []string{"shown"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			notifier := notify.New(noPlatform{})
			var got []string
			opened(c.target, notifier,
				func() { got = append(got, "shown") },
				func(event string, _ ...any) bool {
					got = append(got, event)
					return true
				})
			waiting := notify.NewService(notifier).Opening()
			if !reflect.DeepEqual(got, c.want) || !reflect.DeepEqual(waiting, c.waiting) {
				t.Errorf("it did %v and left %+v, want %v and %+v", got, waiting, c.want, c.waiting)
			}
		})
	}
}

// Nowhere to show anything, which none of this needs.
type noPlatform struct{ notify.Platform }

func (noPlatform) OnNotificationResponse(func(notifications.NotificationResult)) {}

/*
Words typed in a notification either arrive or are kept, and it is said that they
did not: in a notification, or by opening the window if that cannot be shown.
*/
func TestAReplyThatIsNotSentKeepsItsWords(t *testing.T) {
	code := http.StatusCreated
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"id":"$sent"}`))
	}))
	defer server.Close()
	service := api.New()
	if _, err := service.UseServer(server.URL); err != nil {
		t.Fatal(err)
	}
	service.SignedInAs("me@a.example", "")

	target := notify.Target{Server: server.URL, Room: "r1", Message: "$m1", Thread: "$t1", Who: "me@a.example"}
	unsent := target
	unsent.Unsent = true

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
		{"marking as read refused", notify.ActionRead, http.StatusForbidden, nil, nil},
		{"marking as read where the baraza is too old for it", notify.ActionRead, http.StatusNotFound, nil,
			[]any{"The message wasn't marked as read", "Open the conversation to read it", target}},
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
			kept := service.UnsentReplies(target.Who, target.Room, target.Thread)
			if (len(kept) == 1 && kept[0].Text == "on my way") != (c.want != nil && c.kind == notify.ActionReply) {
				t.Errorf("it kept %+v", kept)
			}
			for _, reply := range kept {
				service.LetGoOfReplies([]string{reply.Token})
			}
		})
	}
}
