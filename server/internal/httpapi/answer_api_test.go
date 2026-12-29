package httpapi_test

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/push"
)

// answerTo answers a message by its identifier, whatever the server says.
func answerTo(t *testing.T, handler http.Handler, token, roomID, eventID, body, clientToken string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages/"+eventID+"/answer",
		map[string]any{"body": body, "clientToken": clientToken}, token)
}

// answered is the message an answer became.
func answered(t *testing.T, handler http.Handler, token, roomID, eventID, body string) map[string]any {
	t.Helper()
	recorder := answerTo(t, handler, token, roomID, eventID, body, "")
	if recorder.Code != http.StatusCreated {
		t.Fatalf("answering returned %d: %s", recorder.Code, recorder.Body)
	}
	return decode(t, recorder)
}

func seenUpTo(t *testing.T, handler http.Handler, token, roomID, eventID string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages/"+eventID+"/seen", nil, token)
}

// unreadReplies is how many replies of a thread wait for somebody.
func unreadReplies(t *testing.T, handler http.Handler, token, roomID, rootID string) int64 {
	t.Helper()
	counts, _ := countsOf(t, handler, token, roomID, rootID)
	return counts.Unread
}

func TestAnAnswerGoesWhereTheMessageWas(t *testing.T) {
	b := newBlockingChannel(t)
	said := sendMessage(t, b.handler, b.juma, b.roomID, "are you coming?")

	reply := answered(t, b.handler, b.asha, b.roomID, said, "  yes  ")
	content, _ := reply["content"].(map[string]any)
	if reply["threadRoot"] != nil || content["body"] != "yes" {
		t.Errorf("an answer in the channel came back as %v", reply)
	}
	if sent := messagesIn(t, b.handler, b.juma, b.roomID); sent[len(sent)-1].Content["body"] != "yes" {
		t.Errorf("the channel ends with %v, want the answer", sent[len(sent)-1])
	}

	inThread := replyID(t, b.handler, b.juma, b.roomID, said, "and your sister?")
	reply = answered(t, b.handler, b.asha, b.roomID, inThread, "she is too")
	if reply["threadRoot"] != said {
		t.Errorf("an answer to a reply has the thread %v, want %s", reply["threadRoot"], said)
	}

	// The first message going leaves its thread open, as it does to a reply.
	mustCall(t, b.handler, http.MethodDelete, "/api/rooms/"+b.roomID+"/messages/"+said, nil, b.juma, http.StatusCreated)
	if reply = answered(t, b.handler, b.asha, b.roomID, inThread, "still here"); reply["threadRoot"] != said {
		t.Errorf("an answer in the thread of a deleted message has the thread %v, want %s", reply["threadRoot"], said)
	}

	direct := openDirectWith(t, b.handler, b.juma, "asha")
	private := sendMessage(t, b.handler, b.juma, direct, "between us")
	answered(t, b.handler, b.asha, direct, private, "of course")
	if sent := messagesIn(t, b.handler, b.juma, direct); len(sent) != 2 || sent[1].Content["body"] != "of course" {
		t.Errorf("the direct conversation holds %v, want the answer last", sent)
	}
}

func TestAnAnswerMarksItRead(t *testing.T) {
	b := newBlockingChannel(t)
	first := sendMessage(t, b.handler, b.juma, b.roomID, "one")
	second := sendMessage(t, b.handler, b.juma, b.roomID, "two")
	sendMessage(t, b.handler, b.juma, b.roomID, "three")

	answered(t, b.handler, b.asha, b.roomID, second, "yes")
	if unread := b.unread(t, b.asha); unread != 1 {
		t.Errorf("%v messages are unread after answering the second of three, want 1", unread)
	}
	answered(t, b.handler, b.asha, b.roomID, first, "to the first")
	if unread := b.unread(t, b.asha); unread != 1 {
		t.Errorf("%v messages are unread after answering an earlier one, want 1", unread)
	}
	// Read, and not on her screen: a message that goes some time after being
	// seen has not been seen yet.
	if views := viewsOf(t, second); len(views) != 0 {
		t.Errorf("answering recorded that the message was on a screen: %v", views)
	}

	// In a thread, as far as the message answered and not as far as the answer:
	// what came between was never announced to her, being part of a burst.
	replyID(t, b.handler, b.asha, b.roomID, first, "I follow this")
	early := replyID(t, b.handler, b.juma, b.roomID, first, "early")
	late := replyID(t, b.handler, b.juma, b.roomID, first, "late")
	answered(t, b.handler, b.asha, b.roomID, early, "to the early one")
	if unread := unreadReplies(t, b.handler, b.asha, b.roomID, first); unread != 1 {
		t.Errorf("%d replies are unread after answering the first of two, want 1", unread)
	}
	answered(t, b.handler, b.asha, b.roomID, late, "to the late one")
	answered(t, b.handler, b.asha, b.roomID, early, "to the early one again")
	if unread := unreadReplies(t, b.handler, b.asha, b.roomID, first); unread != 0 {
		t.Errorf("%d replies are unread after answering both, want none", unread)
	}
	if unread := b.unread(t, b.asha); unread != 1 {
		t.Errorf("answering in a thread left %v of the channel unread, want 1", unread)
	}
}

