package events_test

import (
	"testing"

	"github.com/AnoRebel/baraza/server/internal/events"
)

func TestContentIsReadByItsExactKeys(t *testing.T) {
	type file struct {
		Digest string `json:"sha256"`
	}
	for content, want := range map[string]string{
		`{"body":"shown","Body":"other"}`: "shown",
		`{"Body":"other","body":"shown"}`: "shown",
		`{"body":"shown","Body":5}`:       "shown",
		`{"Body":"other"}`:                "",
		`{"body":"first","body":"last"}`:  "last",
	} {
		var read struct {
			Body string `json:"body"`
		}
		if err := events.ReadContent([]byte(content), &read); err != nil || read.Body != want {
			t.Errorf("%s reads as %q (%v), want %q", content, read.Body, err, want)
		}
	}

	var nested struct {
		Files []file `json:"attachments"`
	}
	if err := events.ReadContent([]byte(`{"attachments":[{"sha256":"shown","SHA256":"other"}]}`), &nested); err != nil ||
		len(nested.Files) != 1 || nested.Files[0].Digest != "shown" {
		t.Errorf("a file inside reads as %+v (%v)", nested.Files, err)
	}
}
