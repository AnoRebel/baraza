package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/AnoRebel/baraza/server/internal/moderation"
)

// blockingChannel is a channel holding somebody who blocks, somebody who is
// blocked, and somebody who moderates it without administering the server.
type blockingChannel struct {
	handler           http.Handler
	admin             string
	asha, juma, neema string // tokens
	roomID            string
}

func newBlockingChannel(t *testing.T) blockingChannel {
	t.Helper()

	handler := newTestAPI(t)
	channel := blockingChannel{handler: handler, admin: completeSetup(t, handler)}
	channel.roomID = makeRoom(t, handler, channel.admin, "general", "public")
	channel.asha = registerAndSignIn(t, handler, "asha")
	channel.juma = registerAndSignIn(t, handler, "juma")
	channel.neema = registerAndSignIn(t, handler, "neema")
	for _, token := range []string{channel.asha, channel.juma, channel.neema} {
		mustCall(t, handler, http.MethodPost, "/api/rooms/"+channel.roomID+"/join", nil, token, http.StatusOK)
	}
	grantInChannel(t, handler, channel.admin, channel.neema, channel.roomID, "message.delete.any")
	return channel
}

func block(t *testing.T, handler http.Handler, blocker, blocked string) {
	t.Helper()

	mustCall(t, handler, http.MethodPost, "/api/me/blocks",
		map[string]any{"user": accountID(t, handler, blocked)}, blocker, http.StatusNoContent)
}

func (b blockingChannel) read(t *testing.T, token, path string) string {
	t.Helper()
	return mustCall(t, b.handler, http.MethodGet, path, nil, token, http.StatusOK).Body.String()
}

func (b blockingChannel) unread(t *testing.T, token string) float64 {
	t.Helper()
	count, _ := decode(t, call(t, b.handler, http.MethodGet, "/api/me/unread", nil, token))[b.roomID].(float64)
	return count
}

func TestABlockedPersonsMessagesAreNotShown(t *testing.T) {
	b := newBlockingChannel(t)
	room := "/api/rooms/" + b.roomID

	root := sendMessage(t, b.handler, b.neema, b.roomID, "shall we meet for the mkutano?")
	hidden := sendMessage(t, b.handler, b.juma, b.roomID, "the mkutano is on Friday")
	hiddenReply, _ := replyIn(t, b.handler, b.juma, b.roomID, root, map[string]any{"body": "mkutano reply from juma"})["id"].(string)
	shownReply, _ := replyIn(t, b.handler, b.neema, b.roomID, root, map[string]any{"body": "mkutano reply from neema"})["id"].(string)
	quietRoot := sendMessage(t, b.handler, b.neema, b.roomID, "nobody else answers this")
	replyIn(t, b.handler, b.juma, b.roomID, quietRoot, map[string]any{"body": "only juma does"})
	for _, id := range []string{root, hidden} {
		mustCall(t, b.handler, http.MethodPut, room+"/messages/"+id+"/pin", nil, b.admin, http.StatusNoContent)
	}

	// Each place a message is shown, one of Juma's that belongs there, and
	// one of Neema's that must stay.
	places := []struct{ name, path, hidden, shown string }{
		{"the latest page", room + "/messages", hidden, root},
		{"a page read back", room + "/messages?before=1000", hidden, root},
		{"a page read forward", room + "/messages?after=1", hidden, root},
		{"a page around a message", room + "/messages?around=" + root, hidden, root},
		{"the timeline", room + "/timeline", hidden, root},
		{"a thread", room + "/threads/" + root, hiddenReply, shownReply},
		{"search", "/api/search?q=mkutano", hidden, root},
		{"search in one channel", "/api/search?q=mkutano&room=" + b.roomID, hiddenReply, shownReply},
		{"search as it is typed", "/api/search?q=mkut&prefix=true", hidden, root},
		{"search of everything", "/api/search/everything?q=mkutano", hidden, root},
		{"the pinned list", room + "/pins", hidden, root},
	}
	check := func(who, token string, seesJuma bool) {
		t.Helper()
		for _, place := range places {
			body := b.read(t, token, place.path)
			if strings.Contains(body, place.hidden) != seesJuma {
				t.Errorf("%s, for %s: Juma's message shown is %v, want %v", place.name, who, !seesJuma, seesJuma)
			}
			if !strings.Contains(body, place.shown) {
				t.Errorf("%s, for %s: Neema's message is missing", place.name, who)
			}
		}

		var counts map[string]struct {
			ReplyCount int `json:"replyCount"`
		}
		decodeInto(t, call(t, b.handler, http.MethodGet, room+"/threads", nil, token), &counts)
		want := 1
		if seesJuma {
			want = 2
		}
		if got := counts[root].ReplyCount; got != want {
			t.Errorf("for %s the thread has %d replies, want %d", who, got, want)
		}
		if _, counted := counts[quietRoot]; counted != seesJuma {
			t.Errorf("for %s a thread only Juma answered is counted: %v, want %v", who, counted, seesJuma)
		}

		status := http.StatusNotFound
		if seesJuma {
			status = http.StatusOK
		}
		mustCall(t, b.handler, http.MethodGet, room+"/messages?around="+hidden, nil, token, status)
		mustCall(t, b.handler, http.MethodGet, room+"/threads/"+hidden, nil, token, status)
	}

	check("Asha before blocking", b.asha, true)
	if got := b.unread(t, b.asha); got != 3 {
		t.Errorf("Asha has %v unread before blocking, want 3", got)
	}

	block(t, b.handler, b.asha, b.juma)
	block(t, b.handler, b.neema, b.juma)
	block(t, b.handler, b.admin, b.juma)

	check("Asha", b.asha, false)
	check("Juma", b.juma, true)
	check("Neema, who moderates", b.neema, true)
	check("the administrator", b.admin, true)
	if got := b.unread(t, b.asha); got != 2 {
		t.Errorf("Asha has %v unread, want Neema's 2", got)
	}
	if got := b.unread(t, b.neema); got != 1 {
		t.Errorf("Neema, who moderates, has %v unread, want Juma's 1", got)
	}
	if got := b.unread(t, b.admin); got != 3 {
		t.Errorf("the administrator has %v unread, want 3", got)
	}

	mustCall(t, b.handler, http.MethodDelete, "/api/me/blocks/"+accountID(t, b.handler, b.juma),
		nil, b.asha, http.StatusNoContent)
	check("Asha after unblocking", b.asha, true)
}

