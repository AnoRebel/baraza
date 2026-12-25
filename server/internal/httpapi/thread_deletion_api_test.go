package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/httpapi"
)

type threadCounts struct {
	ReplyCount  int64 `json:"replyCount"`
	LastReplyAt int64 `json:"lastReplyAt"`
	Unread      int64 `json:"unread"`
}

// countsOf is what the timeline is told of a thread, and whether it is told of
// one at all.
func countsOf(t *testing.T, handler http.Handler, token, roomID, rootID string) (threadCounts, bool) {
	t.Helper()
	summaries := map[string]threadCounts{}
	decodeInto(t, mustCall(t, handler, http.MethodGet, "/api/rooms/"+roomID+"/threads", nil, token, http.StatusOK), &summaries)
	counts, there := summaries[rootID]
	return counts, there
}

func replyID(t *testing.T, handler http.Handler, token, roomID, rootID, body string, files ...string) string {
	t.Helper()
	id, _ := replyIn(t, handler, token, roomID, rootID, map[string]any{"body": body, "attachmentIds": files})["id"].(string)
	return id
}

func emptied(t *testing.T, id string) bool {
	t.Helper()
	_, gone := contentHeld(t, id)
	return gone
}

// deletionsOf counts the deletion events written for a message.
func deletionsOf(t *testing.T, id string) int {
	t.Helper()
	return countOf(t, "SELECT count(*) FROM events WHERE type = 'message.deleted' AND content->>'redacts' = $1", id)
}

func threadRemovals(t *testing.T, handler http.Handler, admin string) []auditEntry {
	t.Helper()
	return decodeAudit(t, call(t, handler, http.MethodGet, "/api/admin/audit?limit=100&action=message.removed", nil, admin))
}

func TestDeletedAndExpiredRepliesAreNotCounted(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	other := registerAndSignIn(t, handler, "amina")
	joinRoom(t, handler, other, roomID)

	rootID := sendMessage(t, handler, owner, roomID, "question")
	first := replyID(t, handler, other, roomID, rootID, "first")
	early, _ := countsOf(t, handler, owner, roomID, rootID)
	second := replyID(t, handler, other, roomID, rootID, "second")
	third := replyID(t, handler, other, roomID, rootID, "third")
	// The time of each is its own, however quickly they were sent.
	for place, id := range []string{second, third} {
		if _, err := poolForTest.Exec(t.Context(), "UPDATE events SET created_at = created_at + $2 WHERE id = $1", id, (place+1)*1000); err != nil {
			t.Fatal(err)
		}
	}
	if counts, _ := countsOf(t, handler, owner, roomID, rootID); counts.ReplyCount != 3 || counts.Unread != 3 || counts.LastReplyAt == early.LastReplyAt {
		t.Fatalf("three replies are counted as %+v", counts)
	}

	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+roomID+"/messages/"+third, nil, other, http.StatusCreated)
	if counts, _ := countsOf(t, handler, owner, roomID, rootID); counts.ReplyCount != 2 || counts.Unread != 2 {
		t.Errorf("with one of three deleted the thread is counted as %+v, want 2 and 2 unread", counts)
	}

	// Its time has come and nothing has been round to remove it yet.
	setLifetime(t, handler, other, roomID, second, "after_sending", 3600)
	if counts, _ := countsOf(t, handler, owner, roomID, rootID); counts.ReplyCount != 2 {
		t.Errorf("a reply with time left is not counted: %+v", counts)
	}
	ageLifetimes(t, roomID, "2 hours")
	if counts, _ := countsOf(t, handler, owner, roomID, rootID); counts != early {
		t.Errorf("with only the first reply left the thread is counted as %+v, want %+v", counts, early)
	}

	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+roomID+"/messages/"+first, nil, other, http.StatusCreated)
	if counts, there := countsOf(t, handler, owner, roomID, rootID); there {
		t.Errorf("a thread with no replies left is counted as %+v", counts)
	}
	shown := mustCall(t, handler, http.MethodGet, "/api/rooms/"+roomID+"/threads/"+rootID, nil, owner, http.StatusOK).Body.String()
	for _, id := range []string{first, third} {
		if !strings.Contains(shown, `"id":"`+id+`"`) {
			t.Errorf("deleted reply %s has no place left in its thread", id)
		}
	}
}

