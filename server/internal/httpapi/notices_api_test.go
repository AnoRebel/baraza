package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/coder/websocket"

	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/httpapi"
	"github.com/AnoRebel/baraza/server/internal/notify"
	"github.com/AnoRebel/baraza/server/internal/presence"
	"github.com/AnoRebel/baraza/server/internal/realtime"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

// desktopConnection is a live connection, as a desktop application or a page
// opens one, that has subscribed to nothing.
type desktopConnection struct {
	socket *websocket.Conn
	// answered is the header saying that notices will come.
	answered string
}

func connectDesktop(t *testing.T, server *httptest.Server, token, query string) desktopConnection {
	t.Helper()
	desktop, _ := openDesktop(t, server, token, query)
	// Answered only once it is counted among the person's connections.
	desktop.heard(t)
	return desktop
}

// openDesktop is connectDesktop with nothing read yet, and what time the answer
// says it is on the server.
func openDesktop(t *testing.T, server *httptest.Server, token, query string) (desktopConnection, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	socket, response, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/api/live"+query,
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		t.Fatalf("opening the live connection: %v", err)
	}
	socket.SetReadLimit(1 << 20)
	t.Cleanup(func() { _ = socket.CloseNow() })
	return desktopConnection{socket, response.Header.Get("Baraza-Notices")}, response.Header.Get("Baraza-Time")
}

// aNotice is a frame about a message, of either kind.
type aNotice struct {
	Type    string         `json:"type"`
	RoomID  string         `json:"roomId"`
	Payload map[string]any `json:"payload"`
}

// heard is the notices that have come since it was last asked, which are all
// there are: whatever was sent before a ping arrives before its answer.
func (d desktopConnection) heard(t *testing.T) []aNotice {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := d.socket.Write(ctx, websocket.MessageText, []byte(`{"action":"ping"}`)); err != nil {
		t.Fatalf("asking for an answer: %v", err)
	}
	var notices []aNotice
	for {
		frame := d.next(t, ctx)
		switch frame.Type {
		case "pong":
			return notices
		case "notice", "notice.changed":
			notices = append(notices, frame)
		}
	}
}

func (d desktopConnection) next(t *testing.T, ctx context.Context) aNotice {
	t.Helper()
	_, data, err := d.socket.Read(ctx)
	if err != nil {
		t.Fatalf("the live connection ended: %v", err)
	}
	var frame aNotice
	if err := json.Unmarshal(data, &frame); err != nil {
		t.Fatal(err)
	}
	return frame
}

// one is the only notice that has come.
func (d desktopConnection) one(t *testing.T, kind string) map[string]any {
	t.Helper()
	notices := d.heard(t)
	if len(notices) != 1 || notices[0].Type != kind {
		t.Fatalf("heard %v, want one %s", notices, kind)
	}
	if notices[0].RoomID != notices[0].Payload["room"] {
		t.Errorf("the frame is about %q and its notice about %v", notices[0].RoomID, notices[0].Payload["room"])
	}
	return notices[0].Payload
}

func messagePath(roomID, messageID string) string {
	return "/api/rooms/" + roomID + "/messages/" + url.PathEscape(messageID)
}