// Moderating one channel is not moderating another: search and unread counts
// answer for several at once, and each channel is decided by itself.
func TestABlockIsLiftedOnlyWhereTheReaderModerates(t *testing.T) {
	b := newBlockingChannel(t)
	other := makeRoom(t, b.handler, b.admin, "random", "public")
	for _, token := range []string{b.juma, b.neema} {
		mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+other+"/join", nil, token, http.StatusOK)
	}
	// Withdrawn in one channel from the administrator, who moderates the rest.
	limits := makeRoleWith(t, b.handler, b.admin, "Limits")
	setEntry(t, b.handler, b.admin, limits, "message.delete.any", other, false)
	mustCall(t, b.handler, http.MethodPost, "/api/admin/roles/"+limits+"/members",
		map[string]string{"user": accountID(t, b.handler, b.admin)}, b.admin, http.StatusNoContent)

	moderated := sendMessage(t, b.handler, b.juma, b.roomID, "mkutano here")
	elsewhere := sendMessage(t, b.handler, b.juma, other, "mkutano there")
	for who, token := range map[string]string{"Neema": b.neema, "the administrator": b.admin} {
		block(t, b.handler, token, b.juma)

		for _, path := range []string{"/api/search?q=mkutano", "/api/search?q=mkut&prefix=true"} {
			found := b.read(t, token, path)
			if !strings.Contains(found, moderated) || strings.Contains(found, elsewhere) {
				t.Errorf("%s for %s found %s, want only the message in the channel they moderate", path, who, found)
			}
		}
		unread := decode(t, call(t, b.handler, http.MethodGet, "/api/me/unread", nil, token))
		if unread[b.roomID] != 1.0 || unread[other] != 0.0 {
			t.Errorf("%s has %v and %v unread, want 1 where they moderate and 0 elsewhere", who, unread[b.roomID], unread[other])
		}
	}
}