func TestAnAnswerTwiceIsPostedOnce(t *testing.T) {
	b := newBlockingChannel(t)
	said := sendMessage(t, b.handler, b.juma, b.roomID, "are you coming?")

	first := answerTo(t, b.handler, b.asha, b.roomID, said, "yes", "one-token")
	if first.Code != http.StatusCreated {
		t.Fatalf("answering returned %d: %s", first.Code, first.Body)
	}
	id := decode(t, first)["id"]
	posted := func() int {
		return countOf(t, "SELECT count(*) FROM events WHERE room_id = $1 AND content->>'body' = 'yes'", b.roomID)
	}

	again := answerTo(t, b.handler, b.asha, b.roomID, said, "yes", "one-token")
	if again.Code != http.StatusCreated || decode(t, again)["id"] != id || posted() != 1 {
		t.Errorf("answering again returned %d %s, and %d answers are posted", again.Code, again.Body, posted())
	}

	// A message that goes once everyone has read it may go because of the answer.
	// The answer was sent all the same, and must not be reported as lost.
	mustCall(t, b.handler, http.MethodDelete, "/api/rooms/"+b.roomID+"/messages/"+said, nil, b.juma, http.StatusCreated)
	again = answerTo(t, b.handler, b.asha, b.roomID, said, "yes", "one-token")
	if again.Code != http.StatusCreated || decode(t, again)["id"] != id || posted() != 1 {
		t.Errorf("answering again once the message had gone returned %d %s, and %d answers are posted",
			again.Code, again.Body, posted())
	}
}

// hold keeps others from a table, as far as a mode of lock does, until what it
// returns is called.
func hold(t *testing.T, table, mode string) (release func()) {
	t.Helper()
	holding, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holding.Rollback(context.Background()) })
	if _, err := holding.Exec(t.Context(), "LOCK TABLE "+table+" IN "+mode+" MODE"); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := holding.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// holdTokens stops messages where they are written and their tokens are not yet
// kept.
func holdTokens(t *testing.T) (release func()) {
	t.Helper()
	return hold(t, "event_idempotency", "SHARE")
}