func TestADesktopThatAsksIsToldOfAConversationItHasNotOpened(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()

	asked := connectDesktop(t, server, b.asha, "?notices=1")
	page := connectDesktop(t, server, b.asha, "")
	bystander := connectDesktop(t, server, b.neema, "?notices=1")
	if asked.answered != "1" || page.answered != "" {
		t.Errorf("answered %q where notices were asked for and %q where not, want 1 and nothing", asked.answered, page.answered)
	}

	message := sendMessage(t, b.handler, b.juma, b.roomID, "**@asha** habari")
	want := map[string]any{
		"message": message, "room": b.roomID, "name": "general", "direct": false,
		"hostedElsewhere": false, "noReply": false, "thread": "",
		"senderName": "juma", "body": "@asha habari", "reason": "mention",
		"sequence": float64(mustSequence(t, b.handler, b.asha, b.roomID, message)),
	}
	got := asked.one(t, "notice")
	for key, value := range want {
		if got[key] != value {
			t.Errorf("the notice says %s is %v, want %v", key, got[key], value)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the notice is %v, want only %v", got, want)
	}

	direct := openDirectWith(t, b.handler, b.juma, "asha")
	sendMessage(t, b.handler, b.juma, direct, "between us")
	if got := asked.one(t, "notice"); got["direct"] != true || got["room"] != direct || got["reason"] != "direct" {
		t.Errorf("a direct message is told of as %v", got)
	}

	if heard := page.heard(t); len(heard) != 0 {
		t.Errorf("a page that did not ask heard %v", heard)
	}
	if heard := bystander.heard(t); len(heard) != 0 {
		t.Errorf("somebody not named heard %v", heard)
	}
}

func TestATokenIsToldOnlyWhereItMayRead(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	narrow, _ := issueToken(t, b.handler, b.asha, "writes", []string{"channel.post"})
	reader, _ := issueToken(t, b.handler, b.asha, "reads", []string{"channel.read"})
	writes := connectDesktop(t, server, narrow, "?notices=1")
	reads := connectDesktop(t, server, reader, "?notices=1")

	message := sendMessage(t, b.handler, b.juma, b.roomID, "@asha habari")
	mustCall(t, b.handler, http.MethodDelete, messagePath(b.roomID, message), nil, b.juma, http.StatusCreated)

	if heard := reads.heard(t); len(heard) != 2 {
		t.Errorf("a token that reads heard %v, want a notice and its end", heard)
	}
	if heard := writes.heard(t); len(heard) != 0 {
		t.Errorf("a token that does not read heard %v", heard)
	}
}

// cutShort checks what a notice says of a message far too long for one.
func cutShort(t *testing.T, words string) {
	t.Helper()
	if length := utf8.RuneCountInString(words); length > 1000 || length < 900 || !strings.HasSuffix(words, "ñ…") {
		t.Errorf("a very long message is told of in %d characters, want at most 1000 and an ellipsis", length)
	}
}

func TestANoticeSaysSomethingAndNotTooMuch(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	configureFilter(t, b.handler, b.admin, "matusi", "mask")
	direct := openDirectWith(t, b.handler, b.juma, "asha")
	asked := connectDesktop(t, server, b.asha, "?notices=1")
	said := func(body map[string]any) string {
		t.Helper()
		mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+direct+"/messages", body, b.juma, http.StatusCreated)
		words, _ := asked.one(t, "notice")["body"].(string)
		return words
	}

	// As long as one written here may be.
	cutShort(t, said(map[string]any{"body": strings.Repeat("ñ", 4000)}))
	file := uploadedID(t, b.handler, b.juma, direct, "beach.png")
	if words := said(map[string]any{"attachmentIds": []string{file}}); !strings.Contains(words, "beach.png") {
		t.Errorf("a message of one file is told of as %q, want its name", words)
	}
	// What the operator's filter took out of the message is not told either.
	if words := said(map[string]any{"body": "ni matusi kabisa"}); strings.Contains(words, "matusi") || !strings.Contains(words, "kabisa") {
		t.Errorf("a filtered message is told of as %q", words)
	}
}

func TestAnEditAndADeletionReachWhoeverWasTold(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	asha := connectDesktop(t, server, b.asha, "?notices=1")
	neema := connectDesktop(t, server, b.neema, "?notices=1")
	page := connectDesktop(t, server, b.asha, "")

	said := func(body string) string {
		t.Helper()
		message := sendMessage(t, b.handler, b.juma, b.roomID, body)
		asha.one(t, "notice")
		return message
	}
	edit := func(message, body, by string) {
		t.Helper()
		mustCall(t, b.handler, http.MethodPatch, messagePath(b.roomID, message), map[string]any{"body": body}, by, http.StatusCreated)
	}
	remove := func(message, by string) {
		t.Helper()
		mustCall(t, b.handler, http.MethodDelete, messagePath(b.roomID, message), nil, by, http.StatusCreated)
	}
	gone := func(message string) {
		t.Helper()
		if got := asha.one(t, "notice.changed"); got["message"] != message || got["gone"] != true || got["body"] != nil {
			t.Errorf("a deletion is told of as %v", got)
		}
	}

	message := said("@asha habari")
	edit(message, "@asha **habari** ya leo", b.juma)
	if got := asha.one(t, "notice.changed"); got["message"] != message || got["room"] != b.roomID ||
		got["body"] != "@asha habari ya leo" || got["gone"] != false {
		t.Errorf("an edit is told of as %v", got)
	}
	remove(message, b.juma)
	gone(message)

	// By somebody who moderates, of one read in the meantime.
	message = said("@asha tena")
	mustCall(t, b.handler, http.MethodPost, "/api/me/notifications/rooms/"+b.roomID+"/read", nil, b.asha, http.StatusNoContent)
	remove(message, b.neema)
	gone(message)

	// By a program replacing its own message.
	message = decode(t, mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/messages", map[string]any{
		"body": "@asha deploy?", "actions": []map[string]any{{"name": "yes", "label": "Yes"}},
	}, b.juma, http.StatusCreated))["id"].(string)
	asha.one(t, "notice")
	if answer := updateControls(t, b.handler, b.juma, b.roomID, message, 0, nil); answer.Code != http.StatusOK {
		t.Fatalf("the update returned %d: %s", answer.Code, answer.Body)
	}
	if got := asha.one(t, "notice.changed"); got["body"] != "Deploying to staging." {
		t.Errorf("a program's update is told of as %v", got)
	}

	// New words are not for whoever may no longer read them; an end is.
	left := said("@asha moja")
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/leave", nil, b.asha, http.StatusNoContent)
	edit(left, "@asha mbili", b.juma)
	if heard := asha.heard(t); len(heard) != 0 {
		t.Errorf("somebody who left heard the new words: %v", heard)
	}
	remove(left, b.juma)
	gone(left)

	joinRoom(t, b.handler, b.asha, b.roomID)
	blocked := said("@asha tatu")
	block(t, b.handler, b.asha, b.juma)
	edit(blocked, "@asha nne", b.juma)
	if heard := asha.heard(t); len(heard) != 0 {
		t.Errorf("somebody who blocked the sender heard the new words: %v", heard)
	}

	if heard := neema.heard(t); len(heard) != 0 {
		t.Errorf("somebody who was told of nothing heard %v", heard)
	}
	if heard := page.heard(t); len(heard) != 0 {
		t.Errorf("a page that did not ask heard %v", heard)
	}
}

