package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/httpapi"
)

// shownMessage is what a message says about its files, wherever it is read.
type shownMessage struct {
	ID          string `json:"id"`
	Attachments []struct {
		ID string `json:"id"`
	} `json:"attachments"`
	RemovedFiles []string `json:"removedFiles"`
}

func (m shownMessage) files() []string {
	var ids []string
	for _, file := range m.Attachments {
		ids = append(ids, file.ID)
	}
	return ids
}

// sendFiles sends uploads on one message, returning it as its sender is told.
func sendFiles(t *testing.T, handler http.Handler, token, roomID, body string, ids ...string) shownMessage {
	t.Helper()

	var sent shownMessage
	decodeInto(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages",
		map[string]any{"body": body, "attachmentIds": ids}, token, http.StatusCreated), &sent)
	return sent
}

// messageIn reads one message as its conversation shows it.
func messageIn(t *testing.T, handler http.Handler, token, roomID, eventID string) shownMessage {
	t.Helper()

	var page struct {
		Messages []shownMessage `json:"messages"`
	}
	decodeInto(t, mustCall(t, handler, http.MethodGet,
		"/api/rooms/"+roomID+"/messages", nil, token, http.StatusOK), &page)
	for _, message := range page.Messages {
		if message.ID == eventID {
			return message
		}
	}
	t.Fatalf("message %s is not in the conversation", eventID)
	return shownMessage{}
}

// deleteFile deletes a file, returning how much that freed.
func deleteFile(t *testing.T, handler http.Handler, token, id string) int64 {
	t.Helper()

	var answer struct {
		FreedBytes *int64 `json:"freedBytes"`
	}
	decodeInto(t, mustCall(t, handler, http.MethodDelete, "/api/attachments/"+id, nil, token, http.StatusOK), &answer)
	if answer.FreedBytes == nil {
		t.Fatal("the answer does not say how much was freed")
	}
	return *answer.FreedBytes
}

// refusedWith deletes a file that must stay, returning the code it was given.
func refusedWith(t *testing.T, handler http.Handler, token, id string, status int) string {
	t.Helper()

	code, _ := decode(t, mustCall(t, handler, http.MethodDelete, "/api/attachments/"+id, nil, token, status))["code"].(string)
	return code
}

func TestFileDeletionKeepsTheMessageAndItsOtherFile(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	photo := uploadedIDOf(t, handler, token, roomID, "beach.png", testPNG)
	song := uploadedIDOf(t, handler, token, roomID, "song.wav", testWAV())
	sent := sendFiles(t, handler, token, roomID, "from the trip", photo, song)
	if sent.RemovedFiles != nil {
		t.Fatalf("a message just sent says %v were removed", sent.RemovedFiles)
	}

	if freed := deleteFile(t, handler, token, photo); freed != int64(len(testPNG)) {
		t.Errorf("deleting the photo freed %d bytes, want %d", freed, len(testPNG))
	}

	message := messageIn(t, handler, token, roomID, sent.ID)
	if !slices.Equal(message.files(), []string{song}) || !slices.Equal(message.RemovedFiles, []string{"photos"}) {
		t.Errorf("the message has files %v and %v removed, want the song and a photo removed",
			message.files(), message.RemovedFiles)
	}
	for _, path := range []string{"", "/preview", "/preview?cover=1"} {
		mustCall(t, handler, http.MethodGet, "/api/attachments/"+photo+path, nil, token, http.StatusNotFound)
	}
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+song, nil, token, http.StatusOK)
	// Deleting it again finds nothing to delete.
	refusedWith(t, handler, token, photo, http.StatusNotFound)

	// So does a message found by its position, and one read in a thread.
	around := mustCall(t, handler, http.MethodGet,
		"/api/rooms/"+roomID+"/messages?around="+url.QueryEscape(sent.ID), nil, token, http.StatusOK).Body.String()
	if !strings.Contains(around, `"removedFiles":["photos"]`) {
		t.Errorf("the message found by its position does not say a photo was removed: %s", truncate(around))
	}
	reply := uploadedIDOf(t, handler, token, roomID, "reply.pdf", []byte("%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\n"))
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/threads/"+sent.ID+"/replies",
		map[string]any{"attachmentIds": []string{reply}}, token, http.StatusCreated)
	deleteFile(t, handler, token, reply)
	thread := mustCall(t, handler, http.MethodGet, "/api/rooms/"+roomID+"/threads/"+sent.ID, nil, token, http.StatusOK).Body.String()
	for _, group := range []string{`"removedFiles":["photos"]`, `"removedFiles":["documents"]`} {
		if !strings.Contains(thread, group) {
			t.Errorf("the thread does not say %s: %s", group, truncate(thread))
		}
	}
}