// waitForHeld waits for so many requests, at least, to be waiting for a lock.
func waitForHeld(t *testing.T, want int) {
	t.Helper()
	for until := time.Now().Add(10 * time.Second); countOf(t,
		"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") < want; {
		if time.Now().After(until) {
			t.Fatalf("there were never %d requests waiting", want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// callOn is call over a connection that may drop, without waiting for it.
func callOn(connection context.Context, handler http.Handler, path, body, token string) <-chan *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(connection)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		done <- recorder
	}()
	return done
}

// The connection drops while the answer is being written. It is posted all the
// same, and trying again does not post a second.
func TestAnAnswerIsFinishedForSomebodyWhoHasGone(t *testing.T) {
	b := newBlockingChannel(t)
	said := sendMessage(t, b.handler, b.juma, b.roomID, "are you coming?")
	release := holdTokens(t)

	connection, drop := context.WithCancel(t.Context())
	defer drop()
	done := callOn(connection, b.handler, "/api/rooms/"+b.roomID+"/messages/"+said+"/answer",
		`{"body":"yes","clientToken":"one-token"}`, b.asha)
	waitForHeld(t, 1)
	drop()
	time.Sleep(100 * time.Millisecond)
	release()
	<-done

	posted := func() int {
		return countOf(t, "SELECT count(*) FROM events WHERE room_id = $1 AND content->>'body' = 'yes'", b.roomID)
	}
	if posted() != 1 {
		t.Errorf("%d answers are posted once the connection dropped, want 1", posted())
	}
	if unread := b.unread(t, b.asha); unread != 0 {
		t.Errorf("%v messages are unread after answering the only one", unread)
	}
	if again := answerTo(t, b.handler, b.asha, b.roomID, said, "yes", "one-token"); again.Code != http.StatusCreated || posted() != 1 {
		t.Errorf("trying again returned %d %s, and %d answers are posted", again.Code, again.Body, posted())
	}
}

// Trying again while the first is still being written, its connection gone, is
// one message, whichever way it is sent.
func TestTryingAgainMeanwhileIsOneMessage(t *testing.T) {
	b := newBlockingChannel(t)
	said := sendMessage(t, b.handler, b.juma, b.roomID, "are you coming?")
	conversation := "/api/rooms/" + b.roomID
	for how, path := range map[string]string{
		"answering":            conversation + "/messages/" + said + "/answer",
		"sending":              conversation + "/messages",
		"replying in a thread": conversation + "/threads/" + said + "/replies",
	} {
		body := `{"body":"` + how + `","clientToken":"` + how + `"}`
		release := holdTokens(t)
		connection, drop := context.WithCancel(t.Context())
		first := callOn(connection, b.handler, path, body, b.asha)
		waitForHeld(t, 1)
		// Both are being written at once, and then the first has gone.
		second := callOn(t.Context(), b.handler, path, body, b.asha)
		waitForHeld(t, 2)
		drop()
		time.Sleep(100 * time.Millisecond)
		release()
		<-first

		again := <-second
		if again.Code != http.StatusCreated {
			t.Fatalf("%s again returned %d: %s", how, again.Code, again.Body)
		}
		var id string
		posted := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1 AND content->>'body' = $2", b.roomID, how)
		if err := poolForTest.QueryRow(t.Context(),
			"SELECT id FROM events WHERE room_id = $1 AND content->>'body' = $2 LIMIT 1", b.roomID, how).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if posted != 1 || decode(t, again)["id"] != id {
			t.Errorf("%s twice at once posted %d messages and returned %s", how, posted, again.Body)
		}
	}
}

// The connection drops when a message is stored and what follows it is not yet
// done. All of it is done: whoever has the conversation open is shown it, with its
// files, and somebody who replied follows the thread.
func TestWhatFollowsAMessageSurvivesItsConnection(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	said := sendMessage(t, b.handler, b.juma, b.roomID, "are you coming?")
	direct := openDirectWith(t, b.handler, b.juma, "asha")
	private := sendMessage(t, b.handler, b.juma, direct, "forwarded")
	scheduled := decode(t, mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/scheduled", map[string]any{
		"body": "scheduled", "sendAt": whenSoon(),
		"attachments": []string{uploadedID(t, b.handler, b.asha, b.roomID, "scheduled.png")},
	}, b.asha, http.StatusCreated))["id"].(string)
	file := `,"attachmentIds":["` + uploadedID(t, b.handler, b.asha, b.roomID, "reply.png") + `"]`

	conversation := "/api/rooms/" + b.roomID
	for _, sent := range []struct {
		body, path, request string
		// Held where the message is shown, or where its files are attached.
		mode  string
		files int
	}{
		{"sent", conversation + "/messages", `{"body":"sent"}`, "ACCESS EXCLUSIVE", 0},
		{"replied", conversation + "/threads/" + said + "/replies", `{"body":"replied"` + file + `}`, "SHARE", 1},
		{"forwarded", "/api/rooms/" + direct + "/messages/" + private + "/forward", `{"to":"` + b.roomID + `"}`, "ACCESS EXCLUSIVE", 0},
		{"scheduled", "/api/me/scheduled/" + scheduled + "/send", `{}`, "SHARE", 1},
	} {
		t.Run(sent.body, func(t *testing.T) {
			watching := listen(t, server.URL, b.juma, b.roomID, -1)
			release := hold(t, "attachments", sent.mode)
			connection, drop := context.WithCancel(t.Context())
			defer drop()
			done := callOn(connection, b.handler, sent.path, sent.request, b.asha)
			waitForHeld(t, 1)
			drop()
			time.Sleep(100 * time.Millisecond)
			release()
			<-done

			for {
				payload, _ := watching.next(t)["payload"].(map[string]any)
				content, _ := payload["content"].(map[string]any)
				if content["body"] != sent.body {
					continue
				}
				if files, _ := payload["attachments"].([]any); len(files) != sent.files {
					t.Errorf("the message was shown with the files %v, want %d", files, sent.files)
				}
				break
			}
		})
	}
	if following := countOf(t, "SELECT count(*) FROM thread_reads WHERE root_event_id = $1 AND user_id = $2 AND following",
		said, accountID(t, b.handler, b.asha)); following != 1 {
		t.Error("whoever replied does not follow the thread")
	}
	if unsent := countOf(t, "SELECT count(*) FROM scheduled_messages WHERE id = $1 AND sent_event_id IS NULL", scheduled); unsent != 0 {
		t.Error("the scheduled message was sent and is still to be sent")
	}
}