// Hidden messages do not use up a page: it is as full as anybody else's.
func TestAPageIsFullWithoutABlockedPersonsMessages(t *testing.T) {
	b := newBlockingChannel(t)
	block(t, b.handler, b.asha, b.juma)

	shown := sendMany(t, b.handler, b.neema, b.roomID, 6)
	sendMany(t, b.handler, b.juma, b.roomID, 10)

	page := readPage(t, b.handler, b.asha, b.roomID, "limit=5")
	if !slices.Equal(page.idsOnly(), shown[1:]) || !page.HasOlder {
		t.Errorf("the page holds %v with hasOlder %v, want Neema's last 5 of %v", page.idsOnly(), page.HasOlder, shown)
	}
}

func TestADirectConversationKeepsItsHistory(t *testing.T) {
	b := newBlockingChannel(t)
	opened := decode(t, mustCall(t, b.handler, http.MethodPost, "/api/direct",
		map[string]any{"userIds": []string{accountID(t, b.handler, b.juma)}}, b.asha, http.StatusOK))
	direct, _ := opened["id"].(string)
	said := sendMessage(t, b.handler, b.juma, direct, "mkutano between us")
	block(t, b.handler, b.asha, b.juma)

	for _, path := range []string{
		"/api/rooms/" + direct + "/messages",
		"/api/rooms/" + direct + "/timeline",
		"/api/rooms/" + direct + "/threads/" + said,
		"/api/search?q=mkutano",
	} {
		if !strings.Contains(b.read(t, b.asha, path), said) {
			t.Errorf("%s lost what was said before the block", path)
		}
	}
	unread := decode(t, call(t, b.handler, http.MethodGet, "/api/me/unread", nil, b.asha))
	if unread[direct] != 1.0 {
		t.Errorf("the direct conversation has %v unread, want 1", unread[direct])
	}
}

// liveChannel is a live connection subscribed to one channel.
type liveChannel struct {
	socket *websocket.Conn
}

// listen subscribes to a channel, replaying from a position when it is not
// negative.
func listen(t *testing.T, address, token, roomID string, since int64) liveChannel {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	socket, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(address, "http")+"/api/live",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		t.Fatalf("opening the live connection: %v", err)
	}
	t.Cleanup(func() { _ = socket.CloseNow() })

	ask := map[string]any{"action": "subscribe", "rooms": []string{roomID}}
	if since >= 0 {
		ask["since"] = map[string]int64{roomID: since}
	}
	request, _ := json.Marshal(ask)
	if err := socket.Write(ctx, websocket.MessageText, request); err != nil {
		t.Fatalf("subscribing: %v", err)
	}
	live := liveChannel{socket: socket}
	for live.next(t)["type"] != "subscribed" {
	}
	return live
}

func (l liveChannel) next(t *testing.T) map[string]any {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, data, err := l.socket.Read(ctx)
	if err != nil {
		t.Fatalf("the live connection ended: %v", err)
	}
	var frame map[string]any
	if err := json.Unmarshal(data, &frame); err != nil {
		t.Fatalf("decoding a frame: %v", err)
	}
	return frame
}

// until reads events up to and including one, returning their identifiers.
func (l liveChannel) until(t *testing.T, eventID string) []string {
	t.Helper()

	var ids []string
	for {
		frame := l.next(t)
		if frame["type"] != "event" {
			continue
		}
		payload, _ := frame["payload"].(map[string]any)
		id, _ := payload["id"].(string)
		ids = append(ids, id)
		if id == eventID {
			return ids
		}
	}
}

