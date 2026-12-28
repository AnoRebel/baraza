package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

/*
A message sent a second time, by somebody who never had the answer to the first:
what the server says decides whether they are told that it went.
*/

func TestAMessageWithAFileIsSentAgain(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	said := sendMessage(t, handler, token, roomID, "what a thread hangs from")

	for _, path := range []string{"/messages", "/threads/" + said + "/replies"} {
		file := decode(t, uploadFile(t, handler, token, roomID, "picha.png", testPNG))["id"].(string)
		send := func() map[string]any {
			t.Helper()
			sent := call(t, handler, http.MethodPost, "/api/rooms/"+roomID+path, map[string]any{
				"body": "a picture", "clientToken": "one" + path, "attachmentIds": []string{file},
			}, token)
			if sent.Code != http.StatusCreated {
				t.Fatalf("%s returned %d: %s", path, sent.Code, sent.Body)
			}
			return decode(t, sent)
		}
		first, again := send(), send()
		if again["id"] != first["id"] {
			t.Errorf("%s: the second try is %v, want %v", path, again["id"], first["id"])
		}
		if files, _ := again["attachments"].([]any); len(files) != 1 {
			t.Errorf("%s: the second try is answered with the files %v", path, again["attachments"])
		}

		// Stored, and cut off before its file was put on it: nobody would see
		// the file, and it would be cleared away.
		if _, err := poolForTest.Exec(t.Context(), "UPDATE attachments SET event_id = NULL WHERE id = $1", file); err != nil {
			t.Fatal(err)
		}
		send()
		if countOf(t, "SELECT count(*) FROM attachments WHERE id = $1 AND event_id = $2", file, first["id"]) != 1 {
			t.Errorf("%s: the file was left off the message", path)
		}
	}
}

func TestAMessageForAConversationHostedElsewhereIsRefused(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	said := sendMessage(t, handler, token, roomID, "from when it was hosted here")
	if _, err := poolForTest.Exec(t.Context(),
		"UPDATE rooms SET home_server = 'elsewhere.example' WHERE id = $1", roomID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/messages", "/threads/" + said + "/replies"} {
		sent := call(t, handler, http.MethodPost, "/api/rooms/"+roomID+path,
			map[string]any{"body": "hello", "clientToken": "one" + path}, token)
		if sent.Code != http.StatusConflict {
			t.Errorf("%s returned %d, want 409: %s", path, sent.Code, sent.Body)
		}
	}
}

func TestAMessageIsSentOnlyFromTheAccountItNames(t *testing.T) {
	b := newBlockingChannel(t)
	said := sendMessage(t, b.handler, b.juma, b.roomID, "are you coming?")
	before := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", b.roomID)
	juma, asha := accountID(t, b.handler, b.juma), accountID(t, b.handler, b.asha)

	for _, path := range []string{"/messages", "/threads/" + said + "/replies", "/remote/messages"} {
		sent := call(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+path,
			map[string]any{"body": "yes", "clientToken": "one" + path, "from": juma}, b.asha)
		if sent.Code != http.StatusPreconditionFailed {
			t.Errorf("%s returned %d, want 412: %s", path, sent.Code, sent.Body)
		}
	}
	if now := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", b.roomID); now != before {
		t.Errorf("%d events were stored for messages that were refused", now-before)
	}

	for _, path := range []string{"/messages", "/threads/" + said + "/replies"} {
		mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+path,
			map[string]any{"body": "yes", "clientToken": "one" + path, "from": asha}, b.asha, http.StatusCreated)
	}
}

// A retry is one of the same message. Nothing else is put on it, and nothing on
// one that has been deleted.
func TestAnotherTryPutsOnlyItsOwnFilesOnAMessage(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	upload := func(name string) string {
		t.Helper()
		return decode(t, uploadFile(t, handler, token, roomID, name, testPNG))["id"].(string)
	}
	send := func(files ...string) string {
		t.Helper()
		return decode(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages", map[string]any{
			"body": "a picture", "clientToken": "one", "attachmentIds": files,
		}, token, http.StatusCreated))["id"].(string)
	}
	attached := func(file string) bool {
		t.Helper()
		return countOf(t, "SELECT count(*) FROM attachments WHERE id = $1 AND event_id IS NOT NULL", file) == 1
	}

	own, other := upload("picha.png"), upload("nyingine.png")
	id := send(own)
	send(own, other)
	if attached(other) {
		t.Error("a file that is not in the message was put on it")
	}

	if _, err := poolForTest.Exec(t.Context(), "UPDATE attachments SET event_id = NULL WHERE id = $1", own); err != nil {
		t.Fatal(err)
	}
	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+roomID+"/messages/"+id, nil, token, http.StatusCreated)
	send(own)
	if attached(own) {
		t.Error("a file was put on a deleted message")
	}
}