// A token kept for a message in another conversation is refused, and nothing
// that would follow a message is done.
func TestATokenBelongsToOneConversation(t *testing.T) {
	b := newBlockingChannel(t)
	other := openDirectWith(t, b.handler, b.asha, "juma")
	if sent := call(t, b.handler, http.MethodPost, "/api/rooms/"+other+"/messages",
		map[string]any{"body": "elsewhere", "clientToken": "used"}, b.asha); sent.Code != http.StatusCreated {
		t.Fatalf("sending returned %d: %s", sent.Code, sent.Body)
	}
	said := sendMessage(t, b.handler, b.juma, b.roomID, "are you coming?")
	mine := sendMessage(t, b.handler, b.juma, other, "just us")
	serverOf(b.handler).WaitForBackground()
	before := countOf(t, "SELECT count(*) FROM events")

	conversation := "/api/rooms/" + b.roomID + "/messages"
	for how, request := range map[string]struct {
		path string
		body map[string]any
	}{
		"answering":            {conversation + "/" + said + "/answer", map[string]any{"body": "yes"}},
		"sending":              {conversation, map[string]any{"body": "yes"}},
		"replying in a thread": {"/api/rooms/" + b.roomID + "/threads/" + said + "/replies", map[string]any{"body": "yes"}},
		"forwarding":           {"/api/rooms/" + other + "/messages/" + mine + "/forward", map[string]any{"to": b.roomID}},
	} {
		request.body["clientToken"] = "used"
		if got := call(t, b.handler, http.MethodPost, request.path, request.body, b.asha); got.Code != http.StatusConflict {
			t.Errorf("%s with a token used in another conversation returned %d: %s", how, got.Code, got.Body)
		}
	}
	serverOf(b.handler).WaitForBackground()
	if after := countOf(t, "SELECT count(*) FROM events"); after != before {
		t.Errorf("%d events were written", after-before)
	}
	if unread := b.unread(t, b.asha); unread != 1 {
		t.Errorf("%v messages are unread, want the one that was not answered", unread)
	}
	if heard := countOf(t, "SELECT count(*) FROM notifications WHERE reason = 'forward'"); heard != 0 {
		t.Errorf("%d people were told of a message forwarded nowhere", heard)
	}
}

func TestAnAnswerIsRefusedAsSendingIs(t *testing.T) {
	b := newBlockingChannel(t)
	said := sendMessage(t, b.handler, b.juma, b.roomID, "are you coming?")
	send := func(token, roomID string) *httptest.ResponseRecorder {
		return call(t, b.handler, http.MethodPost, "/api/rooms/"+roomID+"/messages", map[string]any{"body": "yes"}, token)
	}

	// Who may not post is refused in the words sending refuses them in.
	asSending := func(who, token, roomID, eventID string, want int) {
		t.Helper()
		refused, sending := answerTo(t, b.handler, token, roomID, eventID, "yes", ""), send(token, roomID)
		if refused.Code != want || refused.Code != sending.Code || refused.Body.String() != sending.Body.String() {
			t.Errorf("%s answering was told %d %s, and sending %d %s", who,
				refused.Code, refused.Body, sending.Code, sending.Body)
		}
	}
	outsider := registerAndSignIn(t, b.handler, "outsider")
	asSending("a non-member", outsider, b.roomID, said, http.StatusForbidden)
	direct := openDirectWith(t, b.handler, b.juma, "asha")
	private := sendMessage(t, b.handler, b.juma, direct, "between us")
	asSending("somebody outside a direct conversation", outsider, direct, private, http.StatusNotFound)

	// Silenced, and then banned.
	joinRoom(t, b.handler, outsider, b.roomID)
	for _, step := range []struct {
		how  string
		want int
	}{{"restrictions", http.StatusCreated}, {"bans", http.StatusNoContent}} {
		mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/"+step.how,
			map[string]any{"user": accountID(t, b.handler, outsider), "reason": "cool off", "hours": 1}, b.admin, step.want)
		asSending("somebody under "+step.how, outsider, b.roomID, said, http.StatusForbidden)
	}
	if empty := answerTo(t, b.handler, b.asha, b.roomID, said, "  ", ""); empty.Code != http.StatusBadRequest {
		t.Errorf("an empty answer returned %d", empty.Code)
	}

	// What the reader cannot see is answered as what does not exist.
	deleted := sendMessage(t, b.handler, b.juma, b.roomID, "a mistake")
	mustCall(t, b.handler, http.MethodDelete, "/api/rooms/"+b.roomID+"/messages/"+deleted, nil, b.juma, http.StatusCreated)
	expired := sendMessage(t, b.handler, b.juma, b.roomID, "for a while")
	if got := setLifetime(t, b.handler, b.juma, b.roomID, expired, "after_sending", 60); got.Code != http.StatusOK {
		t.Fatalf("setting a lifetime returned %d: %s", got.Code, got.Body)
	}
	ageLifetimes(t, b.roomID, "1 hour")
	zuri := registerAndSignIn(t, b.handler, "zuri")
	joinRoom(t, b.handler, zuri, b.roomID)
	fromBlocked := sendMessage(t, b.handler, zuri, b.roomID, "hello?")
	underBlocked := replyID(t, b.handler, b.juma, b.roomID, fromBlocked, "hello")
	block(t, b.handler, b.asha, zuri)
	block(t, b.handler, b.neema, zuri)
	var join string
	if err := poolForTest.QueryRow(t.Context(),
		"SELECT id FROM events WHERE room_id = $1 AND type = 'member.joined' LIMIT 1", b.roomID).Scan(&join); err != nil {
		t.Fatal(err)
	}

	missing := answerTo(t, b.handler, b.asha, b.roomID, "$nothing", "yes", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("answering what does not exist returned %d: %s", missing.Code, missing.Body)
	}
	for what, eventID := range map[string]string{
		"a deleted message": deleted, "an expired message": expired,
		"a blocked person's message": fromBlocked, "a reply in a blocked person's thread": underBlocked,
		"another conversation's message": private, "somebody joining": join,
	} {
		if got := answerTo(t, b.handler, b.asha, b.roomID, eventID, "yes", ""); got.Code != missing.Code || got.Body.String() != missing.Body.String() {
			t.Errorf("answering %s returned %d: %s", what, got.Code, got.Body)
		}
		if got := seenUpTo(t, b.handler, b.asha, b.roomID, eventID); got.Code != missing.Code || got.Body.String() != missing.Body.String() {
			t.Errorf("marking %s as seen returned %d: %s", what, got.Code, got.Body)
		}
	}
	if posted := countOf(t, "SELECT count(*) FROM events WHERE content->>'body' = 'yes'"); posted != 0 {
		t.Errorf("%d refused answers were posted", posted)
	}

	// A moderator is shown a blocked person's message, and may answer it.
	answered(t, b.handler, b.neema, b.roomID, fromBlocked, "hello, Zuri")
}

