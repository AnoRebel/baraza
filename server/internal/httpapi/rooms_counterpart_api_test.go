package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

/*
A conversation between two names the other person, so their picture can be
shown beside it; a channel and a conversation among several name nobody.
*/
func TestADirectConversationNamesTheOtherPerson(t *testing.T) {
	handler := newTestAPI(t)
	admin := completeSetup(t, handler)
	amina := registerAndSignIn(t, handler, "amina")
	juma := registerAndSignIn(t, handler, "juma")
	registerAndSignIn(t, handler, "chausiku")

	pair := decode(t, mustCall(t, handler, http.MethodPost, "/api/direct",
		map[string]any{"usernames": []string{"juma"}}, amina, http.StatusOK))["id"].(string)
	group := decode(t, mustCall(t, handler, http.MethodPost, "/api/direct",
		map[string]any{"usernames": []string{"juma", "chausiku"}}, amina, http.StatusOK))["id"].(string)
	channel := makeRoom(t, handler, admin, "general", "public")

	counterparts := func(token string) map[string]string {
		var rooms []map[string]any
		decodeInto(t, mustCall(t, handler, http.MethodGet, "/api/rooms", nil, token, http.StatusOK), &rooms)
		found := map[string]string{}
		for _, room := range rooms {
			counterpart, _ := room["counterpart"].(string)
			found[room["id"].(string)] = counterpart
		}
		return found
	}

	mine := counterparts(amina)
	if !strings.HasPrefix(mine[pair], "juma@") {
		t.Errorf("amina's conversation with juma names %q", mine[pair])
	}
	if mine[group] != "" || mine[channel] != "" {
		t.Errorf("a group or channel named somebody: group %q, channel %q", mine[group], mine[channel])
	}
	if theirs := counterparts(juma)[pair]; !strings.HasPrefix(theirs, "amina@") {
		t.Errorf("juma's conversation with amina names %q", theirs)
	}
}

/*
A direct conversation is called by the others in it, and by what they are called
now: never by the reader's own name, which it is stored with.
*/
func TestADirectConversationIsCalledByTheOthers(t *testing.T) {
	handler := newTestAPI(t)
	completeSetup(t, handler)
	amina := registerAndSignIn(t, handler, "amina")
	juma := registerAndSignIn(t, handler, "juma")
	registerAndSignIn(t, handler, "chausiku")

	open := func(others ...string) map[string]any {
		return decode(t, mustCall(t, handler, http.MethodPost, "/api/direct",
			map[string]any{"usernames": others}, amina, http.StatusOK))
	}
	pair, group := open("juma"), open("juma", "chausiku")
	if pair["name"] != "juma" || group["name"] != "chausiku, juma" {
		t.Errorf("opened as %q and %q", pair["name"], group["name"])
	}

	// Both take a new name, which the conversation was not made with.
	for token, name := range map[string]string{amina: "Amina Salehe", juma: "Juma Ali"} {
		mustCall(t, handler, http.MethodPut, "/api/me/display-name",
			map[string]any{"displayName": name}, token, http.StatusOK)
	}
	for reader, want := range map[string]map[string]string{
		amina: {"pair": "Juma Ali", "group": "chausiku, Juma Ali"},
		juma:  {"pair": "Amina Salehe", "group": "Amina Salehe, chausiku"},
	} {
		for _, path := range []string{"/api/rooms", "/api/direct"} {
			var rooms []map[string]any
			decodeInto(t, mustCall(t, handler, http.MethodGet, path, nil, reader, http.StatusOK), &rooms)
			names := map[any]any{}
			for _, room := range rooms {
				names[room["id"]] = room["name"]
			}
			if names[pair["id"]] != want["pair"] || names[group["id"]] != want["group"] {
				t.Errorf("%s calls them %q and %q, not %v", path, names[pair["id"]], names[group["id"]], want)
			}
		}
		one := decode(t, mustCall(t, handler, http.MethodGet, "/api/rooms/"+pair["id"].(string), nil, reader, http.StatusOK))
		if one["name"] != want["pair"] {
			t.Errorf("opened, it is called %q, not %q", one["name"], want["pair"])
		}
	}
}
