package httpapi_test

import (
	"context"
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
	// Read, and not on her screen: a message that goes after being seen is
	// still owed that.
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

	// Answering reads a message, which is what one that goes once seen waits
	// for. The answer was sent all the same, and must not be reported as lost.
	mustCall(t, b.handler, http.MethodDelete, "/api/rooms/"+b.roomID+"/messages/"+said, nil, b.juma, http.StatusCreated)
	again = answerTo(t, b.handler, b.asha, b.roomID, said, "yes", "one-token")
	if again.Code != http.StatusCreated || decode(t, again)["id"] != id || posted() != 1 {
		t.Errorf("answering again once the message had gone returned %d %s, and %d answers are posted",
			again.Code, again.Body, posted())
	}
}

// The connection drops when the answer is posted and its token is not yet kept.
// The token is kept all the same, so that trying again does not post a second.
func TestAnAnswerIsFinishedForSomebodyWhoHasGone(t *testing.T) {
	b := newBlockingChannel(t)
	said := sendMessage(t, b.handler, b.juma, b.roomID, "are you coming?")

	holding, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holding.Rollback(context.Background()) }()
	if _, err := holding.Exec(t.Context(), "LOCK TABLE event_idempotency IN SHARE MODE"); err != nil {
		t.Fatal(err)
	}

	asking, leave := context.WithCancel(t.Context())
	defer leave()
	request := httptest.NewRequest(http.MethodPost, "/api/rooms/"+b.roomID+"/messages/"+said+"/answer",
		strings.NewReader(`{"body":"yes","clientToken":"one-token"}`)).WithContext(asking)
	request.Header.Set("Authorization", "Bearer "+b.asha)
	request.Header.Set("Content-Type", "application/json")
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.handler.ServeHTTP(httptest.NewRecorder(), request)
	}()
	for until := time.Now().Add(10 * time.Second); countOf(t,
		"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") == 0; {
		if time.Now().After(until) {
			t.Fatal("the answer never came to keep its token")
		}
		time.Sleep(10 * time.Millisecond)
	}
	leave()
	time.Sleep(100 * time.Millisecond)
	if err := holding.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-done

	if again := answerTo(t, b.handler, b.asha, b.roomID, said, "yes", "one-token"); again.Code != http.StatusCreated {
		t.Errorf("trying again returned %d: %s", again.Code, again.Body)
	}
	if posted := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1 AND content->>'body' = 'yes'", b.roomID); posted != 1 {
		t.Errorf("%d answers are posted, want 1", posted)
	}
	if unread := b.unread(t, b.asha); unread != 0 {
		t.Errorf("%v messages are unread after answering the only one", unread)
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

	mustCall(t, handler, http.MethodPut, "/api/me/preferences/hide-push-content",
		map[string]bool{"hide": true}, baraka, http.StatusNoContent)
	replyID(t, handler, amina, direct, root, "well?")
	if got := next(); got.Reply || got.Thread != "" {
		t.Errorf("a push that hides the words is %+v, want no reply offered", got)
	}
}