// Nothing is claimed about files except where one was deleted.
func TestFileDeletionIsNotClaimedWhereNothingWasDeleted(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	pool := scheduledDatabase(t)
	ctx := context.Background()

	// What was removed is remembered, whether or not the message describes it.
	old := uploadedIDOf(t, handler, token, roomID, "old.png", testPNG)
	legacy := sendFiles(t, handler, token, roomID, "long ago", old)
	if _, err := pool.Exec(ctx, `UPDATE events SET content = '{"body":"long ago"}' WHERE id = $1`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	deleteFile(t, handler, token, old)
	if message := messageIn(t, handler, token, roomID, legacy.ID); !slices.Equal(message.RemovedFiles, []string{"photos"}) {
		t.Errorf("an old message says %v were removed, want a photo", message.RemovedFiles)
	}

	// One described, whose uploads are still being put on it.
	binding := uploadedIDOf(t, handler, token, roomID, "slow.png", testPNG)
	sending := sendFiles(t, handler, token, roomID, "on its way", binding)
	if _, err := pool.Exec(ctx, `UPDATE attachments SET event_id = NULL WHERE id = $1`, binding); err != nil {
		t.Fatal(err)
	}

	// One whose files were never recorded.
	unrecorded := sendFiles(t, handler, token, roomID, "lost", uploadedIDOf(t, handler, token, roomID, "lost.png", fileOf(t, 600)))
	if _, err := pool.Exec(ctx, `DELETE FROM attachments WHERE event_id = $1`, unrecorded.ID); err != nil {
		t.Fatal(err)
	}

	// And one deleted whole, after a file of its own was, with nothing kept
	// about either.
	first := uploadedIDOf(t, handler, token, roomID, "first.png", fileOf(t, 500))
	whole := sendFiles(t, handler, token, roomID, "", first,
		uploadedIDOf(t, handler, token, roomID, "whole.png", fileOf(t, 700)))
	deleteFile(t, handler, token, first)
	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+roomID+"/messages/"+whole.ID, nil, token, http.StatusCreated)

	for what, id := range map[string]string{
		"a message being sent": sending.ID, "a message whose files were never recorded": unrecorded.ID,
		"a deleted message": whole.ID,
	} {
		if message := messageIn(t, handler, token, roomID, id); len(message.RemovedFiles) != 0 {
			t.Errorf("%s says %v were removed, want nothing said", what, message.RemovedFiles)
		}
	}
	var kept int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM removed_files WHERE event_id = $1`, whole.ID).Scan(&kept); err != nil || kept != 0 {
		t.Errorf("a deleted message leaves %d removals remembered (%v), want none", kept, err)
	}
}

func TestFileDeletionFreesSharedBytesOnce(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	data := fileOf(t, 9000)

	first := uploadedIDOf(t, handler, token, roomID, "one.png", data)
	second := uploadedIDOf(t, handler, token, roomID, "two.png", data)
	sent := sendFiles(t, handler, token, roomID, "twice", first, second)
	if copies := readFiles(t, handler, token, roomID, "").Files[0].Copies; copies != 2 {
		t.Errorf("the list says there are %d copies, want 2", copies)
	}
	if freed := deleteFile(t, handler, token, first); freed != 0 {
		t.Errorf("deleting one of two copies freed %d bytes, want none", freed)
	}
	if message := messageIn(t, handler, token, roomID, sent.ID); !slices.Equal(message.files(), []string{second}) ||
		!slices.Equal(message.RemovedFiles, []string{"photos"}) {
		t.Errorf("the message has files %v and %v removed, want one of each", message.files(), message.RemovedFiles)
	}
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+second, nil, token, http.StatusOK)
	if freed := deleteFile(t, handler, token, second); freed != int64(len(data)) {
		t.Errorf("deleting the last copy freed %d bytes, want %d", freed, len(data))
	}

	// At once, exactly one of them frees the bytes.
	for range 5 {
		copies := []string{
			uploadedIDOf(t, handler, token, roomID, "one.png", data),
			uploadedIDOf(t, handler, token, roomID, "two.png", data),
			uploadedIDOf(t, handler, token, roomID, "three.png", data),
		}
		sendFiles(t, handler, token, roomID, "again", copies...)
		freed := make([]int64, len(copies))
		var deleting sync.WaitGroup
		for i, id := range copies {
			deleting.Go(func() {
				recorder := httptest.NewRecorder()
				request := httptest.NewRequest(http.MethodDelete, "/api/attachments/"+id, nil)
				request.Header.Set("Authorization", "Bearer "+token)
				handler.ServeHTTP(recorder, request)
				var answer struct{ FreedBytes int64 }
				_ = json.Unmarshal(recorder.Body.Bytes(), &answer)
				freed[i] = answer.FreedBytes
			})
		}
		deleting.Wait()
		slices.Sort(freed)
		if !slices.Equal(freed, []int64{0, 0, int64(len(data))}) {
			t.Fatalf("three deletions at once freed %v, want the size once", freed)
		}
	}
}

func TestFileDeletionIsForItsUploaderAndModerators(t *testing.T) {
	b := newBlockingChannel(t)
	stranger := registerAndSignIn(t, b.handler, "stranger")
	send := func(name string) string {
		id := uploadedIDOf(t, b.handler, b.asha, b.roomID, name, fileOf(t, 800))
		sendFiles(t, b.handler, b.asha, b.roomID, "", id)
		return id
	}
	picture := send("secret-name.png")

	refusedWith(t, b.handler, stranger, picture, http.StatusNotFound)
	refusedWith(t, b.handler, b.juma, picture, http.StatusForbidden)
	mustCall(t, b.handler, http.MethodDelete, "/api/attachments/"+picture, nil, "", http.StatusUnauthorized)
	refusedWith(t, b.handler, b.asha, "not-an-identifier", http.StatusNotFound)
	mustCall(t, b.handler, http.MethodGet, "/api/attachments/"+picture, nil, b.asha, http.StatusOK)

	// One not sent yet is nobody's business but its uploader's.
	draft := uploadedIDOf(t, b.handler, b.asha, b.roomID, "draft.png", fileOf(t, 700))
	refusedWith(t, b.handler, b.juma, draft, http.StatusNotFound)
	refusedWith(t, b.handler, b.neema, draft, http.StatusNotFound)
	deleteFile(t, b.handler, b.asha, draft)

	deleteFile(t, b.handler, b.neema, picture)
	log := mustCall(t, b.handler, http.MethodGet, "/api/admin/audit?limit=100&action=file.removed", nil, b.admin, http.StatusOK)
	if strings.Contains(log.Body.String(), "secret-name") {
		t.Error("the audit log names the file")
	}
	if entries := decodeAudit(t, log); len(entries) != 1 {
		t.Errorf("the audit log has %d removals, want the moderator's alone", len(entries))
	}
	detail := auditDetail(t, b.handler, b.admin, "file.removed", picture)
	if uploader, _ := detail["uploader"].(string); !strings.HasPrefix(uploader, "asha@") ||
		detail["size"] != float64(800) || detail["room"] != b.roomID {
		t.Errorf("the audit log says %v, want who uploaded it, its size and where", detail)
	}

	kept := send("kept.png")
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/leave", nil, b.asha, http.StatusNoContent)
	mustCall(t, b.handler, http.MethodGet, "/api/attachments/"+kept, nil, b.asha, http.StatusForbidden)
	deleteFile(t, b.handler, b.asha, kept)
}

func TestFileDeletionLeavesWhatSomethingElseHolds(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")

	later := uploadedIDOf(t, handler, token, roomID, "later.png", testPNG)
	plan, _ := decode(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/scheduled",
		map[string]any{"body": "later", "sendAt": whenSoon(), "attachments": []string{later}},
		token, http.StatusCreated))["id"].(string)
	if code := refusedWith(t, handler, token, later, http.StatusConflict); code != "file_scheduled" {
		t.Errorf("a scheduled file was refused with %q, want file_scheduled", code)
	}
	mustCall(t, handler, http.MethodDelete, "/api/me/scheduled/"+plan, nil, token, http.StatusNoContent)
	deleteFile(t, handler, token, later)

	event, _ := makeEvent(t, handler, token, nil)["id"].(string)
	cover := uploadedIDOf(t, handler, token, event, "cover.png", testPNG)
	sendFiles(t, handler, token, event, "our poster", cover)
	mustCall(t, handler, http.MethodPut, "/api/events/"+event+"/cover",
		map[string]any{"attachmentId": cover}, token, http.StatusOK)
	if code := refusedWith(t, handler, token, cover, http.StatusConflict); code != "file_is_cover" {
		t.Errorf("an event's cover was refused with %q, want file_is_cover", code)
	}
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+cover, nil, token, http.StatusOK)
}

// The sweep that removes an expired message runs later than it expires.
func TestFileDeletionTreatsAnExpiredMessageAsGone(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	id := uploadedIDOf(t, handler, token, roomID, "brief.png", testPNG)
	sent := sendFiles(t, handler, token, roomID, "", id)
	setLifetime(t, handler, token, roomID, sent.ID, "after_sending", 60)
	ageLifetimes(t, roomID, "1 hour")

	refusedWith(t, handler, token, id, http.StatusNotFound)
}

func TestFileDeletionReachesOpenPages(t *testing.T) {
	b := newBlockingChannel(t)
	block(t, b.handler, b.juma, b.asha)
	server := httptest.NewServer(b.handler)
	defer server.Close()

	id := uploadedIDOf(t, b.handler, b.asha, b.roomID, "gone.png", testPNG)
	sent := sendFiles(t, b.handler, b.asha, b.roomID, "look", id)
	since := mustSequence(t, b.handler, b.neema, b.roomID, sent.ID) - 1
	watching := listen(t, server.URL, b.neema, b.roomID, -1)
	blocking := listen(t, server.URL, b.juma, b.roomID, -1)
	deleteFile(t, b.handler, b.asha, id)
	after := sendMessage(t, b.handler, b.neema, b.roomID, "after")

	frame := watching.next(t)
	payload, _ := frame["payload"].(map[string]any)
	if frame["type"] != "file.removed" || frame["roomId"] != b.roomID ||
		payload["eventId"] != sent.ID || payload["attachmentId"] != id || payload["group"] != "photos" {
		t.Errorf("an open page received %v, want the photo's removal", frame)
	}
	// Whoever does not see the message is not told about its files.
	first := blocking.next(t)
	if payload, _ := first["payload"].(map[string]any); payload["id"] != after {
		t.Errorf("somebody who blocked the sender received %v, want only what was said after", first)
	}

	// A page that was away learns it from the message.
	replayed := listen(t, server.URL, b.neema, b.roomID, since).next(t)
	payload, _ = replayed["payload"].(map[string]any)
	if removed, _ := payload["removedFiles"].([]any); payload["id"] != sent.ID || len(removed) != 1 || removed[0] != "photos" {
		t.Errorf("a page coming back received %v, want the message with a photo removed", payload)
	}
}

// Another server's own copy is its own to delete.
func TestFileDeletionOfAFileFromElsewhere(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "peer-key")
	room, founder := sharedRoom(t, handler, peer)
	if described := decode(t, mustCall(t, handler, http.MethodGet, "/api/rooms/"+room, nil, founder, http.StatusOK)); described["federated"] != true {
		t.Error("the channel does not say it is shared with others")
	}

	nonce, _ := events.NewNonce()
	event := events.Event{
		Room: "shared@baraza.test", Sender: "amina@" + peer.host(t), Origin: peer.host(t),
		Type: events.TypeMessageSent, CreatedAt: events.Now(), Nonce: nonce,
	}
	data := fileOf(t, 2000)
	event.Content, _ = json.Marshal(map[string]any{"body": "", "attachments": []map[string]any{{
		"id": "0b6f6f3e-6a4e-4a39-9d87-58c1c0a2a5a1", "filename": "far.mp4", "contentType": "video/mp4",
		"size": len(data), "sha256": digestOf(data),
	}}})
	if err := peer.keyring.Sign(&event); err != nil {
		t.Fatal(err)
	}
	if posted := peer.signed(t, handler, http.MethodPost, "/api/federation/rooms/shared/post",
		map[string]any{"event": event}); posted.Code != http.StatusCreated {
		t.Fatalf("posting from the peer returned %d: %s", posted.Code, posted.Body)
	}

	file := readFiles(t, handler, founder, room, "").Files[0]
	if freed := deleteFile(t, handler, founder, file.ID); freed != 0 {
		t.Errorf("deleting a file never copied here freed %d bytes, want none", freed)
	}
	if message := messageIn(t, handler, founder, room, file.EventID); !slices.Equal(message.RemovedFiles, []string{"videos"}) {
		t.Errorf("the message says %v were removed, want a video", message.RemovedFiles)
	}
}

/*
A file on a message that was deleted, or whose time has come, is refused to
everybody from that moment, though the pass that removes it has still to come,
and another server is refused it too. The message says nothing about it either.
*/
func TestTheFilesOfADeletedMessageAreRefusedAtOnce(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	member := registerAndSignIn(t, handler, "amina")
	joinRoom(t, handler, member, roomID)

	deleted := uploadedIDOf(t, handler, member, roomID, "deleted.png", testPNG)
	gone := sendFiles(t, handler, member, roomID, "deleted", deleted)
	expired := uploadedIDOf(t, handler, member, roomID, "expired.wav", testWAV())
	due := sendFiles(t, handler, member, roomID, "expired", expired)
	for _, id := range []string{deleted, expired} {
		mustCall(t, handler, http.MethodGet, "/api/attachments/"+id, nil, owner, http.StatusOK)
	}

	exec := func(statement, id string) {
		t.Helper()
		if _, err := poolForTest.Exec(context.Background(), statement, id); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE events SET content = '{}', redacted_at = now() WHERE id = $1`, gone.ID)
	setLifetime(t, handler, member, roomID, due.ID, "after_sending", 60)
	exec(`UPDATE message_lifetimes SET expires_at = now() - interval '1 second' WHERE event_id = $1`, due.ID)

	for _, reader := range []string{owner, member} {
		for _, id := range []string{deleted, expired} {
			for _, path := range []string{"", "/preview", "/preview?reveal=1"} {
				if got := call(t, handler, http.MethodGet, "/api/attachments/"+id+path, nil, reader).Code; got != http.StatusNotFound {
					t.Errorf("a file of a message that is gone answers %d at %q, want 404", got, path)
				}
			}
		}
	}
	if left := messageIn(t, handler, owner, roomID, gone.ID); len(left.Attachments) != 0 {
		t.Errorf("a deleted message still lists %v", left.files())
	}
}

