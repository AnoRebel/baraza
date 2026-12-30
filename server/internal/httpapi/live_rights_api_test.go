package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// ask sends one action over a live connection and reads frames up to the first
// of one of the types given, which it returns with the types that came before.
func ask(t *testing.T, ctx context.Context, socket *websocket.Conn, action map[string]any, until ...string) (map[string]any, []string) {
	t.Helper()
	request, _ := json.Marshal(action)
	if err := socket.Write(ctx, websocket.MessageText, request); err != nil {
		t.Fatalf("sending %v: %v", action["action"], err)
	}
	var before []string
	for {
		_, data, err := socket.Read(ctx)
		if err != nil {
			t.Fatalf("the connection ended before %v: %v", until, err)
		}
		var frame map[string]any
		if err := json.Unmarshal(data, &frame); err != nil {
			t.Fatal(err)
		}
		kind, _ := frame["type"].(string)
		if slices.Contains(until, kind) {
			return frame, before
		}
		before = append(before, kind)
	}
}

// maySubscribe is whether a new live connection may subscribe to a channel.
func maySubscribe(t *testing.T, server *httptest.Server, token, roomID string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	socket := liveConnection(t, ctx, server, token)
	frame, _ := ask(t, ctx, socket, map[string]any{"action": "subscribe", "rooms": []string{roomID}}, "subscribed", "error")
	return frame["type"] == "subscribed"
}

func TestATokenSubscribesOnlyWhereItMayRead(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	narrow, _ := issueToken(t, b.handler, b.asha, "writes", []string{"channel.post"})
	reader, _ := issueToken(t, b.handler, b.asha, "reads", []string{"channel.read"})

	for name, each := range map[string]struct {
		token string
		may   bool
	}{"the session": {b.asha, true}, "a token that reads": {reader, true}, "a token that does not": {narrow, false}} {
		if got := maySubscribe(t, server, each.token, b.roomID); got != each.may {
			t.Errorf("%s: subscribed %v, want %v", name, got, each.may)
		}
	}
}

// An application is judged by its grant, in its own channels.
func TestAnApplicationSubscribesByItsGrant(t *testing.T) {
	handler, admin, roomID, appID, credential := botFixture(t, "channel.read", "channel.post")
	server := httptest.NewServer(handler)
	defer server.Close()
	elsewhere := makeRoom(t, handler, admin, "elsewhere", "public")

	if !maySubscribe(t, server, credential, roomID) {
		t.Error("an application that may read its channel could not subscribe to it")
	}
	if maySubscribe(t, server, credential, elsewhere) {
		t.Error("an application subscribed to a channel it was not given")
	}
	if _, err := poolForTest.Exec(t.Context(),
		`UPDATE applications SET granted_permissions = '{channel.post}' WHERE id = $1`, appID); err != nil {
		t.Fatal(err)
	}
	if maySubscribe(t, server, credential, roomID) {
		t.Error("an application that may not read its channel subscribed to it")
	}
}

/*
A moderator is shown what somebody they blocked writes, because they moderate. A
token of theirs that does not carry that right is shown what anybody else who
blocked them is, over HTTP and live alike.
*/
func TestAModeratorsNarrowTokenIsKeptFromWhomTheyBlocked(t *testing.T) {
	b := newBlockingChannel(t)
	block(t, b.handler, b.admin, b.juma)
	narrow, _ := issueToken(t, b.handler, b.admin, "reads", []string{"channel.read"})
	moderates, _ := issueToken(t, b.handler, b.admin, "moderates", []string{"channel.read", "message.delete.any"})
	server := httptest.NewServer(b.handler)
	defer server.Close()

	before := sendMessage(t, b.handler, b.asha, b.roomID, "before")
	since := mustSequence(t, b.handler, b.admin, b.roomID, before)
	tokens := map[string]string{"session": b.admin, "narrow": narrow, "moderates": moderates}
	live := map[string]liveChannel{}
	for name, token := range tokens {
		live[name] = listen(t, server.URL, token, b.roomID, -1)
	}
	fromJuma := sendMessage(t, b.handler, b.juma, b.roomID, "from juma")
	fromAsha := sendMessage(t, b.handler, b.asha, b.roomID, "from asha")

	check := func(when, name string, ids []string) {
		t.Helper()
		if got, want := slices.Contains(ids, fromJuma), name != "narrow"; got != want {
			t.Errorf("%s, %s: shown %v, want %v", when, name, got, want)
		}
	}
	for name := range tokens {
		check("as it is sent", name, live[name].until(t, fromAsha))
	}
	serverOf(b.handler).DeliverAnnounced(t.Context(), fromJuma, b.roomID)
	serverOf(b.handler).DeliverAnnounced(t.Context(), fromAsha, b.roomID)
	for name, token := range tokens {
		check("from another node", name, live[name].until(t, fromAsha))
		check("on coming back", name, listen(t, server.URL, token, b.roomID, since).until(t, fromAsha))
		if got, want := strings.Contains(b.read(t, token, "/api/rooms/"+b.roomID+"/messages"), "from juma"), name != "narrow"; got != want {
			t.Errorf("over HTTP, %s: shown %v, want %v", name, got, want)
		}
	}
}