func TestAnAnswerReachesTheHostingBaraza(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	room, founder := replicaOf(t, handler, peer)
	message := messageFrom(t, peer, 7)
	deliver(t, handler, peer, message)
	before := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", room)

	reply := answered(t, handler, founder, room, message.ID, " hello from here ")
	if len(peer.posted) != 1 || string(peer.posted[0].Content) != `{"body":"hello from here"}` {
		t.Fatalf("the hosting baraza was sent %+v", peer.posted)
	}
	if reply["id"] != peer.posted[0].ID || reply["sequence"] != 100.0 || reply["sender"] != peer.posted[0].Sender {
		t.Errorf("the answer came back as %v", reply)
	}
	if after := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", room); after != before {
		t.Error("an answer to be numbered elsewhere was written here")
	}
	if read := countOf(t, "SELECT read_sequence FROM room_members WHERE room_id = $1 AND user_id = $2",
		room, accountID(t, handler, founder)); read != 7 {
		t.Errorf("the conversation is read up to %d, want 7", read)
	}

	if empty := answerTo(t, handler, founder, room, message.ID, " ", ""); empty.Code != http.StatusBadRequest {
		t.Errorf("an empty answer returned %d", empty.Code)
	}
	if missing := answerTo(t, handler, founder, room, "$nothing", "hello", ""); missing.Code != http.StatusNotFound || len(peer.posted) != 1 {
		t.Errorf("answering what does not exist returned %d, and %d messages were sent on", missing.Code, len(peer.posted))
	}
}

func TestSeenMarksReadUpToThatMessage(t *testing.T) {
	b := newBlockingChannel(t)
	first := sendMessage(t, b.handler, b.juma, b.roomID, "one")
	second := sendMessage(t, b.handler, b.juma, b.roomID, "two")
	sendMessage(t, b.handler, b.juma, b.roomID, "three")

	for _, eventID := range []string{second, first} {
		if got := seenUpTo(t, b.handler, b.asha, b.roomID, eventID); got.Code != http.StatusNoContent {
			t.Fatalf("marking as seen returned %d: %s", got.Code, got.Body)
		}
		if unread := b.unread(t, b.asha); unread != 1 {
			t.Errorf("%v messages are unread, want 1", unread)
		}
	}
	if views := viewsOf(t, second); len(views) != 0 {
		t.Errorf("marking as read recorded that the message was on a screen: %v", views)
	}

	replyID(t, b.handler, b.asha, b.roomID, first, "I follow this")
	early := replyID(t, b.handler, b.juma, b.roomID, first, "early")
	replyID(t, b.handler, b.juma, b.roomID, first, "late")
	if got := seenUpTo(t, b.handler, b.asha, b.roomID, early); got.Code != http.StatusNoContent {
		t.Fatalf("marking a reply as seen returned %d: %s", got.Code, got.Body)
	}
	if unread := unreadReplies(t, b.handler, b.asha, b.roomID, first); unread != 1 {
		t.Errorf("%d replies are unread, want 1", unread)
	}
	if unread := b.unread(t, b.asha); unread != 1 {
		t.Errorf("marking a reply as seen left %v of the channel unread, want 1", unread)
	}

	// Somebody silenced still reads, and says how far. Who is not in the
	// conversation has no mark to move.
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/restrictions",
		map[string]any{"user": accountID(t, b.handler, b.asha), "reason": "cool off"}, b.admin, http.StatusCreated)
	if got := seenUpTo(t, b.handler, b.asha, b.roomID, second); got.Code != http.StatusNoContent {
		t.Errorf("somebody silenced marking as seen was told %d: %s", got.Code, got.Body)
	}
	outsider := registerAndSignIn(t, b.handler, "outsider")
	if got := seenUpTo(t, b.handler, outsider, b.roomID, second); got.Code != http.StatusForbidden {
		t.Errorf("a non-member marking as seen was told %d: %s", got.Code, got.Body)
	}
}

