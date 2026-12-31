package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/httpapi"
)

// foundOnly fails unless a search for each of the words to find gives the
// message alone, and one for each of the others gives nothing.
func foundOnly(t *testing.T, handler http.Handler, token, message string, found, missing []string) {
	t.Helper()
	for _, word := range found {
		if hits := searchHits(t, handler, token, word); len(hits) != 1 || hits[0] != message {
			t.Errorf("a search for %q finds %v, want %s", word, hits, message)
		}
	}
	for _, word := range missing {
		if hits := searchHits(t, handler, token, word); len(hits) != 0 {
			t.Errorf("a search for %q finds %v, want nothing", word, hits)
		}
	}
}

/*
Search holds a message as its conversation shows it: a word the operator's
filter masked is not found, those around it are, and what is quoted is masked.
*/
func TestSearchHoldsAMessageAsTheFilterLeftIt(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	room := makeRoom(t, handler, owner, "general", "public")
	configureFilter(t, handler, owner, "matusi", "mask")

	check := func(t *testing.T, message, before, after string) {
		t.Helper()
		foundOnly(t, handler, owner, message, []string{before, after}, []string{"matusi"})
		for _, hit := range searchFor(t, handler, owner, before) {
			if strings.Contains(hit.Body+hit.Highlighted, "matusi") || !strings.Contains(hit.Body, "*") {
				t.Errorf("search quotes %q, highlighted %q", hit.Body, hit.Highlighted)
			}
		}
	}

	message := sendMessage(t, handler, owner, room, "kwanza matusi mwisho")
	check(t, message, "kwanza", "mwisho")

	t.Run("a reply in a thread", func(t *testing.T) {
		reply := mustCall(t, handler, http.MethodPost, "/api/rooms/"+room+"/threads/"+message+"/replies",
			map[string]string{"body": "tatu matusi nne"}, owner, http.StatusCreated)
		check(t, decode(t, reply)["id"].(string), "tatu", "nne")
	})

	t.Run("a program's message", func(t *testing.T) {
		hook := createIncoming(t, handler, owner, room, "Build server")["token"].(string)
		posted := postThrough(t, handler, hook, map[string]any{"text": "saba matusi nane"})
		check(t, decode(t, posted)["id"].(string), "saba", "nane")
	})

	t.Run("an edit", func(t *testing.T) {
		editMessage(t, handler, owner, room, message, "tano matusi sita")
		check(t, message, "tano", "sita")
		foundOnly(t, handler, owner, message, nil, []string{"kwanza", "mwisho"})
	})
}

// What a message is found by follows each change of it.
func TestSearchFollowsTheChangesOfAMessage(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	room := makeRoom(t, handler, owner, "general", "public")
	message := sendMessage(t, handler, owner, room, "firstwording")

	editMessage(t, handler, owner, room, message, "**secondwording**")
	foundOnly(t, handler, owner, message, []string{"secondwording"}, []string{"firstwording"})
	if hits := searchFor(t, handler, owner, "secondwording"); len(hits) != 1 || hits[0].Body != "secondwording" {
		t.Errorf("search quotes an edit as %+v, want its words alone", hits)
	}

	controls := "/api/rooms/" + room + "/messages/" + message + "/controls"
	mustCall(t, handler, http.MethodPut, controls, map[string]any{"version": 0, "body": "thirdwording"}, owner, http.StatusOK)
	foundOnly(t, handler, owner, message, []string{"thirdwording"}, []string{"firstwording", "secondwording"})
}

/*
A message with nothing to find it by is found once an edit gives it words: one
of nothing but files, or one whose row was never written.
*/
func TestAnEditMakesAMessageWithoutWordsFindable(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	room := makeRoom(t, handler, owner, "general", "public")
	file := uploadedIDOf(t, handler, owner, room, "kept.png", realPNG(t))
	message := sendFiles(t, handler, owner, room, "", file).ID
	if held := countOf(t, "SELECT count(*) FROM message_search"); held != 0 {
		t.Fatalf("search holds %d messages, want none with only a file", held)
	}

	editMessage(t, handler, owner, room, message, "captioned")
	foundOnly(t, handler, owner, message, []string{"captioned"}, nil)
}