/*
What is sent to one person, wherever they are connected, reaches a token of
theirs only where the token carries the right to it.
*/
func TestAPersonsTokenHearsOnlyWhatItMayRead(t *testing.T) {
	handler, admin, roomID, amina, baraka := withCalls(t)
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()

	setSetting(t, handler, admin, "events.reminder_minutes", "60")
	backend := makeRoom(t, handler, admin, "backend", "public")
	joinRoom(t, handler, baraka, backend)
	start := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Second)
	event := makeEvent(t, handler, admin, map[string]any{
		"startsAt": start.Format(time.RFC3339), "endsAt": start.Add(time.Hour).Format(time.RFC3339),
		"visibility": "channel", "channelId": backend,
	})["id"].(string)
	answer(t, handler, baraka, event, "going")
	backdate(t, event, 2*time.Hour)
	messageID := postInteractive(t, handler, admin, roomID, []map[string]any{{"name": "approve", "label": "Approve"}})

	sockets := map[string]*websocket.Conn{"session": liveConnection(t, ctx, server, baraka)}
	for name, scope := range map[string][]string{
		"reads": {"channel.read"}, "calls": {"call.join"}, "neither": {"channel.post"},
	} {
		token, _ := issueToken(t, handler, baraka, name, scope)
		sockets[name] = liveConnection(t, ctx, server, token)
	}

	press := decode(t, pressWith(t, handler, baraka, roomID, messageID, "approve", nil))["id"].(string)
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/presses/"+press+"/reply",
		map[string]any{"body": "for you alone"}, admin, http.StatusCreated)
	direct := directCallBetween(t, handler, amina, baraka)
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+direct+"/call/ring", map[string]any{}, amina, http.StatusOK)
	if sent := serverBehind(t, handler).RemindOfEvents(ctx, time.Now()); sent != 1 {
		t.Fatalf("%d reminders were sent", sent)
	}
	mustCall(t, handler, http.MethodDelete, "/api/rooms/"+roomID+"/members/"+accountID(t, handler, baraka),
		nil, admin, http.StatusNoContent)

	for name, want := range map[string][]string{
		"session": {"private", "call.ring", "event.reminder", "event"},
		"reads":   {"private", "event.reminder", "event"},
		"calls":   {"call.ring"},
		"neither": nil,
	} {
		_, got := ask(t, ctx, sockets[name], map[string]any{"action": "ping"}, "pong")
		got = slices.DeleteFunc(got, func(kind string) bool {
			return !slices.Contains([]string{"private", "call.ring", "event.reminder", "event"}, kind)
		})
		if !slices.Equal(got, want) {
			t.Errorf("%s heard %v, want %v", name, got, want)
		}
	}
}

func TestATokenSignalsInACallOnlyIfItMayJoinOne(t *testing.T) {
	handler, _, room, amina, baraka := withCalls(t)
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	started := decode(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+room+"/call", map[string]any{"audio": true}, amina, http.StatusOK))
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+room+"/call", map[string]any{"audio": true}, baraka, http.StatusOK)
	signal := map[string]any{"action": "signal", "call": started["id"], "to": accountID(t, handler, baraka),
		"signal": map[string]string{"sdp": "an offer"}}

	for scope, may := range map[string]bool{"channel.read": false, "call.join": true} {
		token, _ := issueToken(t, handler, amina, scope, []string{scope})
		socket := liveConnection(t, ctx, server, token)
		request, _ := json.Marshal(signal)
		if err := socket.Write(ctx, websocket.MessageText, request); err != nil {
			t.Fatal(err)
		}
		_, before := ask(t, ctx, socket, map[string]any{"action": "ping"}, "pong")
		if refused := slices.Contains(before, "error"); refused == may {
			t.Errorf("signalling with %s: refused %v, want %v", scope, refused, !may)
		}
	}
}

// What a moderator is let past, a token of theirs is let past only if it
// carries the right to moderate.
func TestAModeratorsNarrowTokenIsNotExempt(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	juma := registerAndSignIn(t, handler, "juma")
	joinRoom(t, handler, juma, roomID)
	setPrivacy(t, handler, juma, map[string]any{"showsLastSeen": false, "directMessages": "nobody"})
	narrow, _ := issueToken(t, handler, owner, "reads", []string{"channel.read"})
	moderates, _ := issueToken(t, handler, owner, "moderates", []string{"channel.read", "moderation.review"})

	looks := func(token string) int {
		mustCall(t, handler, http.MethodGet, "/api/rooms/"+roomID+"/members?moderating=true", nil, token, http.StatusOK)
		recorded := 0
		for _, entry := range decodeAudit(t, call(t, handler, http.MethodGet, "/api/admin/audit?limit=50", nil, owner)) {
			if entry.Action == "user.withheld_details.viewed" {
				recorded++
			}
		}
		return recorded
	}
	if looks(narrow) != 0 {
		t.Error("a token that may not moderate was shown what somebody withheld")
	}
	if looks(moderates) != 1 {
		t.Error("a token that may moderate was not shown it")
	}

	open := func(token string) int {
		return call(t, handler, http.MethodPost, "/api/direct",
			map[string]any{"userIds": []string{accountID(t, handler, juma)}}, token).Code
	}
	if code := open(narrow); code != http.StatusForbidden {
		t.Errorf("a token that may not moderate opened a conversation: %d", code)
	}
	if code := open(moderates); code != http.StatusOK {
		t.Errorf("a token that may moderate could not open one: %d", code)
	}
}