func TestABlockedPersonsMessageIsNotDelivered(t *testing.T) {
	b := newBlockingChannel(t)
	block(t, b.handler, b.asha, b.juma)
	block(t, b.handler, b.neema, b.juma)
	server := httptest.NewServer(b.handler)
	defer server.Close()

	before := sendMessage(t, b.handler, b.neema, b.roomID, "before")
	since := mustSequence(t, b.handler, b.asha, b.roomID, before)
	asha := listen(t, server.URL, b.asha, b.roomID, -1)
	neema := listen(t, server.URL, b.neema, b.roomID, -1)

	fromJuma := sendMessage(t, b.handler, b.juma, b.roomID, "from juma")
	fromNeema := sendMessage(t, b.handler, b.neema, b.roomID, "from neema")

	if got := asha.until(t, fromNeema); !slices.Equal(got, []string{fromNeema}) {
		t.Errorf("Asha received %v, want only Neema's %s", got, fromNeema)
	}
	if got := neema.until(t, fromNeema); !slices.Equal(got, []string{fromJuma, fromNeema}) {
		t.Errorf("Neema, who moderates, received %v, want both", got)
	}

	if got := listen(t, server.URL, b.asha, b.roomID, since).until(t, fromNeema); !slices.Equal(got, []string{fromNeema}) {
		t.Errorf("Asha was replayed %v, want only Neema's %s", got, fromNeema)
	}
	if got := listen(t, server.URL, b.neema, b.roomID, since).until(t, fromNeema); !slices.Equal(got, []string{fromJuma, fromNeema}) {
		t.Errorf("Neema, who moderates, was replayed %v, want both", got)
	}

	// The same for an event another node stored and this one only delivers.
	serverOf(b.handler).DeliverAnnounced(context.Background(), fromJuma, b.roomID)
	serverOf(b.handler).DeliverAnnounced(context.Background(), fromNeema, b.roomID)
	if got := asha.until(t, fromNeema); !slices.Equal(got, []string{fromNeema}) {
		t.Errorf("Asha received %v from another node, want only Neema's %s", got, fromNeema)
	}
}

// What a blocked person does to somebody else's message still takes effect,
// or blocking a moderator would keep what they removed on screen.
func TestABlockedModeratorsDeletionStillApplies(t *testing.T) {
	b := newBlockingChannel(t)
	block(t, b.handler, b.asha, b.neema)
	server := httptest.NewServer(b.handler)
	defer server.Close()

	removed := sendMessage(t, b.handler, b.juma, b.roomID, "something regrettable")
	since := mustSequence(t, b.handler, b.asha, b.roomID, removed)
	live := listen(t, server.URL, b.asha, b.roomID, -1)
	deletion, _ := decode(t, mustCall(t, b.handler, http.MethodDelete,
		"/api/rooms/"+b.roomID+"/messages/"+removed, nil, b.neema, http.StatusCreated))["id"].(string)

	var page struct {
		Messages []struct {
			ID       string `json:"id"`
			Redacted bool   `json:"redacted"`
		} `json:"messages"`
		Changes []struct {
			ID string `json:"id"`
		} `json:"changes"`
	}
	decodeInto(t, call(t, b.handler, http.MethodGet, "/api/rooms/"+b.roomID+"/messages", nil, b.asha), &page)
	last := page.Messages[len(page.Messages)-1]
	if last.ID != removed || !last.Redacted {
		t.Errorf("Asha's page ends with %+v, want the message shown as removed", last)
	}
	if len(page.Changes) != 1 || page.Changes[0].ID != deletion {
		t.Errorf("Asha's page has changes %+v, want the deletion", page.Changes)
	}
	live.until(t, deletion)
	listen(t, server.URL, b.asha, b.roomID, since).until(t, deletion)
}

func TestBeingBlockedIsNotDisclosed(t *testing.T) {
	b := newBlockingChannel(t)
	room := "/api/rooms/" + b.roomID

	root := sendMessage(t, b.handler, b.asha, b.roomID, "habari za mkutano")
	said := sendMessage(t, b.handler, b.juma, b.roomID, "mkutano is on Friday")
	replyIn(t, b.handler, b.juma, b.roomID, root, map[string]any{"body": "coming to the mkutano"})
	mustCall(t, b.handler, http.MethodPut, room+"/messages/"+said+"/pin", nil, b.admin, http.StatusNoContent)

	look := func() map[string]string {
		seen := map[string]string{}
		for _, path := range []string{
			room + "/messages", room + "/messages?around=" + said, room + "/timeline",
			room + "/threads", room + "/threads/" + root, room + "/pins",
			"/api/search?q=mkutano", "/api/me/unread", "/api/me/blocks",
			"/api/me/notifications", "/api/rooms",
		} {
			seen[path] = b.read(t, b.juma, path)
		}
		return seen
	}
	// Sending: what differs between any two messages is left out.
	send := func() string {
		sent := decode(t, mustCall(t, b.handler, http.MethodPost, room+"/messages",
			map[string]string{"body": "again"}, b.juma, http.StatusCreated))
		for _, varies := range []string{"id", "sequence", "sentAt"} {
			delete(sent, varies)
		}
		return fmt.Sprint(sent)
	}

	seenBefore := look()
	block(t, b.handler, b.asha, b.juma)
	for path, after := range look() {
		if after != seenBefore[path] {
			t.Errorf("%s changed for Juma when he was blocked:\nbefore %s\nafter  %s", path, seenBefore[path], after)
		}
	}

	whileBlocked := send()
	mustCall(t, b.handler, http.MethodDelete, "/api/me/blocks/"+accountID(t, b.handler, b.juma),
		nil, b.asha, http.StatusNoContent)
	if notBlocked := send(); whileBlocked != notBlocked {
		t.Errorf("sending answered %s while blocked and %s otherwise", whileBlocked, notBlocked)
	}
}