func TestADeletedMessageKeepsItsThreadOpen(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	rootID := sendMessage(t, handler, owner, roomID, "question")
	kept := replyID(t, handler, owner, roomID, rootID, "an answer")

	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+roomID+"/messages/"+rootID, nil, owner, http.StatusCreated)
	if emptied(t, kept) {
		t.Error("deleting a message deleted its reply")
	}
	replyID(t, handler, owner, roomID, rootID, "another")
	if counts, _ := countsOf(t, handler, owner, roomID, rootID); counts.ReplyCount != 2 {
		t.Errorf("the thread of a deleted message is counted as %+v, want 2 replies", counts)
	}
}

func TestOnlyAModeratorDeletesAThread(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	author := registerAndSignIn(t, handler, "amina")
	keeper := registerAndSignIn(t, handler, "bakari")
	joinRoom(t, handler, author, roomID)
	grantInChannel(t, handler, owner, keeper, roomID, "message.delete.any")

	rootID := sendMessage(t, handler, author, roomID, "question")
	reply := replyID(t, handler, author, roomID, rootID, "an answer to myself")
	thread := "/api/rooms/" + roomID + "/messages/" + rootID + "?replies=true"

	mustCall(t, handler, http.MethodDelete, thread, nil, author, http.StatusForbidden)
	// Holding the permission is not being in the conversation.
	mustCall(t, handler, http.MethodDelete, thread, nil, keeper, http.StatusForbidden)
	if room := decode(t, mustCall(t, handler, http.MethodGet, "/api/rooms/"+roomID, nil, keeper, http.StatusOK)); room["mayDeleteAny"] != false {
		t.Errorf("before joining mayDeleteAny is %v, want false", room["mayDeleteAny"])
	}
	if room := decode(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/join", nil, keeper, http.StatusOK)); room["mayDeleteAny"] != true {
		t.Errorf("on joining mayDeleteAny is %v, want true", room["mayDeleteAny"])
	}
	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+roomID+"/messages/"+reply+"?replies=true", nil, keeper, http.StatusBadRequest)
	elsewhere := makeRoom(t, handler, owner, "elsewhere", "public")
	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+elsewhere+"/messages/"+rootID+"?replies=true", nil, owner, http.StatusNotFound)
	if emptied(t, rootID) || emptied(t, reply) {
		t.Fatal("a refused request deleted something")
	}

	// Asking about one conversation says whether this person moderates it.
	for who, want := range map[string]bool{author: false, keeper: true, owner: true} {
		room := decode(t, mustCall(t, handler, http.MethodGet, "/api/rooms/"+roomID, nil, who, http.StatusOK))
		if room["mayDeleteAny"] != want {
			t.Errorf("mayDeleteAny is %v, want %v", room["mayDeleteAny"], want)
		}
	}
	if room := decode(t, mustCall(t, handler, http.MethodGet, "/api/rooms/"+elsewhere, nil, keeper, http.StatusOK)); room["mayDeleteAny"] != false {
		t.Errorf("mayDeleteAny is %v in a conversation they do not moderate", room["mayDeleteAny"])
	}

	// So does changing it, whose answer takes the place of the one held.
	if room := decode(t, mustCall(t, handler, http.MethodPatch, "/api/rooms/"+roomID, map[string]string{"topic": "tea"}, owner, http.StatusOK)); room["mayDeleteAny"] != true {
		t.Errorf("after a change mayDeleteAny is %v, want true", room["mayDeleteAny"])
	}

	mustCall(t, handler, http.MethodDelete, thread, nil, keeper, http.StatusCreated)
	if !emptied(t, rootID) || !emptied(t, reply) {
		t.Error("a moderator of the channel left something of the thread")
	}
}

