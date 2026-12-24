package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

type messagePage struct {
	Messages []struct {
		ID       string `json:"id"`
		Sequence int64  `json:"sequence"`
	} `json:"messages"`
	Changes []struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Sequence int64  `json:"sequence"`
	} `json:"changes"`
	HasOlder bool  `json:"hasOlder"`
	HasNewer bool  `json:"hasNewer"`
	Latest   int64 `json:"latest"`
}

func readPage(t *testing.T, handler http.Handler, token, roomID, query string) messagePage {
	t.Helper()

	var page messagePage
	decodeInto(t, mustCall(t, handler, http.MethodGet,
		"/api/rooms/"+roomID+"/messages?"+query, nil, token, http.StatusOK), &page)
	return page
}

// sendMany posts count messages and returns their identifiers in order.
func sendMany(t *testing.T, handler http.Handler, token, roomID string, count int) []string {
	t.Helper()

	ids := make([]string, count)
	for i := range ids {
		ids[i] = sendMessage(t, handler, token, roomID, fmt.Sprintf("message %d", i+1))
	}
	return ids
}

func editMessage(t *testing.T, handler http.Handler, token, roomID, messageID, body string) {
	t.Helper()

	mustCall(t, handler, http.MethodPatch, "/api/rooms/"+roomID+"/messages/"+messageID,
		map[string]string{"body": body}, token, http.StatusCreated)
}

// Edits are not messages: sixty of them must not push messages out of the page.
func TestTheLatestPageIsFullOfMessages(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")

	ids := sendMany(t, handler, token, roomID, 120)
	for i := range 60 {
		editMessage(t, handler, token, roomID, ids[119], fmt.Sprintf("edit %d", i))
	}

	page := readPage(t, handler, token, roomID, "")
	if len(page.Messages) != 100 {
		t.Fatalf("the page has %d messages, want 100", len(page.Messages))
	}
	if !page.HasOlder || page.HasNewer {
		t.Errorf("hasOlder %v hasNewer %v, want true and false", page.HasOlder, page.HasNewer)
	}
	if last := page.Messages[99].ID; last != ids[119] {
		t.Errorf("the page ends at %s, want the last message", last)
	}
	if len(page.Changes) != 60 {
		t.Errorf("the page has %d changes, want the 60 edits", len(page.Changes))
	}
	if page.Latest != page.Changes[59].Sequence {
		t.Errorf("latest is %d, want the last edit's %d", page.Latest, page.Changes[59].Sequence)
	}
}

func TestReadingBackReachesTheBeginning(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	ids := sendMany(t, handler, token, roomID, 250)

	var got []string
	page := readPage(t, handler, token, roomID, "")
	got = append(page.idsOnly(), got...)
	for page.HasOlder {
		page = readPage(t, handler, token, roomID, fmt.Sprintf("before=%d", page.Messages[0].Sequence))
		if !page.HasNewer {
			t.Error("a page read back from a position says nothing is newer")
		}
		got = append(page.idsOnly(), got...)
	}

	// The channel's own first event, its creator joining, is in the log
	// before the first message, and a page keeps every top-level event.
	if len(got) != len(ids)+1 {
		t.Fatalf("read %d events, want the %d messages and one membership", len(got), len(ids))
	}
	for i := range ids {
		if got[i+1] != ids[i] {
			t.Fatalf("message %d is %s, want %s", i, got[i+1], ids[i])
		}
	}
}

func (p messagePage) idsOnly() []string {
	ids := make([]string, len(p.Messages))
	for i, message := range p.Messages {
		ids[i] = message.ID
	}
	return ids
}

func TestReadingForwardReachesTheLatest(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	ids := sendMany(t, handler, token, roomID, 30)

	page := readPage(t, handler, token, roomID, fmt.Sprintf("after=%d&limit=10", mustSequence(t, handler, token, roomID, ids[4])))
	if len(page.Messages) != 10 || page.Messages[0].ID != ids[5] || !page.HasNewer || !page.HasOlder {
		t.Fatalf("page after message 5: %d messages, first %s, hasNewer %v", len(page.Messages), page.Messages[0].ID, page.HasNewer)
	}
	page = readPage(t, handler, token, roomID, fmt.Sprintf("after=%d&limit=50", page.Messages[9].Sequence))
	if len(page.Messages) != 15 || page.HasNewer {
		t.Errorf("the last page has %d messages, hasNewer %v, want 15 and false", len(page.Messages), page.HasNewer)
	}
}

func mustSequence(t *testing.T, handler http.Handler, token, roomID, messageID string) int64 {
	t.Helper()

	page := readPage(t, handler, token, roomID, "around="+messageID+"&limit=1")
	return page.Messages[0].Sequence
}

func TestAnOldPageCarriesLaterEdits(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")

	ids := sendMany(t, handler, token, roomID, 1)
	sendMany(t, handler, token, roomID, 150)
	editMessage(t, handler, token, roomID, ids[0], "corrected")

	page := readPage(t, handler, token, roomID, "")
	for page.HasOlder {
		if len(page.Changes) != 0 {
			t.Fatalf("a page without the edited message has %d changes", len(page.Changes))
		}
		page = readPage(t, handler, token, roomID, fmt.Sprintf("before=%d", page.Messages[0].Sequence))
	}
	if page.Messages[1].ID != ids[0] {
		t.Fatalf("the oldest page does not hold the first message after the channel's creation")
	}
	if len(page.Changes) != 1 || page.Changes[0].Type != "message.edited" {
		t.Errorf("the oldest page has changes %+v, want the one edit", page.Changes)
	}
}