func TestABlockedPersonsMentionIsQuiet(t *testing.T) {
	b := newBlockingChannel(t)

	// Raised before the block, and quoting him: it goes with the rest.
	sendMessage(t, b.handler, b.juma, b.roomID, "@asha are you there")
	sendMessage(t, b.handler, b.neema, b.roomID, "@asha habari")
	if got := reasonsFor(t, b.handler, b.asha); len(got) != 2 {
		t.Fatalf("Asha has notifications %v before blocking, want two", got)
	}

	block(t, b.handler, b.asha, b.juma)
	block(t, b.handler, b.neema, b.juma)
	if got := b.read(t, b.asha, "/api/me/notifications?grouped=false"); strings.Contains(got, "are you there") {
		t.Errorf("Asha is still shown what Juma wrote: %s", got)
	}

	root := sendMessage(t, b.handler, b.asha, b.roomID, "a question")
	sendMessage(t, b.handler, b.juma, b.roomID, "@asha @neema look at this")
	replyIn(t, b.handler, b.juma, b.roomID, root, map[string]any{"body": "an answer"})

	if got := reasonsFor(t, b.handler, b.asha); !slices.Equal(got, []string{"mention"}) {
		t.Errorf("Asha has notifications %v, want only Neema's mention", got)
	}
	if got := reasonsFor(t, b.handler, b.neema); !slices.Equal(got, []string{"mention"}) {
		t.Errorf("Neema, who moderates, has notifications %v, want Juma's mention", got)
	}
}

// An issue's discussion is a channel, and has a search of its own.
func TestABlockedPersonsCommentsAreNotFound(t *testing.T) {
	handler := newTestAPI(t)
	admin := completeSetup(t, handler)
	asha := registerMember(t, handler, "asha")
	juma := registerMember(t, handler, "juma")
	startProject(t, handler, admin, "PUB", "public")
	issueID, _ := fileIssue(t, handler, admin, "PUB", "Session expiry")["id"].(string)
	hidden := comment(t, handler, juma, issueID, "the token rotates every hour")
	shown := comment(t, handler, admin, issueID, "the token rotates daily")
	block(t, handler, asha, juma)
	block(t, handler, admin, juma)

	for _, path := range []string{"/api/issues/search?q=rotates", "/api/issues/PUB-1/discussion/search?q=rotates"} {
		found := mustCall(t, handler, http.MethodGet, path, nil, asha, http.StatusOK).Body.String()
		if strings.Contains(found, hidden) || !strings.Contains(found, shown) {
			t.Errorf("%s for Asha found %s, want only the administrator's comment", path, found)
		}
		if found := mustCall(t, handler, http.MethodGet, path, nil, admin, http.StatusOK).Body.String(); !strings.Contains(found, hidden) {
			t.Errorf("%s hides Juma's comment from the administrator", path)
		}
	}
}

// expireNow makes a pass over message lifetimes as though an hour had gone by
// since everything resolved, and reports whether a message went.
func expireNow(t *testing.T, roomID, eventID string) bool {
	t.Helper()

	ctx := context.Background()
	service := moderation.NewService(poolForTest, slog.New(slog.DiscardHandler))
	for range 2 {
		// The first pass decides when each message goes, the second removes it.
		if _, err := service.ExpireLifetimes(ctx, 100, nil); err != nil {
			t.Fatalf("ExpireLifetimes: %v", err)
		}
		ageLifetimes(t, roomID, "1 hour")
	}
	var gone bool
	if err := poolForTest.QueryRow(ctx, "SELECT redacted_at IS NOT NULL FROM events WHERE id = $1", eventID).Scan(&gone); err != nil {
		t.Fatalf("reading the message: %v", err)
	}
	return gone
}