func TestDeletingAThreadTakesEveryReply(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	other := registerAndSignIn(t, handler, "amina")
	joinRoom(t, handler, other, roomID)
	server := httptest.NewServer(handler)
	defer server.Close()

	// The moderator's own, whose replies are not.
	rootID := sendMessage(t, handler, owner, roomID, "swali")
	photo := uploadedIDOf(t, handler, other, roomID, "beach.png", testPNG)
	replies := []string{
		replyID(t, handler, other, roomID, rootID, "nyangumi mmoja", photo),
		replyID(t, handler, owner, roomID, rootID, "nyangumi wawili"),
	}
	already := replyID(t, handler, other, roomID, rootID, "nyangumi watatu")
	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+roomID+"/messages/"+already, nil, other, http.StatusCreated)
	bystanding := sendMessage(t, handler, other, roomID, "nyangumi baki")
	watching := listen(t, server.URL, other, roomID, -1)

	thread := "/api/rooms/" + roomID + "/messages/" + rootID + "?replies=true"
	deletion, _ := decode(t, mustCall(t, handler, http.MethodDelete, thread, nil, owner, http.StatusCreated))["id"].(string)

	for _, id := range append(replies, rootID) {
		if !emptied(t, id) || deletionsOf(t, id) != 1 {
			t.Errorf("%s is emptied: %v, with %d deletions written, want one", id, emptied(t, id), deletionsOf(t, id))
		}
	}
	if written := deletionsOf(t, already); written != 1 {
		t.Errorf("a reply already deleted has %d deletions written, want the one", written)
	}
	// One for each reply and then the message's own.
	if told := watching.until(t, deletion); len(told) != len(replies)+1 {
		t.Errorf("an open page was told of %d deletions, want %d", len(told), len(replies)+1)
	}
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+photo, nil, other, http.StatusNotFound)
	if files := countOf(t, "SELECT count(*) FROM attachments WHERE id = $1", photo); files != 0 {
		t.Error("a reply's file is still kept")
	}
	if found := searchHits(t, handler, owner, "nyangumi"); !slices.Equal(found, []string{bystanding}) {
		t.Errorf("search finds %v, want only the message outside the thread", found)
	}
	if _, there := countsOf(t, handler, owner, roomID, rootID); there {
		t.Error("the thread still counts replies")
	}

	// Once in the audit log, saying how many and nothing they said.
	entries := threadRemovals(t, handler, owner)
	if len(entries) != 1 || entries[0].TargetID != rootID || !strings.Contains(entries[0].Detail, `"replies": 2`) && !strings.Contains(entries[0].Detail, `"replies":2`) {
		t.Errorf("the audit log holds %+v, want one entry for the thread with its 2 replies", entries)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Detail, "nyangumi") || strings.Contains(entry.Detail, "swali") {
			t.Errorf("the audit log says what was removed: %s", entry.Detail)
		}
	}

	// Asked again, there is nothing to do.
	before := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", roomID)
	mustCall(t, handler, http.MethodDelete, thread, nil, owner, http.StatusNoContent)
	if after := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", roomID); after != before {
		t.Errorf("asking again wrote %d events", after-before)
	}
	if entries := threadRemovals(t, handler, owner); len(entries) != 1 {
		t.Errorf("asking again left %d audit entries, want the one", len(entries))
	}

	// A reply sent since is.
	late := replyID(t, handler, other, roomID, rootID, "nyangumi wanne")
	mustCall(t, handler, http.MethodDelete, thread, nil, owner, http.StatusNoContent)
	if !emptied(t, late) || deletionsOf(t, rootID) != 1 {
		t.Error("a reply to a message already deleted could not be deleted with its thread")
	}
}