// A file something else holds on to is given up on, and is still there.
func TestAFileDeletionThatIsStuckIsGivenUp(t *testing.T) {
	previous := httpapi.SetDeletionLimit(500 * time.Millisecond)
	t.Cleanup(func() { httpapi.SetDeletionLimit(previous) })
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	photo := uploadedIDOf(t, handler, owner, roomID, "beach.png", testPNG)
	sendFiles(t, handler, owner, roomID, "from the trip", photo)

	holding, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holding.Rollback(context.Background()) }()
	if _, err := holding.Exec(t.Context(), "SELECT id FROM attachments WHERE id = $1 FOR UPDATE", photo); err != nil {
		t.Fatal(err)
	}
	answered := make(chan int, 1)
	go func() { answered <- call(t, handler, http.MethodDelete, "/api/attachments/"+photo, nil, owner).Code }()
	select {
	case code := <-answered:
		if code != http.StatusInternalServerError {
			t.Errorf("a deletion that was given up answered %d", code)
		}
	case <-time.After(5 * time.Second):
		_ = holding.Rollback(t.Context())
		<-answered
		t.Fatal("a deletion that is stuck is never given up")
	}
	if err := holding.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+photo, nil, owner, http.StatusOK)
	deleteFile(t, handler, owner, photo)
}