/*
A message is hidden from whoever blocked its sender, so they never look at it.
Waiting for them would keep it for ever, and its sender would see that it never
goes.
*/
func TestAMessageExpiresWithoutThoseWhoBlockedItsSender(t *testing.T) {
	b := newBlockingChannel(t)
	zuri := registerAndSignIn(t, b.handler, "zuri")
	joinRoom(t, b.handler, zuri, b.roomID)
	block(t, b.handler, b.asha, b.juma)
	block(t, b.handler, zuri, b.juma)
	timeline := "/api/rooms/" + b.roomID + "/timeline"

	said := sendMessage(t, b.handler, b.juma, b.roomID, "read this")
	if got := setLifetime(t, b.handler, b.juma, b.roomID, said, "after_seeing", 60); got.Code != http.StatusOK {
		t.Fatalf("setting a lifetime returned %d: %s", got.Code, got.Body)
	}

	// Those who blocked him read the channel, where it is not shown.
	for _, token := range []string{b.asha, zuri, b.neema} {
		b.read(t, token, timeline)
	}
	if expireNow(t, b.roomID, said) {
		t.Fatal("the message expired before the administrator had seen it")
	}
	b.read(t, b.admin, timeline)
	if !expireNow(t, b.roomID, said) {
		t.Error("the message never expires, though everybody it is shown to has seen it")
	}
}

// Somebody who has not blocked the sender is still owed their look, however
// many others have seen it, the sender among them.
func TestAMessageWaitsForAMemberWhoUnblockedItsSender(t *testing.T) {
	b := newBlockingChannel(t)
	block(t, b.handler, b.asha, b.juma)
	timeline := "/api/rooms/" + b.roomID + "/timeline"

	said := sendMessage(t, b.handler, b.juma, b.roomID, "read this")
	setLifetime(t, b.handler, b.juma, b.roomID, said, "after_seeing", 60)
	mustCall(t, b.handler, http.MethodDelete, "/api/me/blocks/"+accountID(t, b.handler, b.juma),
		nil, b.asha, http.StatusNoContent)
	for _, token := range []string{b.juma, b.neema, b.admin} {
		b.read(t, token, timeline)
	}
	if expireNow(t, b.roomID, said) {
		t.Fatal("the message expired unread by somebody who can see it")
	}
	b.read(t, b.asha, timeline)
	if !expireNow(t, b.roomID, said) {
		t.Error("the message did not expire once everybody had seen it")
	}
}

// A block hides nothing in a direct conversation, so whoever made it can still
// open the message and is waited for.
func TestADirectMessageWaitsForWhoeverBlockedItsSender(t *testing.T) {
	for _, kind := range []string{"after_seeing", "once_seen"} {
		t.Run(kind, func(t *testing.T) {
			b := newBlockingChannel(t)
			direct, _ := decode(t, mustCall(t, b.handler, http.MethodPost, "/api/direct",
				map[string]any{"userIds": []string{accountID(t, b.handler, b.juma)}}, b.asha, http.StatusOK))["id"].(string)
			said := sendMessage(t, b.handler, b.juma, direct, "read this")
			if got := setLifetime(t, b.handler, b.juma, direct, said, kind, 60); got.Code != http.StatusOK {
				t.Fatalf("setting a lifetime returned %d: %s", got.Code, got.Body)
			}
			block(t, b.handler, b.asha, b.juma)

			b.read(t, b.juma, "/api/rooms/"+direct+"/timeline")
			if expireNow(t, direct, said) {
				t.Fatal("the message expired unread by the other person")
			}
			b.read(t, b.asha, "/api/rooms/"+direct+"/timeline")
			markRead(t, b.handler, b.asha, direct)
			if !expireNow(t, direct, said) {
				t.Error("the message did not expire once the other person had seen it")
			}
		})
	}
}

