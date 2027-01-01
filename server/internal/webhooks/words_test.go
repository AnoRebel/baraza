package webhooks

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// One without words is shown to the person choosing as its key, dots and all.
func TestEveryEventTypeHasWordsInTheInterface(t *testing.T) {
	for _, language := range []string{"en", "sw"} {
		raw, err := os.ReadFile("../../../packages/ui/locales/" + language + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var words struct {
			Integrations struct {
				EventDescriptions map[string]string `json:"eventDescriptions"`
				EventGroups       map[string]string `json:"eventGroups"`
			} `json:"integrations"`
		}
		if err := json.Unmarshal(raw, &words); err != nil {
			t.Fatal(err)
		}
		for _, kind := range Catalogue {
			if words.Integrations.EventDescriptions[strings.ReplaceAll(kind.Name, ".", "_")] == "" {
				t.Errorf("%s has no words for %s", language, kind.Name)
			}
			if words.Integrations.EventGroups[kind.Group] == "" {
				t.Errorf("%s has no words for the group %s", language, kind.Group)
			}
		}
	}
}