// tell raises a notice by hand, as though deciding to had come before whatever
// the test has done since.
func (b blockingChannel) tell(t *testing.T, ctx context.Context, token, message string) {
	t.Helper()
	serverOf(b.handler).TellForTest(ctx, uuid.MustParse(accountID(t, b.handler, token)),
		notify.Delivery{EventID: message, RoomID: uuid.MustParse(b.roomID), Body: "before"}, notify.ReasonMention)
}

/*
Words are for whoever may read the conversation as they are sent, and that a
message is gone is for whoever was told of it.
*/
func TestWordsGoOnlyToWhoeverMayReadThemNow(t *testing.T) {
	for name, each := range map[string]struct {
		until func(t *testing.T, b blockingChannel)
		who   func(b blockingChannel) string
		told  bool
	}{
		"nothing changed": {until: func(*testing.T, blockingChannel) {}, told: true},
		"may no longer read the channel": {until: func(t *testing.T, b blockingChannel) {
			withdraw(t, b.handler, b.admin, "channel.read", b.roomID)
		}},
		"has left": {until: func(t *testing.T, b blockingChannel) {
			mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/leave", nil, b.asha, http.StatusNoContent)
		}},
		"has blocked the sender": {until: func(t *testing.T, b blockingChannel) {
			block(t, b.handler, b.asha, b.juma)
		}},
		"moderates, and has blocked the sender": {until: func(t *testing.T, b blockingChannel) {
			block(t, b.handler, b.neema, b.juma)
		}, who: func(b blockingChannel) string { return b.neema }, told: true},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBlockingChannel(t)
			server := httptest.NewServer(b.handler)
			defer server.Close()
			who := b.asha
			if each.who != nil {
				who = each.who(b)
			}
			desktop := connectDesktop(t, server, who, "?notices=1")
			message := sendMessage(t, b.handler, b.juma, b.roomID, "@asha @neema habari")
			desktop.one(t, "notice")
			each.until(t, b)

			want := 0
			if each.told {
				want = 1
			}
			b.tell(t, t.Context(), who, message)
			if heard := desktop.heard(t); len(heard) != want {
				t.Errorf("told of a message, heard %v, want %d", heard, want)
			}
			mustCall(t, b.handler, http.MethodPatch, messagePath(b.roomID, message),
				map[string]any{"body": "@asha @neema tena"}, b.juma, http.StatusCreated)
			if heard := desktop.heard(t); len(heard) != want {
				t.Errorf("after an edit, heard %v, want %d", heard, want)
			}
			mustCall(t, b.handler, http.MethodDelete, messagePath(b.roomID, message), nil, b.juma, http.StatusCreated)
			if got := desktop.one(t, "notice.changed"); got["gone"] != true || got["body"] != nil {
				t.Errorf("a deletion is told of as %v", got)
			}
		})
	}
}