// What was meant for one account is not done as another, and leaves no trace.
func TestActingAsSomebodyElseIsRefused(t *testing.T) {
	handler, _, _, amina, baraka := withCalls(t)
	direct := directCallBetween(t, handler, amina, baraka)
	said := sendMessage(t, handler, amina, direct, "are you coming?")
	acting := map[string]map[string]any{
		"/messages/" + said + "/answer": {"body": "yes", "clientToken": "one"},
		"/messages/" + said + "/seen":   {},
		"/call/decline":                 {},
	}
	as := func(path, from string) int {
		t.Helper()
		request := map[string]any{"from": from}
		maps.Copy(request, acting[path])
		return call(t, handler, http.MethodPost, "/api/rooms/"+direct+path, request, baraka).Code
	}
	before := len(messagesIn(t, handler, amina, direct))

	for path := range acting {
		if got := as(path, accountID(t, handler, amina)); got != http.StatusPreconditionFailed {
			t.Errorf("%s from somebody else returned %d, want 412", path, got)
		}
	}
	if now := len(messagesIn(t, handler, amina, direct)); now != before {
		t.Errorf("a refused answer left %d messages, want %d", now, before)
	}
	if len(unreadNotificationsOf(t, handler, baraka)) == 0 {
		t.Error("a refused answer marked the conversation as read")
	}

	// As themselves, with the token that was refused.
	for path, want := range map[string]int{
		"/messages/" + said + "/answer": http.StatusCreated,
		"/messages/" + said + "/seen":   http.StatusNoContent,
		"/call/decline":                 http.StatusNoContent,
	} {
		if got := as(path, accountID(t, handler, baraka)); got != want {
			t.Errorf("%s from themselves returned %d, want %d", path, got, want)
		}
	}
	// And a second try is not given somebody else's answer.
	if got := as("/messages/"+said+"/answer", accountID(t, handler, amina)); got != http.StatusPreconditionFailed {
		t.Errorf("trying again as somebody else returned %d, want 412", got)
	}
}

// Whose it was is asked before what whoever is signed in may do: another account
// that may not read the channel is still told that it is another account.
func TestAnotherAccountIsToldApartBeforeItsPermissions(t *testing.T) {
	handler := newTestAPI(t)
	admin := completeSetup(t, handler)
	room := makeRoom(t, handler, admin, "general", "public")
	amina := registerAndSignIn(t, handler, "amina")
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+room+"/join", nil, amina, http.StatusOK)
	said := sendMessage(t, handler, admin, room, "are you coming?")
	withdraw(t, handler, admin, "channel.read", room)

	for _, act := range []string{"answer", "seen"} {
		for from, want := range map[string]int{
			accountID(t, handler, admin): http.StatusPreconditionFailed,
			accountID(t, handler, amina): http.StatusForbidden,
		} {
			got := call(t, handler, http.MethodPost, "/api/rooms/"+room+"/messages/"+said+"/"+act,
				map[string]any{"from": from, "body": "yes"}, amina)
			if got.Code != want {
				t.Errorf("%s returned %d, want %d", act, got.Code, want)
			}
		}
	}
}

// watchPushes has the handler built next push to a test, and returns the next
// push to somebody.
func watchPushes(t *testing.T) func(userID string) push.Payload {
	t.Helper()
	type sent struct {
		to      string
		payload push.Payload
	}
	pushed := make(chan sent, 20)
	pushForTest = func(_ context.Context, userID uuid.UUID, payload push.Payload) error {
		pushed <- sent{userID.String(), payload}
		return nil
	}
	t.Cleanup(func() { pushForTest = nil })
	return func(userID string) push.Payload {
		t.Helper()
		for {
			select {
			case next := <-pushed:
				if next.to == userID {
					return next.payload
				}
			case <-time.After(3 * time.Second):
				t.Fatal("nothing was pushed")
			}
		}
	}
}

// A message sent again with its token is the same message, and is not news. What is
// pushed next is the next one.
func TestAMessageSentAgainIsPushedOnce(t *testing.T) {
	pushedTo := watchPushes(t)
	handler := newTestAPI(t)
	admin := completeSetup(t, handler)
	setSetting(t, handler, admin, "notifications.batch_seconds", "0")
	asha, juma := registerAndSignIn(t, handler, "asha"), registerAndSignIn(t, handler, "juma")
	ashaID := accountID(t, handler, asha)
	direct := openDirectWith(t, handler, juma, "asha")

	var first string
	for range 2 {
		first = decode(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+direct+"/messages",
			map[string]any{"body": "are you coming?", "clientToken": "one-token"}, juma, http.StatusCreated))["id"].(string)
		serverOf(handler).WaitForBackground()
	}
	next := sendMessage(t, handler, juma, direct, "when?")
	for _, want := range []string{first, next} {
		if got := pushedTo(ashaID); got.Event != want {
			t.Errorf("%+v was pushed, want %s", got, want)
		}
	}
}

