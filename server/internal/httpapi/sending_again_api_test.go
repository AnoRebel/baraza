package httpapi_test

import (
	"net/http"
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