// An edit that a deletion has emptied does not say any more whose message it
// changed, so that is asked of the message.
func TestAnEditThatWasEmptiedIsKeptFromWhoeverBlockedTheSender(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	asha := connectDesktop(t, server, b.asha, "?notices=1")
	neema := connectDesktop(t, server, b.neema, "?notices=1")
	message := sendMessage(t, b.handler, b.juma, b.roomID, "@asha @neema habari")
	asha.one(t, "notice")
	neema.one(t, "notice")
	block(t, b.handler, b.asha, b.juma)

	edit := dbgen.Event{
		RoomID: uuid.MustParse(b.roomID), Type: string(events.TypeMessageEdited),
		Content: []byte(`{"replaces":"` + message + `","body":"@asha @neema tena"}`),
	}
	edit.ID = decode(t, mustCall(t, b.handler, http.MethodPatch, messagePath(b.roomID, message),
		map[string]any{"body": "@asha @neema tena"}, b.juma, http.StatusCreated))["id"].(string)
	asha.heard(t)
	neema.heard(t)
	if _, err := poolForTest.Exec(t.Context(),
		"UPDATE events SET content = '{}', redacted_at = now() WHERE id = $1", edit.ID); err != nil {
		t.Fatal(err)
	}

	serverOf(b.handler).NoticeEditedForTest(t.Context(), edit)
	if heard := asha.heard(t); len(heard) != 0 {
		t.Errorf("somebody who blocked the sender heard %v", heard)
	}
	neema.one(t, "notice.changed")
}

/*
Which of two frames about a message is the later is told by their sequence, in
whatever order they come: it is that of whatever gave the message these words.
*/
func TestTheLaterWordsHaveTheHigherSequence(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	desktop := connectDesktop(t, server, b.asha, "?notices=1")
	message := sendMessage(t, b.handler, b.juma, b.roomID, "@asha moja")
	first, _ := desktop.one(t, "notice")["sequence"].(float64)
	if want := mustSequence(t, b.handler, b.asha, b.roomID, message); first != float64(want) {
		t.Errorf("the notice has sequence %v, want the message's own, %d", first, want)
	}

	last := first
	for _, words := range []string{"@asha mbili", "@asha tatu"} {
		mustCall(t, b.handler, http.MethodPatch, messagePath(b.roomID, message), map[string]any{"body": words}, b.juma, http.StatusCreated)
		got := desktop.one(t, "notice.changed")
		if sequence, _ := got["sequence"].(float64); sequence <= last || got["body"] != words {
			t.Errorf("after sequence %v came %v, want %q and a higher one", last, got, words)
		} else {
			last = sequence
		}
	}
	b.tell(t, t.Context(), b.asha, message)
	if got := desktop.one(t, "notice"); got["sequence"] != last || got["body"] != "@asha tatu" {
		t.Errorf("a notice sent after the edits is %v, want the last words and their sequence, %v", got, last)
	}
}

/*
Nothing is read for somebody with no connection anywhere. The messages are
locked while it is asked: whoever reads one waits, until the time is up.
*/
func TestNothingIsReadForSomebodyNotConnected(t *testing.T) {
	brokerForTest = func(*db.Pool) realtime.Broker { return &countingBroker{} }
	defer func() { brokerForTest = nil }()
	b := newBlockingChannel(t)
	message := sendMessage(t, b.handler, b.juma, b.roomID, "habari")
	accountID(t, b.handler, b.asha)

	tx, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), "LOCK TABLE events IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	waits := func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		b.tell(t, ctx, b.asha, message)
		return ctx.Err() != nil
	}
	if waits() {
		t.Error("a message was read for somebody with no connection")
	}
	// Connected to another node, as far as presence tells.
	if err := presence.NewService(dbgen.New(poolForTest)).Connected(t.Context(),
		uuid.MustParse(accountID(t, b.handler, b.asha))); err != nil {
		t.Fatal(err)
	}
	if !waits() {
		t.Error("no message was read for somebody connected to another node")
	}
}

/*
A message deleted or edited before its notice is sent: whoever did it found
nobody told, so what is sent has to be right by itself.
*/
func TestANoticeSaysWhatTheMessageSaysByThen(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	asha := connectDesktop(t, server, b.asha, "?notices=1")

	// Not named, so nobody is told until it is raised by hand below.
	edited := sendMessage(t, b.handler, b.juma, b.roomID, "before")
	deleted := sendMessage(t, b.handler, b.juma, b.roomID, "before")
	mustCall(t, b.handler, http.MethodPatch, messagePath(b.roomID, edited), map[string]any{"body": "after"}, b.juma, http.StatusCreated)
	mustCall(t, b.handler, http.MethodDelete, messagePath(b.roomID, deleted), nil, b.juma, http.StatusCreated)

	for _, message := range []string{edited, deleted} {
		b.tell(t, t.Context(), b.asha, message)
	}
	if got := asha.one(t, "notice"); got["message"] != edited || got["body"] != "after" {
		t.Errorf("heard %v, want only the edited message as it now is", got)
	}
}

