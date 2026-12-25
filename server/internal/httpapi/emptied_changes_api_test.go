package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/events"
)

// saidNowhere fails if any of the words can still be read: in the log, in what
// a message offers, or in anything the conversation answers with.
func saidNowhere(t *testing.T, handler http.Handler, token, room, message string, words ...string) {
	t.Helper()
	for _, word := range words {
		if held := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1 AND content::text LIKE '%' || $2 || '%'", room, word); held != 0 {
			t.Errorf("%d events still say %q", held, word)
		}
		if held := countOf(t, "SELECT count(*) FROM message_interactions WHERE event_id = $1 AND body LIKE '%' || $2 || '%'", message, word); held != 0 {
			t.Errorf("what the message offers still says %q", word)
		}
		for _, path := range []string{"/timeline", "/messages", "/messages?around=" + message} {
			answer := call(t, handler, http.MethodGet, "/api/rooms/"+room+path, nil, token)
			if answer.Code != http.StatusOK {
				t.Errorf("%s answers %d", path, answer.Code)
			}
			if strings.Contains(answer.Body.String(), word) {
				t.Errorf("%s still answers with %q", path, word)
			}
		}
		if found := searchHits(t, handler, token, word); len(found) != 0 {
			t.Errorf("search finds %q in %v", word, found)
		}
	}
	if open := countOf(t, `SELECT count(*) FROM events WHERE room_id = $1
		AND type IN ('message.edited', 'message.updated') AND redacted_at IS NULL`, room); open != 0 {
		t.Errorf("%d changes are not marked as emptied", open)
	}
}

/*
What a message was changed to goes when the message does, whichever way it
goes, and the changes keep their places in the log.
*/
func TestTheWordsOfAnEditGoWithItsMessage(t *testing.T) {
	handler, services := newTestAPIWithServices(t)
	owner := completeSetup(t, handler)

	changed := func(t *testing.T, room string) string {
		t.Helper()
		message := sendMessage(t, handler, owner, room, "firstwording")
		editMessage(t, handler, owner, room, message, "secondwording")
		editMessage(t, handler, owner, room, message, "thirdwording")
		mustCall(t, handler, http.MethodPut, "/api/rooms/"+room+"/messages/"+message+"/controls",
			map[string]any{"version": 0, "body": "fourthwording"}, owner, http.StatusOK)
		return message
	}

	t.Run("deleted here", func(t *testing.T) {
		room := makeRoom(t, handler, owner, "deleted", "public")
		message := changed(t, room)
		kept := sendMessage(t, handler, owner, room, "untouchedwording")
		editMessage(t, handler, owner, room, kept, "keptwording")
		before := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", room)

		mustCall(t, handler, http.MethodDelete, "/api/rooms/"+room+"/messages/"+message, nil, owner, http.StatusCreated)

		if after := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", room); after != before+1 {
			t.Errorf("%d events became %d, want the deletion added and nothing gone", before, after)
		}
		if page := mustCall(t, handler, http.MethodGet, "/api/rooms/"+room+"/messages", nil, owner, http.StatusOK).Body.String(); !strings.Contains(page, "keptwording") {
			t.Error("another message's edit went too")
		}
		mustCall(t, handler, http.MethodDelete, "/api/rooms/"+room+"/messages/"+kept, nil, owner, http.StatusCreated)
		saidNowhere(t, handler, owner, room, message, "firstwording", "secondwording", "thirdwording", "fourthwording", "keptwording")

		// Its author writing to it afterwards puts nothing back.
		editMessage(t, handler, owner, room, message, "latewording")
		saidNowhere(t, handler, owner, room, message, "latewording")
	})

	t.Run("expired", func(t *testing.T) {
		room := makeRoom(t, handler, owner, "expired", "public")
		message := changed(t, room)
		setLifetime(t, handler, owner, room, message, "after_sending", 3600)
		ageLifetimes(t, room, "2 hours")
		if removed, err := services.Moderation.ExpireLifetimes(t.Context(), 100, nil); err != nil || removed != 1 {
			t.Fatalf("%d messages expired (%v), want 1", removed, err)
		}
		saidNowhere(t, handler, owner, room, message, "firstwording", "secondwording", "thirdwording", "fourthwording")
	})
}

// And when a room's home deletes it, on the servers that hold a copy.
func TestTheWordsOfAnEditGoWhenTheHomeDeletesItsMessage(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	room, token := replicaOf(t, handler, peer)
	message := messageFrom(t, peer, 100)
	edit := eventOf(t, peer, message.Room, 101, events.TypeMessageEdited, map[string]any{"replaces": message.ID, "body": "secondwording"})
	update := eventOf(t, peer, message.Room, 102, events.TypeMessageUpdated, map[string]any{"updates": message.ID, "body": "thirdwording", "version": 1})
	deliver(t, handler, peer, message, edit, update)
	deliver(t, handler, peer, eventOf(t, peer, message.Room, 103, events.TypeMessageDeleted, map[string]any{"redacts": message.ID}))
	saidNowhere(t, handler, token, room, message.ID, "from afar", "secondwording", "thirdwording")

	deliver(t, handler, peer, message, edit, update,
		eventOf(t, peer, message.Room, 104, events.TypeMessageEdited, map[string]any{"replaces": message.ID, "body": "latewording"}))
	saidNowhere(t, handler, token, room, message.ID, "from afar", "secondwording", "thirdwording", "latewording")
}
