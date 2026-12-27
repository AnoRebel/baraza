package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/events"
)

/*
What another server may change here.

A member's own server sends messages and nothing else. A room's home sends the
room's whole log, whose edits and deletions reach the messages of that room and
no others.
*/

const nobodysMessage = "$nobody-ever-sent-this"

// eventOf is an event a member of the peer's sent, in a room by its address.
func eventOf(t *testing.T, peer *fakePeer, room string, sequence int64, kind events.Type, content map[string]any) events.Event {
	t.Helper()
	nonce, _ := events.NewNonce()
	event := events.Event{
		Room: room, Sender: "amina@" + peer.host(t), Origin: peer.host(t),
		Type: kind, Sequence: sequence, CreatedAt: events.Now(), Nonce: nonce,
	}
	event.Content, _ = json.Marshal(content)
	if err := peer.keyring.Sign(&event); err != nil {
		t.Fatal(err)
	}
	return event
}

// postFrom hands this server an event from a member elsewhere.
func postFrom(t *testing.T, handler http.Handler, peer *fakePeer, event events.Event) *httptest.ResponseRecorder {
	t.Helper()
	return peer.signed(t, handler, http.MethodPost, "/api/federation/rooms/shared/post", map[string]any{"event": event})
}

// contentHeld is an event's content as the database holds it, and whether the
// event is marked as emptied.
func contentHeld(t *testing.T, id string) (content string, emptied bool) {
	t.Helper()
	if err := poolForTest.QueryRow(t.Context(),
		"SELECT content::text, redacted_at IS NOT NULL FROM events WHERE id = $1", id).Scan(&content, &emptied); err != nil {
		t.Fatalf("reading %s: %v", id, err)
	}
	return content, emptied
}

func countOf(t *testing.T, query string, arguments ...any) int {
	t.Helper()
	var count int
	if err := poolForTest.QueryRow(t.Context(), query, arguments...).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// sentWithAFile sends words and a file, returning the message and where the
// file is downloaded from.
func sentWithAFile(t *testing.T, handler http.Handler, token, room string, data []byte) (string, string) {
	t.Helper()
	id := uploadedIDOf(t, handler, token, room, "kept.png", data)
	return sendFiles(t, handler, token, room, "the words", id).ID, "/api/attachments/" + id
}

/*
A member's server naming a message in what it sends changes nothing, wherever
the message is and whoever wrote it, and is answered the same whether or not
there is such a message.
*/
func TestAMembersServerSendsMessagesAndNothingElse(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "member-key")
	shared, founder := sharedRoom(t, handler, peer)
	registerAndSignIn(t, handler, "asha")

	data := fileOf(t, 3000)
	targets := map[string][2]string{}
	for name, room := range map[string]string{
		"somebody else's message in the shared conversation": shared,
		"a message in a private conversation":                makeRoom(t, handler, founder, "hidden", "private"),
		"a message between two people":                       openDirectWith(t, handler, founder, "asha"),
	} {
		message, file := sentWithAFile(t, handler, founder, room, data)
		targets[name] = [2]string{message, file}
	}
	targets["a message that does not exist"] = [2]string{nobodysMessage, ""}

	held := countOf(t, "SELECT count(*) FROM events")
	var answers []string
	for name, target := range targets {
		for kind, content := range map[events.Type]map[string]any{
			events.TypeMessageDeleted: {"redacts": target[0]},
			events.TypeMessageEdited:  {"replaces": target[0], "body": "never said"},
			events.TypeMessageUpdated: {"updates": target[0], "body": "never said", "version": 9},
		} {
			t.Run(string(kind)+" naming "+name, func(t *testing.T) {
				answer := postFrom(t, handler, peer, eventOf(t, peer, "shared@baraza.test", 0, kind, content))
				if answer.Code != http.StatusForbidden {
					t.Errorf("answered %d, want 403: %s", answer.Code, answer.Body)
				}
				answers = append(answers, answer.Body.String())
				if target[1] == "" {
					return
				}
				if words, emptied := contentHeld(t, target[0]); emptied || !strings.Contains(words, "the words") {
					t.Errorf("the message now says %s", words)
				}
				if got := call(t, handler, http.MethodGet, target[1], nil, founder); got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
					t.Errorf("its file is answered %d, want the bytes that were sent", got.Code)
				}
			})
		}
	}
	if len(slices.Compact(answers)) != 1 {
		t.Errorf("the refusals differ, which says what is here: %q", answers)
	}

	for _, kind := range []events.Type{events.TypeMemberRemoved, events.TypeRoomRenamed, events.TypeIssueDeleted, "message.something_new"} {
		if answer := postFrom(t, handler, peer, eventOf(t, peer, "shared@baraza.test", 0, kind, map[string]any{"body": "x"})); answer.Code != http.StatusForbidden {
			t.Errorf("%s from a member's server was answered %d, want 403", kind, answer.Code)
		}
	}
	if now := countOf(t, "SELECT count(*) FROM events"); now != held {
		t.Errorf("%d events were stored for what was refused", now-held)
	}

	if answer := postFrom(t, handler, peer, eventOf(t, peer, "shared@baraza.test", 0, events.TypeMessageSent, map[string]any{"body": "hello"})); answer.Code != http.StatusCreated {
		t.Errorf("a message from a member's server was answered %d: %s", answer.Code, answer.Body)
	}

	// A project's stream is not a conversation, and one message in it would
	// stop every copy of the project.
	if _, err := poolForTest.Exec(t.Context(), "UPDATE rooms SET kind = 'project' WHERE id = $1", shared); err != nil {
		t.Fatal(err)
	}
	if answer := postFrom(t, handler, peer, eventOf(t, peer, "shared@baraza.test", 0, events.TypeMessageSent, map[string]any{"body": "hello"})); answer.Code != http.StatusForbidden {
		t.Errorf("a message to a project's stream was answered %d, want 403", answer.Code)
	}
}