// Read positions go as far as the last message somebody was shown, which a
// hidden one after it is past.
func TestAMessageForOneReadingExpiresWithoutThoseWhoBlockedItsSender(t *testing.T) {
	b := newBlockingChannel(t)
	block(t, b.handler, b.asha, b.juma)
	before := sendMessage(t, b.handler, b.neema, b.roomID, "before")
	shownTo := mustSequence(t, b.handler, b.asha, b.roomID, before)
	said := sendMessage(t, b.handler, b.juma, b.roomID, "read this once")
	setLifetime(t, b.handler, b.juma, b.roomID, said, "once_seen", 0)

	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/read",
		map[string]any{"sequence": shownTo}, b.asha, http.StatusNoContent)
	markRead(t, b.handler, b.neema, b.roomID)
	if expireNow(t, b.roomID, said) {
		t.Fatal("the message expired before the administrator had read it")
	}
	markRead(t, b.handler, b.admin, b.roomID)
	if !expireNow(t, b.roomID, said) {
		t.Error("the message never expires, though everybody it is shown to has read it")
	}
}

/*
An edit carries the whole new text, so it is hidden with the message it
changes. What decides is whose message that is, not who changed it.
*/
func TestAnEditOfABlockedPersonsMessageIsHidden(t *testing.T) {
	b := newBlockingChannel(t)
	room := "/api/rooms/" + b.roomID
	grantInChannel(t, b.handler, b.admin, b.neema, b.roomID, "message.edit.any")
	block(t, b.handler, b.asha, b.juma)
	block(t, b.handler, b.asha, b.neema)
	server := httptest.NewServer(b.handler)
	defer server.Close()

	root := sendMessage(t, b.handler, b.admin, b.roomID, "a question")
	hidden := sendMessage(t, b.handler, b.juma, b.roomID, "from juma")
	reply, _ := replyIn(t, b.handler, b.juma, b.roomID, root, map[string]any{"body": "reply from juma"})["id"].(string)
	adminReply, _ := replyIn(t, b.handler, b.admin, b.roomID, root, map[string]any{"body": "reply from the administrator"})["id"].(string)
	since := mustSequence(t, b.handler, b.asha, b.roomID, root)
	asha := listen(t, server.URL, b.asha, b.roomID, -1)
	admin := listen(t, server.URL, b.admin, b.roomID, -1)

	change := func(method, token, path string, body any) string {
		t.Helper()
		recorder := call(t, b.handler, method, room+path, body, token)
		id, _ := decode(t, recorder)["id"].(string)
		if recorder.Code >= 300 || id == "" {
			t.Fatalf("%s %s: status %d, body %s", method, path, recorder.Code, recorder.Body)
		}
		return id
	}
	edit := func(token, messageID string) string {
		t.Helper()
		return change(http.MethodPatch, token, "/messages/"+messageID, map[string]string{"body": "new words"})
	}
	kept := []string{
		edit(b.juma, hidden), edit(b.juma, reply), edit(b.neema, hidden),
		change(http.MethodPut, b.juma, "/messages/"+hidden+"/controls", map[string]any{"body": "new words", "version": 0}),
	}
	// Neema is blocked too, and what she does to other people's messages
	// still reaches Asha, as does a deletion of anybody's.
	inChannel := []string{edit(b.neema, root), change(http.MethodDelete, b.neema, "/messages/"+hidden, nil)}
	inThread := []string{edit(b.neema, adminReply), change(http.MethodDelete, b.juma, "/messages/"+reply, nil)}
	last := sendMessage(t, b.handler, b.admin, b.roomID, "the end")

	check := func(where, got string, want []string) {
		t.Helper()
		for _, id := range kept {
			if strings.Contains(got, id) {
				t.Errorf("%s: Asha is given the edit %s of Juma's message", where, id)
			}
		}
		for _, id := range want {
			if !strings.Contains(got, id) {
				t.Errorf("%s: Asha is not given the change %s", where, id)
			}
		}
	}
	all := append(slices.Clone(inChannel), inThread...)
	check("the timeline", b.read(t, b.asha, room+"/timeline"), inChannel)
	check("the thread", b.read(t, b.asha, room+"/threads/"+root), inThread)
	check("live", strings.Join(asha.until(t, last), " "), all)
	check("replay", strings.Join(listen(t, server.URL, b.asha, b.roomID, since).until(t, last), " "), all)

	for _, id := range append(slices.Clone(kept), append(all, last)...) {
		serverOf(b.handler).DeliverAnnounced(context.Background(), id, b.roomID)
	}
	check("another node", strings.Join(asha.until(t, last), " "), all)

	delivered := admin.until(t, last)
	for _, id := range kept {
		if !slices.Contains(delivered, id) {
			t.Errorf("the administrator, who blocked nobody, is not given the edit %s", id)
		}
	}
}