// What another server's people do to their messages reaches the desktops here.
func TestAChangeFromAnotherServerReachesWhoeverWasTold(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	room, founder := replicaOf(t, handler, peer)
	mustCall(t, handler, http.MethodPut, "/api/me/preferences/notifications",
		map[string]any{"level": "all", "room": room}, founder, http.StatusNoContent)
	server := httptest.NewServer(handler)
	defer server.Close()
	desktop := connectDesktop(t, server, founder, "?notices=1")

	message := messageFrom(t, peer, 100)
	deliver(t, handler, peer, message)
	if got := desktop.one(t, "notice"); got["body"] != "from afar" || got["hostedElsewhere"] != true || got["senderName"] != "amina" {
		t.Errorf("a message from another server is told of as %v", got)
	}

	change := func(kind events.Type, sequence int64, content map[string]any) events.Event {
		t.Helper()
		event := messageFrom(t, peer, sequence)
		event.Type = kind
		event.Content, _ = json.Marshal(content)
		if err := peer.keyring.Sign(&event); err != nil {
			t.Fatal(err)
		}
		return event
	}
	// Longer than one written here may be, which another server may allow.
	deliver(t, handler, peer, change(events.TypeMessageSent, 103, map[string]any{"body": strings.Repeat("ñ", 20_000)}))
	words, _ := desktop.one(t, "notice")["body"].(string)
	cutShort(t, words)

	deliver(t, handler, peer, change(events.TypeMessageEdited, 104, map[string]any{"replaces": message.ID, "body": "from further"}))
	if got := desktop.one(t, "notice.changed"); got["message"] != message.ID || got["body"] != "from further" {
		t.Errorf("an edit there is told of as %v", got)
	}
	deliver(t, handler, peer, change(events.TypeMessageDeleted, 105, map[string]any{"redacts": message.ID}))
	if got := desktop.one(t, "notice.changed"); got["message"] != message.ID || got["gone"] != true {
		t.Errorf("a deletion there is told of as %v", got)
	}
}

/*
Two nodes over one database, with a desktop of the same person on each: a
message sent through one reaches both, once.
*/
func TestADesktopOnAnotherNodeIsToldOnce(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	brokerForTest = func(pool *db.Pool) realtime.Broker { return realtime.NewPostgresBroker(pool.Pool, "one", quiet) }
	defer func() { brokerForTest = nil }()
	b := newBlockingChannel(t)
	here := httptest.NewServer(b.handler)
	defer here.Close()

	queries := dbgen.New(poolForTest)
	key, err := events.NewKeyPair("other-node")
	if err != nil {
		t.Fatal(err)
	}
	other := httpapi.New(httpapi.Config{Node: "two", Address: "127.0.0.1:0", ShutdownTimeout: 2 * time.Second},
		poolForTest, httpapi.Services{
			Identity: peopleForTest, Authz: authz.NewService(queries), Settings: settingsForTest,
			Rooms:    rooms.NewService(poolForTest, events.NewKeyring(key), "baraza.test", quiet),
			Notify:   notify.NewService(poolForTest, quiet),
			Presence: presence.NewService(queries),
			Broker:   realtime.NewPostgresBroker(poolForTest.Pool, "two", quiet),
		}, quiet)
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- other.Run(ctx) }()
	defer func() {
		stop()
		if err := <-stopped; err != nil {
			t.Errorf("the other node: %v", err)
		}
	}()
	there := httptest.NewServer(other.Handler())
	defer there.Close()

	desktops := map[string]desktopConnection{
		"here": connectDesktop(t, here, b.asha, "?notices=1"), "there": connectDesktop(t, there, b.asha, "?notices=1"),
	}
	waitUntilListening(t)
	page := connectDesktop(t, there, b.asha, "")

	// The last one is what everything before it has to have come before.
	const long = 1500
	first := sendMessage(t, b.handler, b.juma, b.roomID, "@asha "+strings.Repeat("<", long))
	mustCall(t, b.handler, http.MethodDelete, messagePath(b.roomID, first), nil, b.juma, http.StatusCreated)
	last := sendMessage(t, b.handler, b.juma, b.roomID, "@asha mwisho")

	want := []string{"notice " + first, "notice.changed " + first, "notice " + last}
	for name, desktop := range desktops {
		var got []string
		reading, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		for len(got) == 0 || got[len(got)-1] != want[len(want)-1] {
			if frame := desktop.next(t, reading); strings.HasPrefix(frame.Type, "notice") {
				got = append(got, frame.Type+" "+frame.Payload["message"].(string))
			}
		}
		cancel()
		for _, frame := range desktop.heard(t) {
			got = append(got, frame.Type+" "+frame.Payload["message"].(string))
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s heard\n%s\nwant\n%s", name, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	if heard := page.heard(t); len(heard) != 0 {
		t.Errorf("a page on the other node heard %v", heard)
	}
}