/*
Stopped half way, the message is still there and what went is on record. The
reply it stopped at is whole, so asking again tells everybody of it too.
*/
func TestDeletingAThreadCanBeFinishedAfterAFailure(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	rootID := sendMessage(t, handler, owner, roomID, "question")
	replies := []string{
		replyID(t, handler, owner, roomID, rootID, "one"),
		replyID(t, handler, owner, roomID, rootID, "two"),
		replyID(t, handler, owner, roomID, rootID, "three"),
	}
	run := func(statement string) {
		t.Helper()
		if _, err := poolForTest.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	run(`CREATE OR REPLACE FUNCTION refuse_for_test() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'refused for the test'; END $$ LANGUAGE plpgsql`)
	t.Cleanup(func() {
		_, _ = poolForTest.Exec(context.Background(), "DROP FUNCTION IF EXISTS refuse_for_test CASCADE")
	})
	run(`CREATE OR REPLACE TRIGGER refuse_for_test BEFORE INSERT ON events FOR EACH ROW
		WHEN (NEW.type = 'message.deleted' AND NEW.content->>'redacts' = '` + replies[1] + `') EXECUTE FUNCTION refuse_for_test()`)

	thread := "/api/rooms/" + roomID + "/messages/" + rootID + "?replies=true"
	mustCall(t, handler, http.MethodDelete, thread, nil, owner, http.StatusInternalServerError)
	if !emptied(t, replies[0]) || emptied(t, replies[1]) || emptied(t, replies[2]) || emptied(t, rootID) {
		t.Error("stopping at the second reply did not leave it, the third and the message")
	}
	if detail := auditDetail(t, handler, owner, "message.removed", rootID); detail["replies"] != float64(1) || detail["complete"] != false {
		t.Errorf("one reply went and the audit log says %v, want that and that it is not complete", detail)
	}

	run("DROP FUNCTION refuse_for_test CASCADE")
	mustCall(t, handler, http.MethodDelete, thread, nil, owner, http.StatusCreated)
	for _, id := range append(replies, rootID) {
		if !emptied(t, id) || deletionsOf(t, id) != 1 {
			t.Errorf("%s is emptied: %v, with %d deletions written, want one", id, emptied(t, id), deletionsOf(t, id))
		}
	}
	if entries := threadRemovals(t, handler, owner); len(entries) != 2 {
		t.Errorf("the audit log holds %d entries, want one for each request", len(entries))
	}
	detail := auditDetail(t, handler, owner, "message.removed", rootID)
	if _, said := detail["complete"]; detail["replies"] != float64(2) || said {
		t.Errorf("once finished the audit log says %v, want the other two replies and no more", detail)
	}
}

// A message that could not be emptied is not said to be deleted: it is whole,
// and can be deleted again.
func TestADeletionThatFailsLeavesTheMessageWhole(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	other := registerAndSignIn(t, handler, "amina")
	joinRoom(t, handler, other, roomID)
	photo := uploadedIDOf(t, handler, owner, roomID, "beach.png", testPNG)
	message := sendFiles(t, handler, owner, roomID, "nyangumi", photo).ID

	for _, statement := range []string{
		`CREATE OR REPLACE FUNCTION refuse_for_test() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'refused for the test'; END $$ LANGUAGE plpgsql`,
		`CREATE OR REPLACE TRIGGER refuse_for_test BEFORE UPDATE OF redacted_at ON events FOR EACH ROW
			WHEN (NEW.id = '` + message + `') EXECUTE FUNCTION refuse_for_test()`,
	} {
		if _, err := poolForTest.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = poolForTest.Exec(context.Background(), "DROP FUNCTION IF EXISTS refuse_for_test CASCADE")
	})

	path := "/api/rooms/" + roomID + "/messages/" + message
	mustCall(t, handler, http.MethodDelete, path, nil, owner, http.StatusInternalServerError)
	if written := deletionsOf(t, message); written != 0 || emptied(t, message) {
		t.Errorf("a deletion that failed wrote %d events, and the message is emptied: %v", written, emptied(t, message))
	}
	if found := searchHits(t, handler, other, "nyangumi"); !slices.Equal(found, []string{message}) {
		t.Errorf("search finds %v, want the message", found)
	}
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+photo, nil, other, http.StatusOK)

	if _, err := poolForTest.Exec(t.Context(), "DROP FUNCTION refuse_for_test CASCADE"); err != nil {
		t.Fatal(err)
	}
	mustCall(t, handler, http.MethodDelete, path, nil, owner, http.StatusCreated)
	if written := deletionsOf(t, message); written != 1 || !emptied(t, message) {
		t.Errorf("deleted again, %d events are written and the message is emptied: %v", written, emptied(t, message))
	}
}

// Somebody who asks and goes away has still asked, for the files as for the
// words.
func TestADeletionIsFinishedForSomebodyWhoHasGone(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	photo := uploadedIDOf(t, handler, owner, roomID, "beach.png", testPNG)
	message := sendFiles(t, handler, owner, roomID, "nyangumi", photo).ID

	holding, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holding.Rollback(context.Background()) }()
	if _, err := holding.Exec(t.Context(), "SELECT id FROM events WHERE id = $1 FOR UPDATE", message); err != nil {
		t.Fatal(err)
	}

	asking, leave := context.WithCancel(t.Context())
	defer leave()
	request := httptest.NewRequest(http.MethodDelete, "/api/rooms/"+roomID+"/messages/"+message, nil).WithContext(asking)
	request.Header.Set("Authorization", "Bearer "+owner)
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(recorder, request)
	}()
	for until := time.Now().Add(10 * time.Second); countOf(t,
		"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") == 0; {
		if time.Now().After(until) {
			t.Fatal("the deletion never came to the message")
		}
		time.Sleep(10 * time.Millisecond)
	}
	leave()
	time.Sleep(100 * time.Millisecond)
	if err := holding.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-done

	if written := deletionsOf(t, message); written != 1 || !emptied(t, message) {
		t.Errorf("%d events are written and the message is emptied: %v (answered %d)", written, emptied(t, message), recorder.Code)
	}
	if files := countOf(t, "SELECT count(*) FROM attachments WHERE id = $1", photo); files != 0 {
		t.Error("its file is still kept")
	}
}