/*
A home naming a message of another conversation changes nothing there, and what
came with it is kept. The event keeps its place in the log, without what it
asked for.
*/
func TestAHomeChangesOnlyMessagesOfItsOwnConversation(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	room, token := replicaOf(t, handler, peer)
	private := makeRoom(t, handler, token, "hidden", "private")
	data := fileOf(t, 3000)
	message, file := sentWithAFile(t, handler, token, private, data)

	address := "shared@" + peer.host(t)
	before, after := messageFrom(t, peer, 100), messageFrom(t, peer, 104)
	deletion := eventOf(t, peer, address, 101, events.TypeMessageDeleted, map[string]any{"redacts": message})
	edit := eventOf(t, peer, address, 102, events.TypeMessageEdited, map[string]any{"replaces": message, "body": "never said"})
	update := eventOf(t, peer, address, 103, events.TypeMessageUpdated, map[string]any{"updates": message, "body": "never said", "version": 9})
	deliver(t, handler, peer, before, deletion, edit, update, after)

	if words, emptied := contentHeld(t, message); emptied || !strings.Contains(words, "the words") {
		t.Errorf("the message elsewhere now says %s", words)
	}
	if got := call(t, handler, http.MethodGet, file, nil, token); got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Errorf("its file is answered %d, want the bytes that were sent", got.Code)
	}
	if found := searchHits(t, handler, token, "words"); !slices.Contains(found, message) {
		t.Error("the message elsewhere can no longer be found")
	}
	for _, kept := range []events.Event{before, after} {
		messageIn(t, handler, token, room, kept.ID)
	}
	for _, refused := range []events.Event{deletion, edit, update} {
		if content, emptied := contentHeld(t, refused.ID); content != "{}" || !emptied {
			t.Errorf("%s is held as %s, want its place kept and nothing it said", refused.Type, content)
		}
	}
}