// waitUntilListening waits for a node to be listening to the others.
func waitUntilListening(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var listening bool
		if err := poolForTest.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND query = 'LISTEN baraza_private' AND state = 'idle')`).Scan(&listening); err != nil {
			t.Fatal(err)
		}
		if listening {
			return
		}
	}
	t.Fatal("the other node never listened")
}

// countingBroker stands in for the other nodes, where nobody is told anything.
type countingBroker struct {
	realtime.Alone
	mu    sync.Mutex
	waits []time.Duration
}

func (c *countingBroker) Whisper(_ context.Context, _ uuid.UUID, frame realtime.Frame, _ int, wait time.Duration) (int, error) {
	if frame.Type == realtime.FrameNotice {
		c.mu.Lock()
		c.waits = append(c.waits, wait)
		c.mu.Unlock()
		time.Sleep(wait)
	}
	return 0, nil
}

/*
The other nodes are asked only about somebody with connections there, and are
not waited for: a page open there never answers that it had a notice, and
whoever is told next would be waiting as well.
*/
func TestNobodyWaitsForADesktopThatMayNotBeThere(t *testing.T) {
	others := &countingBroker{}
	brokerForTest = func(*db.Pool) realtime.Broker { return others }
	defer func() { brokerForTest = nil }()
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()

	connectDesktop(t, server, b.asha, "")
	sendMessage(t, b.handler, b.juma, b.roomID, "@asha a page is open here")
	if len(others.waits) != 0 {
		t.Errorf("the other nodes were asked %d times about somebody connected only here", len(others.waits))
	}

	if err := presence.NewService(dbgen.New(poolForTest)).Connected(t.Context(),
		uuid.MustParse(accountID(t, b.handler, b.asha))); err != nil {
		t.Fatal(err)
	}
	sendMessage(t, b.handler, b.juma, b.roomID, "@asha something is open elsewhere")
	if len(others.waits) != 1 || others.waits[0] != 0 {
		t.Errorf("the other nodes were waited for %v, want once and not at all", others.waits)
	}
}

// comesBack is what a connection that asks for what was missed is sent, all of
// it, having come back with this query.
func (b blockingChannel) comesBack(t *testing.T, server *httptest.Server, token, query string) []aNotice {
	t.Helper()
	desktop, _ := openDesktop(t, server, token, query)
	// The first answer says that it has been started on, the second that all it
	// sent has come.
	heard := desktop.heard(t)
	serverOf(b.handler).WaitForBackground()
	return append(heard, desktop.heard(t)...)
}

// since asks for notices, and for what was missed from so long ago.
func since(ago time.Duration) string {
	return fmt.Sprintf("?notices=1&since=%d", time.Now().Add(-ago).UnixMilli())
}

func TestTheAnswerSaysWhatTimeItIs(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	before := time.Now().UnixMilli()
	_, answered := openDesktop(t, server, b.asha, "?notices=1")
	if now, err := strconv.ParseInt(answered, 10, 64); err != nil || now < before || now > time.Now().UnixMilli() {
		t.Errorf("the answer says it is %q, want the time in milliseconds", answered)
	}
	if _, answered := openDesktop(t, server, b.asha, ""); answered != "" {
		t.Errorf("a page that did not ask for notices is told it is %q", answered)
	}
}

/*
One notice for each conversation, the one with the newest message first: that
message, as it now is, and how many there were.
*/
func TestADesktopThatComesBackIsToldOfWhatItMissed(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	hers := sendMessage(t, b.handler, b.asha, b.roomID, "mine")
	direct := openDirectWith(t, b.handler, b.juma, "asha")
	other := connectDesktop(t, server, b.asha, "?notices=1")

	sendMessage(t, b.handler, b.juma, b.roomID, "@asha moja")
	sendMessage(t, b.handler, b.juma, direct, "between us")
	sendMessage(t, b.handler, b.juma, b.roomID, "@asha mbili")
	last := sendMessage(t, b.handler, b.juma, b.roomID, "@asha tatu")
	mustCall(t, b.handler, http.MethodPatch, messagePath(b.roomID, last), map[string]any{"body": "@asha **nne**"}, b.juma, http.StatusCreated)
	// Not a message, and not one she was to hear of.
	mustCall(t, b.handler, http.MethodPut, messagePath(b.roomID, hers)+"/reactions", map[string]any{"emoji": "👍"}, b.juma, http.StatusNoContent)
	sendMessage(t, b.handler, b.juma, b.roomID, "habari zenu")
	other.heard(t)

	heard := b.comesBack(t, server, b.asha, since(time.Minute))
	if len(heard) != 2 {
		t.Fatalf("heard %v, want one for each conversation", heard)
	}
	want := map[string]any{
		"message": last, "room": b.roomID, "name": "general", "direct": false,
		"hostedElsewhere": false, "noReply": false, "thread": "",
		"senderName": "juma", "body": "@asha nne", "reason": "mention", "missed": float64(3),
	}
	for key, value := range want {
		if got := heard[0].Payload[key]; got != value {
			t.Errorf("the notice says %s is %v, want %v", key, got, value)
		}
	}
	if sequence, _ := heard[0].Payload["sequence"].(float64); sequence <= float64(mustSequence(t, b.handler, b.asha, b.roomID, last)) {
		t.Errorf("its sequence is %v, want that of the edit", sequence)
	}
	if got := heard[1]; got.RoomID != direct || got.Payload["direct"] != true || got.Payload["reason"] != "direct" ||
		got.Payload["body"] != "between us" || got.Payload["missed"] != float64(1) {
		t.Errorf("the direct conversation is told of as %v", got)
	}

	if heard := other.heard(t); len(heard) != 0 {
		t.Errorf("another desktop of theirs, which was there all along, heard %v", heard)
	}
	for name, query := range map[string]string{
		"did not ask": "?notices=1", "asked with nothing": "?notices=1&since=", "asked with no number": "?notices=1&since=yesterday",
		"asked with too large a number": "?notices=1&since=99999999999999999999", "is ahead": since(-time.Hour),
		"is as far ahead as can be": "?notices=1&since=9223372036854775807",
		"wants no notices":          strings.Replace(since(time.Minute), "notices=1", "notices=0", 1),
	} {
		if heard := b.comesBack(t, server, b.asha, query); len(heard) != 0 {
			t.Errorf("one that %s heard %v", name, heard)
		}
	}
}

// By the same questions as any notice, as things are now.
func TestNothingIsSaidOfWhatIsNotToBeToldNow(t *testing.T) {
	for name, each := range map[string]struct {
		until func(t *testing.T, b blockingChannel, message string)
		want  int
	}{
		"nothing changed": {until: func(*testing.T, blockingChannel, string) {}, want: 1},
		"was read elsewhere": {until: func(t *testing.T, b blockingChannel, _ string) {
			mustCall(t, b.handler, http.MethodPost, "/api/me/notifications/rooms/"+b.roomID+"/read", nil, b.asha, http.StatusNoContent)
		}},
		"is busy": {until: func(t *testing.T, b blockingChannel, _ string) {
			mustCall(t, b.handler, http.MethodPut, "/api/me/status", map[string]any{"status": "busy"}, b.asha, http.StatusOK)
		}},
		"has muted it": {until: func(t *testing.T, b blockingChannel, _ string) {
			mustCall(t, b.handler, http.MethodPut, "/api/me/preferences/notifications",
				map[string]any{"level": "all", "muted": true, "room": b.roomID}, b.asha, http.StatusNoContent)
		}},
		"was deleted": {until: func(t *testing.T, b blockingChannel, message string) {
			mustCall(t, b.handler, http.MethodDelete, messagePath(b.roomID, message), nil, b.juma, http.StatusCreated)
		}},
		"has left": {until: func(t *testing.T, b blockingChannel, _ string) {
			mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/leave", nil, b.asha, http.StatusNoContent)
		}},
		"has blocked the sender": {until: func(t *testing.T, b blockingChannel, _ string) {
			block(t, b.handler, b.asha, b.juma)
		}},
		"may no longer read the channel": {until: func(t *testing.T, b blockingChannel, _ string) {
			withdraw(t, b.handler, b.admin, "channel.read", b.roomID)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBlockingChannel(t)
			server := httptest.NewServer(b.handler)
			defer server.Close()
			message := sendMessage(t, b.handler, b.juma, b.roomID, "@asha habari")
			each.until(t, b, message)
			if heard := b.comesBack(t, server, b.asha, since(time.Minute)); len(heard) != each.want {
				t.Errorf("heard %v, want %d", heard, each.want)
			}
		})
	}
}

// Where the newest may not be shown, the next that may be stands for it.
func TestTheNewestThatMayBeShownStandsForItsConversation(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	shown := sendMessage(t, b.handler, b.neema, b.roomID, "@asha from neema")
	sendMessage(t, b.handler, b.juma, b.roomID, "@asha from juma")
	gone := sendMessage(t, b.handler, b.neema, b.roomID, "@asha gone")
	mustCall(t, b.handler, http.MethodDelete, messagePath(b.roomID, gone), nil, b.neema, http.StatusCreated)
	block(t, b.handler, b.asha, b.juma)
	// As though it had been told of just as the block was made.
	unreadAgain(t)

	heard := b.comesBack(t, server, b.asha, since(time.Minute))
	if len(heard) != 1 || heard[0].Payload["message"] != shown || heard[0].Payload["missed"] != float64(2) {
		t.Errorf("heard %v, want neema's message, as one of two that are there", heard)
	}
}

// A reply leads to its thread, and says why it is told of.
func TestAMissedReplyNamesItsThread(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	root := sendMessage(t, b.handler, b.asha, b.roomID, "shall we?")
	reply := replyID(t, b.handler, b.juma, b.roomID, root, "yes")
	heard := b.comesBack(t, server, b.asha, since(time.Minute))
	if len(heard) != 1 || heard[0].Payload["message"] != reply || heard[0].Payload["thread"] != root || heard[0].Payload["reason"] != "reply" {
		t.Errorf("heard %v, want the reply in its thread", heard)
	}
}

func unreadAgain(t *testing.T) {
	t.Helper()
	if _, err := poolForTest.Exec(t.Context(), "UPDATE notifications SET read_at = NULL"); err != nil {
		t.Fatal(err)
	}
}

func TestAProgramIsToldWhatItMissedOnlyWhereItMayRead(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	sendMessage(t, b.handler, b.juma, b.roomID, "@asha habari")
	for scope, want := range map[string]int{"channel.read": 1, "channel.post": 0} {
		token, _ := issueToken(t, b.handler, b.asha, scope, []string{scope})
		if heard := b.comesBack(t, server, token, since(time.Minute)); len(heard) != want {
			t.Errorf("a token with %s heard %v, want %d", scope, heard, want)
		}
	}
}

// Somebody back after a month is not told of all of it.
func TestWhatIsToldOfWhatWasMissedHasALimit(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	var rooms []string
	for i := range 22 {
		room := makeRoom(t, b.handler, b.admin, fmt.Sprintf("room-%d", i), "public")
		joinRoom(t, b.handler, b.asha, room)
		sendMessage(t, b.handler, b.admin, room, "@asha habari")
		rooms = append(rooms, room)
	}
	slices.Reverse(rooms)
	// One that may not be told of takes nobody's place.
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+rooms[3]+"/leave", nil, b.asha, http.StatusNoContent)
	want := slices.Delete(slices.Clone(rooms), 3, 4)[:20]
	var got []string
	for _, notice := range b.comesBack(t, server, b.asha, since(time.Hour)) {
		got = append(got, notice.RoomID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("heard of %d conversations, %v, want the 20 with the newest messages, %v", len(got), got, want)
	}

	if _, err := poolForTest.Exec(t.Context(), `UPDATE notifications SET created_at = now() -
		CASE WHEN room_id = $1 THEN interval '6 days' ELSE interval '8 days' END`, rooms[0]); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{since(30 * 24 * time.Hour), "?notices=1&since=0", "?notices=1&since=-9223372036854775808"} {
		if heard := b.comesBack(t, server, b.asha, query); len(heard) != 1 || heard[0].RoomID != rooms[0] {
			t.Errorf("%s heard %v, want only what is from the last week", query, heard)
		}
	}
}

/*
What was missed is worked out apart from the connection, which is there at once,
and no longer than there is one. Something it reads is locked while it is, so it
cannot finish. That it did not is no error, and not in the log as one.
*/
func TestWorkingOutWhatWasMissedEndsWithTheConnection(t *testing.T) {
	for _, locked := range []string{"notifications", "user_blocks"} {
		t.Run(locked, func(t *testing.T) { endsWithTheConnection(t, locked) })
	}
}

func endsWithTheConnection(t *testing.T, locked string) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	sendMessage(t, b.handler, b.juma, b.roomID, "@asha habari")

	tx, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), "LOCK TABLE "+locked+" IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	serverOf(b.handler).WaitForBackground()
	httpapi.LogForTest(serverOf(b.handler), slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelError})))
	desktop, _ := openDesktop(t, server, b.asha, since(time.Minute))
	if heard := desktop.heard(t); len(heard) != 0 {
		t.Fatalf("heard %v, and nothing could be read", heard)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		serverOf(b.handler).WaitForBackground()
	}()
	select {
	case <-ended:
		t.Fatal("nothing was being worked out")
	case <-time.After(200 * time.Millisecond):
	}
	_ = desktop.socket.CloseNow()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("it went on for a connection that had closed")
	}
	if log.Len() != 0 {
		t.Errorf("the log says\n%s", &log)
	}
}