/*
A message something else holds on to is given up on, and is whole. The reply
before it has gone, and the conversation goes on meanwhile.
*/
func TestADeletionThatIsStuckIsGivenUp(t *testing.T) {
	previous := httpapi.SetDeletionLimit(500 * time.Millisecond)
	t.Cleanup(func() { httpapi.SetDeletionLimit(previous) })
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	rootID := sendMessage(t, handler, owner, roomID, "question")
	free := replyID(t, handler, owner, roomID, rootID, "first")
	held := replyID(t, handler, owner, roomID, rootID, "second")

	holding, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holding.Rollback(context.Background()) }()
	if _, err := holding.Exec(t.Context(), "SELECT id FROM events WHERE id = $1 FOR UPDATE", held); err != nil {
		t.Fatal(err)
	}

	messages := "/api/rooms/" + roomID + "/messages/"
	for _, path := range []string{messages + held, messages + rootID + "?replies=true"} {
		answered := make(chan int, 1)
		go func() { answered <- call(t, handler, http.MethodDelete, path, nil, owner).Code }()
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
		if emptied(t, held) || emptied(t, rootID) || deletionsOf(t, held) != 0 {
			t.Fatal("a deletion that was given up left something of itself")
		}
	}
	if !emptied(t, free) {
		t.Error("the reply before the one held is still there")
	}
	if detail := auditDetail(t, handler, owner, "message.removed", rootID); detail["replies"] != float64(1) || detail["complete"] != false {
		t.Errorf("the audit log says %v", detail)
	}
	// Still held, and nobody waits for it.
	sendMessage(t, handler, owner, roomID, "meanwhile")

	if err := holding.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	mustCall(t, handler, http.MethodDelete, messages+rootID+"?replies=true", nil, owner, http.StatusCreated)
	if !emptied(t, held) || !emptied(t, rootID) {
		t.Error("deleted again, something of the thread is left")
	}
}

// The limit is for one message: a long thread may take longer than that.
func TestALongThreadIsNotGivenUp(t *testing.T) {
	previous := httpapi.SetDeletionLimit(1500 * time.Millisecond)
	t.Cleanup(func() { httpapi.SetDeletionLimit(previous) })
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	rootID := sendMessage(t, handler, owner, roomID, "question")
	for range 5 {
		replyID(t, handler, owner, roomID, rootID, "an answer")
	}
	for _, statement := range []string{
		`CREATE OR REPLACE FUNCTION slow_for_test() RETURNS trigger AS $$ BEGIN PERFORM pg_sleep(0.35); RETURN NEW; END $$ LANGUAGE plpgsql`,
		`CREATE OR REPLACE TRIGGER slow_for_test BEFORE INSERT ON events FOR EACH ROW
			WHEN (NEW.type = 'message.deleted') EXECUTE FUNCTION slow_for_test()`,
	} {
		if _, err := poolForTest.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = poolForTest.Exec(context.Background(), "DROP FUNCTION IF EXISTS slow_for_test CASCADE")
	})
	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+roomID+"/messages/"+rootID+"?replies=true", nil, owner, http.StatusCreated)
}

// Where another server is the home, everything goes here and nothing is
// written, as for one message.
func TestDeletingAThreadOfAnotherServersChannel(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	rootID := sendMessage(t, handler, owner, roomID, "question")
	reply := replyID(t, handler, owner, roomID, rootID, "answer")
	if _, err := poolForTest.Exec(t.Context(), "UPDATE rooms SET home_server = 'elsewhere.example' WHERE id = $1", roomID); err != nil {
		t.Fatal(err)
	}
	before := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", roomID)

	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+roomID+"/messages/"+rootID+"?replies=true", nil, owner, http.StatusNoContent)
	if !emptied(t, rootID) || !emptied(t, reply) {
		t.Error("something of the thread is still held here")
	}
	if after := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", roomID); after != before {
		t.Errorf("%d events were written in another server's channel", after-before)
	}
	if entries := threadRemovals(t, handler, owner); len(entries) != 1 {
		t.Errorf("the audit log holds %d entries, want one", len(entries))
	}
}