// Within the window that gathers a burst into one push, answering or marking as
// seen ends the burst: what is said next is news again.
func TestAnAnswerLetsTheNextMessageBePushed(t *testing.T) {
	pushedTo := watchPushes(t)
	handler := newTestAPI(t)
	completeSetup(t, handler)
	asha, juma := registerAndSignIn(t, handler, "asha"), registerAndSignIn(t, handler, "juma")
	ashaID := accountID(t, handler, asha)
	direct := openDirectWith(t, handler, juma, "asha")

	coming := sendMessage(t, handler, juma, direct, "are you coming?")
	pushedTo(ashaID)
	answered(t, handler, asha, direct, coming, "yes")
	when := sendMessage(t, handler, juma, direct, "when?")
	if got := pushedTo(ashaID); got.Event != when {
		t.Errorf("after an answer %+v was pushed, want what was said next", got)
	}
	if got := seenUpTo(t, handler, asha, direct, when); got.Code != http.StatusNoContent {
		t.Fatalf("marking as seen returned %d: %s", got.Code, got.Body)
	}
	where := sendMessage(t, handler, juma, direct, "and where?")
	if got := pushedTo(ashaID); got.Event != where {
		t.Errorf("after marking as seen %+v was pushed, want what was said next", got)
	}
}

// What was held back in a burst does not outlive it: only what was raised since
// somebody last read the conversation holds back the next push.
func TestWhatWasHeldBackBeforeAnAnswerHoldsBackNothing(t *testing.T) {
	pushedTo := watchPushes(t)
	handler := newTestAPI(t)
	completeSetup(t, handler)
	asha, juma := registerAndSignIn(t, handler, "asha"), registerAndSignIn(t, handler, "juma")
	ashaID := accountID(t, handler, asha)
	direct := openDirectWith(t, handler, juma, "asha")
	say := func(body string) string {
		t.Helper()
		id := sendMessage(t, handler, juma, direct, body)
		serverOf(handler).WaitForBackground()
		return id
	}

	coming := say("are you coming?")
	say("bring the keys")
	if got := pushedTo(ashaID); got.Event != coming {
		t.Fatalf("%+v was pushed, want the first message", got)
	}
	answered(t, handler, asha, direct, coming, "yes")
	when := say("when?")
	say("and where?")
	if got := pushedTo(ashaID); got.Event != when {
		t.Errorf("after an answer %+v was pushed, want what was said next and nothing before it", got)
	}
	// The burst that follows is one push again, however long ago the answer.
	seenUpTo(t, handler, asha, direct, when)
	last := say("never mind")
	if got := pushedTo(ashaID); got.Event != last {
		t.Errorf("after reading %+v was pushed, want what was said last", got)
	}
}

func TestAnAnswerReadsItsNotificationsAndNoOthers(t *testing.T) {
	b := newBlockingChannel(t)
	hers := sendMessage(t, b.handler, b.asha, b.roomID, "I am asha")
	other := makeRoom(t, b.handler, b.admin, "random", "public")
	joinRoom(t, b.handler, b.asha, other)
	elsewhere := sendMessage(t, b.handler, b.admin, other, "@asha here too")

	first := sendMessage(t, b.handler, b.juma, b.roomID, "@asha @neema one")
	second := sendMessage(t, b.handler, b.juma, b.roomID, "@asha two")
	third := sendMessage(t, b.handler, b.juma, b.roomID, "@asha three")
	replyID(t, b.handler, b.asha, b.roomID, first, "I follow this")
	early := replyID(t, b.handler, b.juma, b.roomID, first, "early")
	late := replyID(t, b.handler, b.juma, b.roomID, first, "late")
	// About a message before the one answered, and later than it.
	mustCall(t, b.handler, http.MethodPut, "/api/rooms/"+b.roomID+"/messages/"+hers+"/reactions",
		map[string]any{"emoji": "👍"}, b.juma, http.StatusNoContent)

	waiting := func(token string, want ...string) {
		t.Helper()
		var got []string
		for _, hit := range decodeList(t, mustCall(t, b.handler, http.MethodGet,
			"/api/me/notifications?grouped=false", nil, token, http.StatusOK)) {
			id, _ := hit.(map[string]any)["eventId"].(string)
			got = append(got, id)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%d notifications wait: %v, want %v", len(got), got, want)
		}
	}
	waiting(b.asha, elsewhere, first, second, third, early, late, hers)
	// Even one filed under this conversation is only read with its own message's.
	if _, err := poolForTest.Exec(t.Context(),
		"UPDATE notifications SET room_id = $1 WHERE event_id = $2", b.roomID, elsewhere); err != nil {
		t.Fatal(err)
	}

	answered(t, b.handler, b.asha, b.roomID, second, "yes")
	waiting(b.asha, elsewhere, third, early, late, hers)
	waiting(b.neema, first)

	if got := seenUpTo(t, b.handler, b.asha, b.roomID, early); got.Code != http.StatusNoContent {
		t.Fatalf("marking a reply as seen returned %d: %s", got.Code, got.Body)
	}
	waiting(b.asha, elsewhere, third, late, hers)
}

