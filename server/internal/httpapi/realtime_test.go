package httpapi

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
)

/*
A new message says whom it names, by the rules the server notifies by, so that a
client need not have a copy of them to know that somebody was addressed.
*/
func TestALiveMessageSaysWhomItNames(t *testing.T) {
	for body, want := range map[string][]string{
		"**@Asha** and @juma, see `@nobody`": {"asha", "juma"},
		"hello":                              nil,
	} {
		content, _ := json.Marshal(map[string]string{"body": body})
		for kind, names := range map[events.Type][]string{
			events.TypeMessageSent: want, events.TypeMessageEdited: nil,
		} {
			frame, err := eventFrame(dbgen.Event{Type: string(kind), Content: content}, messageFiles{}, "")
			if err != nil {
				t.Fatal(err)
			}
			var payload struct {
				Mentions []string `json:"mentions"`
			}
			if err := json.Unmarshal(frame.Payload, &payload); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(payload.Mentions, names) {
				t.Errorf("a %s of %q names %q, want %q", kind, body, payload.Mentions, names)
			}
		}
	}
}