func searchHits(t *testing.T, handler http.Handler, token, query string) []string {
	t.Helper()
	var ids []string
	var results []struct {
		EventID string `json:"eventId"`
	}
	decodeInto(t, mustCall(t, handler, http.MethodGet, "/api/search?q="+url.QueryEscape(query), nil, token, http.StatusOK), &results)
	for _, result := range results {
		ids = append(ids, result.EventID)
	}
	return ids
}

/*
A deletion from the home is a deletion: the words, the file, what search holds
and what an open page shows all go, and the message delivered again brings none
of it back.
*/
func TestADeletionFromTheHomeRemovesTheMessageHere(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	room, token := replicaOf(t, handler, peer)
	message := messageFrom(t, peer, 100, "far.png", "near.png")
	deliver(t, handler, peer, message)

	files := messageIn(t, handler, token, room, message.ID).files()
	if len(files) != 2 || !slices.Contains(searchHits(t, handler, token, "afar"), message.ID) {
		t.Fatalf("the message arrived with files %v, want two, and to be found", files)
	}
	deleteFile(t, handler, token, files[0])

	server := httptest.NewServer(handler)
	defer server.Close()
	watching := listen(t, server.URL, token, room, -1)

	deletion := eventOf(t, peer, message.Room, 101, events.TypeMessageDeleted, map[string]any{"redacts": message.ID})
	deliver(t, handler, peer, deletion)
	watching.until(t, deletion.ID)

	gone := func(when string) {
		t.Helper()
		if content, emptied := contentHeld(t, message.ID); content != "{}" || !emptied {
			t.Errorf("%s, the message is held as %s", when, content)
		}
		if page := mustCall(t, handler, http.MethodGet, "/api/rooms/"+room+"/messages", nil, token, http.StatusOK).Body.String(); strings.Contains(page, "from afar") {
			t.Errorf("%s, the conversation still answers with its words", when)
		}
		if left := countOf(t, "SELECT count(*) FROM attachments WHERE event_id = $1", message.ID); left != 0 {
			t.Errorf("%s, it has %d files", when, left)
		}
		if left := countOf(t, "SELECT count(*) FROM removed_files WHERE event_id = $1", message.ID); left != 0 {
			t.Errorf("%s, a removal is still remembered", when)
		}
		if slices.Contains(searchHits(t, handler, token, "afar"), message.ID) {
			t.Errorf("%s, search still finds it", when)
		}
	}
	gone("deleted")
	deliver(t, handler, peer, message)
	gone("delivered again")
	deliver(t, handler, peer, message, deletion)
	gone("delivered again with its deletion")
}

// A message and its deletion may arrive together, or the wrong way round.
func TestADeletionFromTheHomeHoldsInWhateverOrderItArrives(t *testing.T) {
	for name, order := range map[string][][]int{
		"together":              {{0, 1}},
		"the deletion first":    {{1}, {0}},
		"together and reversed": {{1, 0}},
	} {
		t.Run(name, func(t *testing.T) {
			handler := newTestAPIWithAddress(t, thisServer)
			peer := newFakePeer(t, "home-key")
			_, token := replicaOf(t, handler, peer)
			message := messageFrom(t, peer, 100, "far.png")
			both := []events.Event{message, eventOf(t, peer, message.Room, 101, events.TypeMessageDeleted, map[string]any{"redacts": message.ID})}
			for _, batch := range order {
				var delivery []events.Event
				for _, which := range batch {
					delivery = append(delivery, both[which])
				}
				deliver(t, handler, peer, delivery...)
			}

			if content, emptied := contentHeld(t, message.ID); content != "{}" || !emptied {
				t.Errorf("the message is held as %s", content)
			}
			if left := countOf(t, "SELECT count(*) FROM attachments WHERE event_id = $1", message.ID); left != 0 {
				t.Errorf("it has %d files", left)
			}
			if slices.Contains(searchHits(t, handler, token, "afar"), message.ID) {
				t.Error("search finds it")
			}
		})
	}
}