// A push says where an answer sent twice would be posted twice.
func TestAPushSaysTheConversationIsHostedElsewhere(t *testing.T) {
	pushedTo := watchPushes(t)
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	room, founder := replicaOf(t, handler, peer)
	mustCall(t, handler, http.MethodPut, "/api/me/preferences/notifications",
		map[string]any{"level": "all"}, founder, http.StatusNoContent)
	message := messageFrom(t, peer, 7)
	deliver(t, handler, peer, message)
	if got := pushedTo(accountID(t, handler, founder)); got.Room != room || !got.Reply || !got.HostedElsewhere {
		t.Errorf("a message from the hosting baraza was pushed as %+v", got)
	}
}

// A push says who sent the message when nobody here did: the name an integration
// posts under, and otherwise the first part of their address.
func TestAPushNamesWhoeverHasNoAccountHere(t *testing.T) {
	pushedTo := watchPushes(t)
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	room, founder := replicaOf(t, handler, peer)
	setSetting(t, handler, founder, "notifications.batch_seconds", "0")
	mustCall(t, handler, http.MethodPut, "/api/me/preferences/notifications",
		map[string]any{"level": "all"}, founder, http.StatusNoContent)
	founderID := accountID(t, handler, founder)
	titled := func(want string) {
		t.Helper()
		if got := pushedTo(founderID); got.Title != want {
			t.Errorf("the push is titled %q, want %q", got.Title, want)
		}
	}

	message := messageFrom(t, peer, 7)
	name, _, _ := strings.Cut(message.Sender, "@")
	deliver(t, handler, peer, message)
	titled(name + " in shared")
	if _, err := poolForTest.Exec(t.Context(), "UPDATE rooms SET visibility = 'private' WHERE id = $1", room); err != nil {
		t.Fatal(err)
	}
	deliver(t, handler, peer, messageFrom(t, peer, 8))
	titled(name)

	builds := makeRoom(t, handler, founder, "builds", "public")
	hook := createIncoming(t, handler, founder, builds, "Build server")
	if posted := postThrough(t, handler, hook["token"].(string), map[string]any{"text": "Build 41 passed"}); posted.Code != http.StatusCreated {
		t.Fatalf("posting through the webhook returned %d: %s", posted.Code, posted.Body)
	}
	titled("Build server in builds")
}

// Reply is offered where the words are shown, and nowhere else.
func TestAPushOffersAReplyOnlyWithItsWords(t *testing.T) {
	pushedTo := watchPushes(t)
	handler, admin, _, amina, baraka := withCalls(t)
	setSetting(t, handler, admin, "notifications.batch_seconds", "0")
	barakaID := accountID(t, handler, baraka)
	next := func() push.Payload { t.Helper(); return pushedTo(barakaID) }
	direct := directCallBetween(t, handler, amina, baraka)
	root := sendMessage(t, handler, amina, direct, "are you coming?")
	if got := next(); !got.Reply || got.HostedElsewhere || got.Thread != "" || got.Event != root {
		t.Errorf("a message was pushed as %+v, want a reply offered", got)
	}
	inThread := replyID(t, handler, amina, direct, root, "and your sister?")
	if got := next(); !got.Reply || got.Thread != root || got.Event != inThread {
		t.Errorf("a reply was pushed as %+v, want its thread and a reply offered", got)
	}

	mustCall(t, handler, http.MethodPost, "/api/rooms/"+direct+"/call/ring", map[string]any{}, amina, http.StatusOK)
	if got := next(); got.Call == "" || got.Reply || got.Thread != "" {
		t.Errorf("a ring was pushed as %+v, want no reply offered", got)
	}
	event := makeEvent(t, handler, amina, nil)["id"].(string)
	mustCall(t, handler, http.MethodPost, "/api/events/"+event+"/invites",
		map[string]any{"users": []string{accountID(t, handler, baraka)}}, amina, http.StatusOK)
	if got := next(); got.Room != event || got.Reply || got.Thread != "" {
		t.Errorf("an invitation was pushed as %+v, want no reply offered", got)
	}

	// Nor in an event's conversation, which has no place to write.
	mustCall(t, handler, http.MethodPut, "/api/events/"+event+"/rsvp",
		map[string]any{"status": "going"}, baraka, http.StatusOK)
	said := sendMessage(t, handler, amina, event, "@baraka bring a chair")
	if got := next(); got.Event != said || got.Body == "" || got.Reply {
		t.Errorf("a message about an event was pushed as %+v, want its words and no reply offered", got)
	}

	mustCall(t, handler, http.MethodPut, "/api/me/preferences/hide-push-content",
		map[string]bool{"hide": true}, baraka, http.StatusNoContent)
	replyID(t, handler, amina, direct, root, "well?")
	if got := next(); got.Reply || got.Thread != "" {
		t.Errorf("a push that hides the words is %+v, want no reply offered", got)
	}
}