func TestAPageAroundAMessage(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	ids := sendMany(t, handler, token, roomID, 250)

	page := readPage(t, handler, token, roomID, "around="+ids[119]+"&limit=50")
	if len(page.Messages) != 50 {
		t.Fatalf("the page has %d messages, want 50", len(page.Messages))
	}
	if !page.HasOlder || !page.HasNewer {
		t.Errorf("hasOlder %v hasNewer %v, want both true", page.HasOlder, page.HasNewer)
	}
	found := false
	for i, message := range page.Messages {
		if message.ID == ids[119] {
			found = true
			// Half on each side: the anchor, 25 before and 24 after.
			if i != 25 {
				t.Errorf("the message is at %d of the page, want 25", i)
			}
		}
	}
	if !found {
		t.Error("the page around a message does not hold it")
	}

	// Near an end the page holds what there is, and says so.
	page = readPage(t, handler, token, roomID, "around="+ids[2]+"&limit=50")
	if page.HasOlder || !page.HasNewer || page.Messages[1].ID != ids[0] {
		t.Errorf("around the third message: hasOlder %v hasNewer %v", page.HasOlder, page.HasNewer)
	}
}

func TestAPageAroundAMessageThatIsNotThere(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	otherID := makeRoom(t, handler, token, "elsewhere", "public")

	rootID := sendMessage(t, handler, token, roomID, "a question")
	reply := decode(t, mustCall(t, handler, http.MethodPost,
		"/api/rooms/"+roomID+"/threads/"+rootID+"/replies",
		map[string]string{"body": "an answer"}, token, http.StatusCreated))
	foreign := sendMessage(t, handler, token, otherID, "next door")

	// An edit is not a message either.
	editMessage(t, handler, token, roomID, rootID, "a better question")
	edits := readPage(t, handler, token, roomID, "").Changes

	for _, id := range map[string]string{
		"unknown": "$nothing",
		"foreign": foreign,
		"a reply": reply["id"].(string),
		"an edit": edits[0].ID,
	} {
		mustCall(t, handler, http.MethodGet,
			"/api/rooms/"+roomID+"/messages?around="+url.QueryEscape(id), nil, token, http.StatusNotFound)
	}
}

func TestAPageAsksOneThing(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	id := sendMessage(t, handler, token, roomID, "hello")

	for _, query := range []string{
		"before=5&after=2", "before=5&around=" + id, "after=5&around=" + id,
		"limit=0", "limit=-1", "limit=101", "limit=many",
		"before=0", "before=-3", "after=x",
	} {
		mustCall(t, handler, http.MethodGet,
			"/api/rooms/"+roomID+"/messages?"+query, nil, token, http.StatusBadRequest)
	}
	readPage(t, handler, token, roomID, "limit=100")
}

func TestAPrivateChannelsPagesAreRefused(t *testing.T) {
	handler := newTestAPI(t)
	ownerToken := completeSetup(t, handler)
	strangerToken := registerAndSignIn(t, handler, "stranger")
	roomID := makeRoom(t, handler, ownerToken, "secret", "private")
	sendMessage(t, handler, ownerToken, roomID, "hello")

	want := call(t, handler, http.MethodGet, "/api/rooms/"+roomID+"/timeline", nil, strangerToken).Code
	if want == http.StatusOK {
		t.Fatalf("the timeline of a private channel answered a stranger")
	}
	got := call(t, handler, http.MethodGet, "/api/rooms/"+roomID+"/messages", nil, strangerToken).Code
	if got != want {
		t.Errorf("a stranger asking for a page gets %d, the timeline gives %d", got, want)
	}
}

func TestReactionsForNamedMessages(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	otherID := makeRoom(t, handler, token, "elsewhere", "public")
	ids := sendMany(t, handler, token, roomID, 3)
	foreign := sendMessage(t, handler, token, otherID, "next door")

	for _, target := range []struct{ room, event string }{{roomID, ids[0]}, {roomID, ids[2]}, {otherID, foreign}} {
		mustCall(t, handler, http.MethodPut, "/api/rooms/"+target.room+"/messages/"+target.event+"/reactions",
			map[string]string{"emoji": "👍"}, token, http.StatusNoContent)
	}

	answer := decode(t, mustCall(t, handler, http.MethodGet,
		"/api/rooms/"+roomID+"/reactions?event="+ids[0]+"&event="+ids[1]+"&event="+foreign, nil, token, http.StatusOK))
	if len(answer) != 1 || answer[ids[0]] == nil {
		t.Errorf("reactions for named messages: %v, want only the first message's", answer)
	}

	query := ""
	for i := range 101 {
		query += fmt.Sprintf("event=e%d&", i)
	}
	mustCall(t, handler, http.MethodGet, "/api/rooms/"+roomID+"/reactions?"+query, nil, token, http.StatusBadRequest)
}