// Text that cannot be stored will not be storable later either, so whoever sent
// it is told, and does not try for ever.
func TestTextThatCannotBeStoredIsRefused(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	room := "/api/rooms/" + makeRoom(t, handler, token, "general", "public")
	said := decode(t, mustCall(t, handler, http.MethodPost, room+"/messages",
		map[string]any{"body": "hello"}, token, http.StatusCreated))["id"].(string)

	for _, at := range []struct{ method, path string }{
		{http.MethodPost, "/messages"},
		{http.MethodPost, "/threads/" + said + "/replies"},
		{http.MethodPost, "/messages/" + said + "/answer"},
		{http.MethodPatch, "/messages/" + said},
	} {
		sent := call(t, handler, at.method, room+at.path,
			map[string]any{"body": "one\x00two", "clientToken": at.path}, token)
		if sent.Code != http.StatusBadRequest {
			t.Errorf("%s %s returned %d, want 400: %s", at.method, at.path, sent.Code, sent.Body)
		}
	}
}

// Somebody who is banned, and signed in where another person's message waits,
// is not that person.
func TestABanIsNotTheAnswerToSomebodyElsesMessage(t *testing.T) {
	b := newBlockingChannel(t)
	said := sendMessage(t, b.handler, b.juma, b.roomID, "are you coming?")
	juma, asha := accountID(t, b.handler, b.juma), accountID(t, b.handler, b.asha)
	room := "/api/rooms/" + b.roomID
	mustCall(t, b.handler, http.MethodPost, room+"/bans",
		map[string]any{"user": asha, "reason": "Kwa muda"}, b.admin, http.StatusNoContent)

	for _, path := range []string{
		"/messages", "/threads/" + said + "/replies", "/remote/messages", "/messages/" + said + "/answer",
	} {
		sent := call(t, b.handler, http.MethodPost, room+path,
			map[string]any{"body": "yes", "clientToken": "one" + path, "from": juma}, b.asha)
		if sent.Code != http.StatusPreconditionFailed {
			t.Errorf("%s returned %d, want 412: %s", path, sent.Code, sent.Body)
		}
		// As themselves they are told of the ban.
		mustCall(t, b.handler, http.MethodPost, room+path,
			map[string]any{"body": "yes", "clientToken": "two" + path, "from": asha}, b.asha, http.StatusForbidden)
	}
}

func TestWhatArrivedBeforeABanIsAnsweredAfterIt(t *testing.T) {
	b := newBlockingChannel(t)
	room := "/api/rooms/" + b.roomID
	message := map[string]any{"body": "yes", "clientToken": "one"}
	first := decode(t, mustCall(t, b.handler, http.MethodPost, room+"/messages", message, b.asha, http.StatusCreated))
	mustCall(t, b.handler, http.MethodPost, room+"/bans",
		map[string]any{"user": accountID(t, b.handler, b.asha), "reason": "Kwa muda"}, b.admin, http.StatusNoContent)

	again := decode(t, mustCall(t, b.handler, http.MethodPost, room+"/messages", message, b.asha, http.StatusCreated))
	if again["id"] != first["id"] {
		t.Errorf("answered with %v, want %v", again["id"], first["id"])
	}
	// Its token is no way round the ban.
	message["body"] = "something else"
	mustCall(t, b.handler, http.MethodPost, room+"/remote/messages", message, b.asha, http.StatusCreated)
	if n := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1 AND type = 'message.sent' AND sender_id = $2",
		b.roomID, accountID(t, b.handler, b.asha)); n != 1 {
		t.Errorf("%d messages are stored, want 1", n)
	}
}

func TestAMessageOfAnySizeIsNotReadWhole(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	path := "/api/rooms/" + roomID + "/messages"
	sent := call(t, handler, http.MethodPost, path, map[string]any{"body": strings.Repeat("a", 1<<20)}, token)
	if sent.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a megabyte is answered with %d: %s", sent.Code, sent.Body)
	}
	// Too long for a message, and small enough to be told so by its handler.
	sent = call(t, handler, http.MethodPost, path, map[string]any{"body": strings.Repeat("a", 1<<19)}, token)
	if sent.Code != http.StatusBadRequest {
		t.Errorf("half of one is answered with %d: %s", sent.Code, sent.Body)
	}
}