// A webhook reads on, so a token makes one only for what it may itself read.
func TestATokenMakesAWebhookOnlyForWhatItMayRead(t *testing.T) {
	handler, owner, roomID := webhookFixture(t, nil)
	narrow, _ := issueToken(t, handler, owner, "writes", []string{"channel.post"})
	wide, _ := issueToken(t, handler, owner, "reads", []string{"channel.read", "user.read.all"})

	subscribe := func(token string, body map[string]any) int {
		body["label"], body["url"] = "ci", "https://example.org/hook"
		return call(t, handler, http.MethodPost, "/api/me/webhooks", body, token).Code
	}
	inRoom := func() map[string]any {
		return map[string]any{"roomId": roomID, "eventTypes": []string{"message.sent"}}
	}
	onServer := func() map[string]any {
		return map[string]any{"scope": "server", "eventTypes": []string{"account.created"}}
	}
	for name, each := range map[string]struct {
		token                      string
		inRoom, onServer, offering int
	}{
		"a token that does not read": {narrow, http.StatusNotFound, http.StatusForbidden, 0},
		"a token that does":          {wide, http.StatusCreated, http.StatusCreated, 1},
		"the session":                {owner, http.StatusCreated, http.StatusCreated, 1},
	} {
		if code := subscribe(each.token, inRoom()); code != each.inRoom {
			t.Errorf("%s: for a channel %d, want %d", name, code, each.inRoom)
		}
		if code := subscribe(each.token, onServer()); code != each.onServer {
			t.Errorf("%s: for the server's accounts %d, want %d", name, code, each.onServer)
		}
		offered := mustCall(t, handler, http.MethodGet, "/api/webhooks/event-types", nil, each.token, http.StatusOK).Body.String()
		var kinds struct {
			Catalogue []struct {
				Name      string `json:"name"`
				Available bool   `json:"available"`
			} `json:"catalogue"`
		}
		if err := json.Unmarshal([]byte(offered), &kinds); err != nil {
			t.Fatal(err)
		}
		for _, kind := range kinds.Catalogue {
			if kind.Name == "account.created" && kind.Available != (each.offering == 1) {
				t.Errorf("%s: account.created offered %v", name, kind.Available)
			}
		}
	}
}

// Turning a webhook back on asks what making it asked, of the token and of
// whoever it belongs to.
func TestAWebhookIsTurnedOnOnlyForWhatMayBeRead(t *testing.T) {
	handler, owner, roomID := webhookFixture(t, nil)
	amina := registerAndSignIn(t, handler, "amina")
	joinRoom(t, handler, amina, roomID)
	narrow, _ := issueToken(t, handler, owner, "writes", []string{"channel.post"})
	wide, _ := issueToken(t, handler, owner, "reads", []string{"channel.read", "user.read.all"})
	hook := func(token string, body map[string]any) string {
		body["label"], body["url"] = "ci", "https://example.org/hook"
		id, _ := decode(t, mustCall(t, handler, http.MethodPost, "/api/me/webhooks", body, token, http.StatusCreated))["id"].(string)
		return id
	}
	enable := func(token, id string) int {
		if _, err := poolForTest.Exec(t.Context(),
			"UPDATE webhook_subscriptions SET state = 'disabled' WHERE id = $1", id); err != nil {
			t.Fatal(err)
		}
		return call(t, handler, http.MethodPost, "/api/me/webhooks/"+id+"/enable", nil, token).Code
	}

	inRoom := hook(owner, map[string]any{"roomId": roomID, "eventTypes": []string{"message.sent"}})
	onServer := hook(owner, map[string]any{"scope": "server", "eventTypes": []string{"account.created"}})
	for _, each := range []struct {
		name, token, id string
		want            int
	}{
		{"a channel's, by a token that does not read", narrow, inRoom, http.StatusNotFound},
		{"the server's, by a token that may not see accounts", narrow, onServer, http.StatusForbidden},
		{"a channel's, by a token that reads", wide, inRoom, http.StatusOK},
		{"the server's, by a token that may see accounts", wide, onServer, http.StatusOK},
		{"a channel's, by its owner", owner, inRoom, http.StatusOK},
	} {
		if code := enable(each.token, each.id); code != each.want {
			t.Errorf("%s: %d, want %d", each.name, code, each.want)
		}
	}

	hers := hook(amina, map[string]any{"roomId": roomID, "eventTypes": []string{"message.sent"}})
	if code := enable(amina, hers); code != http.StatusOK {
		t.Errorf("a member turned hers on: %d", code)
	}
	withdraw(t, handler, owner, "channel.read", roomID)
	if code := enable(amina, hers); code != http.StatusNotFound {
		t.Errorf("somebody who may no longer read the channel turned hers on: %d", code)
	}
}
