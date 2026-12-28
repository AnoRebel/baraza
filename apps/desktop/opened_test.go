package main

import (
	"reflect"
	"testing"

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
		{"about a message", notify.Target{Server: "https://a.example", Room: "r1", Message: "m1"}, []any{
			"shown", shell.EventOpenConversation,
			map[string]string{"server": "https://a.example", "room": "r1", "message": "m1"},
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