// An edit and an update from another baraza change what is found here, and one
// to nothing leaves nothing to find.
func TestSearchFollowsChangesFromAnotherBaraza(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	_, token := replicaOf(t, handler, peer)
	message := messageFrom(t, peer, 100)
	change := func(sequence int64, kind events.Type, content map[string]any) events.Event {
		return eventOf(t, peer, message.Room, sequence, kind, content)
	}

	deliver(t, handler, peer, message)
	foundOnly(t, handler, token, message.ID, []string{"afar"}, nil)

	deliver(t, handler, peer, change(101, events.TypeMessageEdited, map[string]any{"replaces": message.ID, "body": "secondwording"}))
	foundOnly(t, handler, token, message.ID, []string{"secondwording"}, []string{"afar"})

	// Both in one delivery: the later one stands.
	deliver(t, handler, peer,
		change(102, events.TypeMessageEdited, map[string]any{"replaces": message.ID, "body": "thirdwording"}),
		change(103, events.TypeMessageUpdated, map[string]any{"updates": message.ID, "body": "fourthwording", "version": 1}))
	foundOnly(t, handler, token, message.ID, []string{"fourthwording"}, []string{"secondwording", "thirdwording"})

	deliver(t, handler, peer, change(104, events.TypeMessageEdited, map[string]any{"replaces": message.ID, "body": ""}))
	foundOnly(t, handler, token, message.ID, nil, []string{"afar", "secondwording", "thirdwording", "fourthwording"})
	if held := countOf(t, "SELECT count(*) FROM message_search WHERE event_id = $1", message.ID); held != 0 {
		t.Error("search holds a message that says nothing")
	}
}

/*
The server's pass over what was held before finds a message by the words its
conversation shows, and does nothing while a backup is put back.
*/
func TestTheServerCorrectsWhatSearchHeldBefore(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	room := makeRoom(t, handler, owner, "general", "public")
	message := sendMessage(t, handler, owner, room, "shownwording")
	execute := func(statement string) {
		t.Helper()
		if _, err := poolForTest.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	const before = "UPDATE message_search SET body = 'earlierwording', sequence = NULL"

	execute(before)
	serverOf(handler).CatchUpSearch(t.Context())
	foundOnly(t, handler, owner, message, []string{"shownwording"}, []string{"earlierwording"})

	execute(before)
	execute("UPDATE maintenance SET active = TRUE, reason = 'test'")
	// For two seconds the server goes by what it last read of maintenance.
	time.Sleep(2100 * time.Millisecond)
	serverOf(handler).CatchUpSearch(t.Context())
	if left := countOf(t, "SELECT count(*) FROM message_search WHERE sequence IS NULL"); left != 1 {
		t.Errorf("%d messages are left to correct in maintenance, want 1", left)
	}
}

/*
An edit that goes while its message stays takes its words out of search, and the
message is found by what its conversation shows instead.
*/
func TestTheWordsOfAnEditThatIsRemovedLeaveSearch(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	room := makeRoom(t, handler, owner, "general", "public")
	author := registerAndSignIn(t, handler, "amina")
	joinRoom(t, handler, author, room)
	edited := func(message, body string) string {
		return decode(t, mustCall(t, handler, http.MethodPatch, "/api/rooms/"+room+"/messages/"+message,
			map[string]string{"body": body}, owner, http.StatusCreated))["id"].(string)
	}

	first := sendMessage(t, handler, owner, room, "kwanza")
	edit := edited(first, "pili")
	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+room+"/messages/"+edit, nil, owner, http.StatusCreated)
	foundOnly(t, handler, owner, first, []string{"kwanza"}, []string{"pili"})

	// An earlier edit going changes nothing of what is shown.
	edit = edited(first, "tatu")
	edited(first, "nne")
	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+room+"/messages/"+edit, nil, owner, http.StatusCreated)
	foundOnly(t, handler, owner, first, []string{"nne"}, []string{"kwanza", "tatu"})

	// A moderator changed what somebody else said, and is erased.
	hers := sendMessage(t, handler, author, room, "asubuhi")
	edited(hers, "jioni")
	founder, err := peopleForTest.UserByUsername(t.Context(), "founder")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := httpapi.RoomsForTest(serverOf(handler)).Erase(t.Context(), founder.ID); err != nil {
		t.Fatal(err)
	}
	serverOf(handler).WaitForBackground()
	foundOnly(t, handler, author, hers, []string{"asubuhi"}, []string{"jioni", "nne"})
}

func TestADeletionFromTheHomeThatNamesAnEditTakesItsWordsOutOfSearch(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	_, token := replicaOf(t, handler, peer)
	message := messageFrom(t, peer, 100)
	edit := eventOf(t, peer, message.Room, 101, events.TypeMessageEdited, map[string]any{"replaces": message.ID, "body": "secondwording"})
	deliver(t, handler, peer, message, edit)
	foundOnly(t, handler, token, message.ID, []string{"secondwording"}, []string{"afar"})

	deliver(t, handler, peer, eventOf(t, peer, message.Room, 102, events.TypeMessageDeleted, map[string]any{"redacts": edit.ID}))
	foundOnly(t, handler, token, message.ID, []string{"afar"}, []string{"secondwording"})
}

// A row without words is not a match for a search that would take anything.
func TestAMessageSearchHoldsNoWordsOfIsNotFound(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	room := makeRoom(t, handler, owner, "general", "public")
	sendMessage(t, handler, owner, room, "words")
	if _, err := poolForTest.Exec(t.Context(), "UPDATE message_search SET body = '', sequence = NULL"); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"-anything", "%25&prefix=true", "words&prefix=true"} {
		if hits := searchFor(t, handler, owner, query); len(hits) != 0 {
			t.Errorf("a search for %q finds %+v", query, hits)
		}
	}
}
