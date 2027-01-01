package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/httpapi"
	"github.com/AnoRebel/baraza/server/internal/realtime"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

// isEnded waits for the server to close it, which is well before a keepalive.
func (d desktopConnection) isEnded(t *testing.T, which string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		if _, _, err := d.socket.Read(ctx); err != nil {
			if ctx.Err() != nil {
				t.Errorf("%s is still open", which)
			}
			return
		}
	}
}

// otherSession is a session of somebody that is not the one asked with.
func otherSession(t *testing.T, handler http.Handler, token string) string {
	t.Helper()
	for _, entry := range decodeList(t, mustCall(t, handler, http.MethodGet, "/api/me/sessions", nil, token, http.StatusOK)) {
		if session := entry.(map[string]any); session["current"] != true {
			return session["id"].(string)
		}
	}
	t.Fatal("there is no other session")
	return ""
}

/*
What was opened with a session or a token closes when that ends, and nothing
else of the same person's or of anybody else's does.
*/
func TestALiveConnectionEndsWithWhatItWasOpenedWith(t *testing.T) {
	handler, post := withMail(t)
	admin := completeSetup(t, handler)
	registerVerified(t, handler, "asha", "asha@example.test")
	juma := registerAndSignIn(t, handler, "juma")
	server := httptest.NewServer(handler)
	defer server.Close()
	somebodyElse := connectDesktop(t, server, juma, "")
	signedIn := func() (string, desktopConnection) {
		token := signIn(t, handler, "asha", testPassword)
		return token, connectDesktop(t, server, token, "")
	}
	first, kept := signedIn()

	t.Run("signing out", func(t *testing.T) {
		token, connection := signedIn()
		mustCall(t, handler, http.MethodPost, "/api/auth/signout", nil, token, http.StatusNoContent)
		connection.isEnded(t, "the one signed out of")
		kept.heard(t)
	})
	t.Run("a removed device", func(t *testing.T) {
		_, connection := signedIn()
		mustCall(t, handler, http.MethodDelete, "/api/me/sessions/"+otherSession(t, handler, first), nil, first, http.StatusNoContent)
		connection.isEnded(t, "the removed device")
		kept.heard(t)
	})
	t.Run("a revoked token", func(t *testing.T) {
		secret, id := issueToken(t, handler, first, "a script", []string{"channel.read"})
		other, _ := issueToken(t, handler, first, "another", []string{"channel.read"})
		connection, stays := connectDesktop(t, server, secret, ""), connectDesktop(t, server, other, "")
		mustCall(t, handler, http.MethodDelete, "/api/me/tokens/"+id, nil, first, http.StatusNoContent)
		connection.isEnded(t, "the revoked token's")
		stays.heard(t)
		kept.heard(t)
	})
	t.Run("a new password", func(t *testing.T) {
		secret, _ := issueToken(t, handler, first, "a script", []string{"channel.read"})
		connection := connectDesktop(t, server, secret, "")
		mustCall(t, handler, http.MethodPost, "/api/auth/recover",
			map[string]string{"email": "asha@example.test"}, "", http.StatusAccepted)
		mustCall(t, handler, http.MethodPost, "/api/auth/recover/redeem",
			map[string]string{"token": tokenFromMail(t, post), "password": testPassword}, "", http.StatusOK)
		connection.isEnded(t, "a token's from before")
		kept.isEnded(t, "a session's from before")
	})
	t.Run("a suspended account", func(t *testing.T) {
		_, connection := signedIn()
		suspend(t, handler, admin, accountID(t, handler, signIn(t, handler, "asha", testPassword)))
		connection.isEnded(t, "the suspended account's")
	})
	t.Run("a program's credential, and the program", func(t *testing.T) {
		app := registerApp(t, handler, admin, "channel.read")
		id := app["id"].(string)
		room := makeRoom(t, handler, admin, "deploys", "public")
		one := approveApp(t, handler, admin, id, []string{"channel.read"}, room)
		path := "/api/admin/applications/" + id
		detail := decode(t, mustCall(t, handler, http.MethodGet, path, nil, admin, http.StatusOK))
		oldest := detail["credentials"].([]any)[0].(map[string]any)["id"].(string)
		two := decode(t, mustCall(t, handler, http.MethodPost, path+"/credentials", nil, admin, http.StatusCreated))["token"].(string)
		old, current := connectDesktop(t, server, one, ""), connectDesktop(t, server, two, "")

		mustCall(t, handler, http.MethodDelete, path+"/credentials/"+oldest, nil, admin, http.StatusNoContent)
		old.isEnded(t, "the revoked credential's")
		current.heard(t)
		mustCall(t, handler, http.MethodPost, path+"/remove", map[string]any{"content": "retain"}, admin, http.StatusOK)
		current.isEnded(t, "the removed application's")
	})
	somebodyElse.heard(t)
}

func TestALiveConnectionEndsOnEveryNode(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	brokerForTest = func(pool *db.Pool) realtime.Broker { return realtime.NewPostgresBroker(pool.Pool, "one", quiet) }
	defer func() { brokerForTest = nil }()
	handler := newTestAPI(t)
	completeSetup(t, handler)
	asha := registerAndSignIn(t, handler, "asha")
	key, err := events.NewKeyPair("other-node")
	if err != nil {
		t.Fatal(err)
	}
	other := httpapi.New(httpapi.Config{Node: "two", Address: "127.0.0.1:0", ShutdownTimeout: 2 * time.Second},
		poolForTest, httpapi.Services{
			Identity: peopleForTest, Authz: authz.NewService(dbgen.New(poolForTest)), Settings: settingsForTest,
			Rooms:  rooms.NewService(poolForTest, events.NewKeyring(key), "baraza.test", quiet),
			Broker: realtime.NewPostgresBroker(poolForTest.Pool, "two", quiet),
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
	waitUntilListening(t)

	ended := connectDesktop(t, there, asha, "")
	kept := connectDesktop(t, there, signIn(t, handler, "asha", testPassword), "")
	mustCall(t, handler, http.MethodPost, "/api/auth/signout", nil, asha, http.StatusNoContent)
	ended.isEnded(t, "the one at the other node")
	kept.heard(t)
}

// What runs out by itself is found at the next keepalive.
func TestALiveConnectionDoesNotOutlastItsSession(t *testing.T) {
	keepaliveForTest = 200 * time.Millisecond
	defer func() { keepaliveForTest = 0 }()
	handler := newTestAPI(t)
	completeSetup(t, handler)
	asha := registerAndSignIn(t, handler, "asha")
	server := httptest.NewServer(handler)
	defer server.Close()
	connection := connectDesktop(t, server, asha, "")
	time.Sleep(500 * time.Millisecond)
	connection.heard(t)
	run(t, "UPDATE sessions SET expires_at = NOW() - INTERVAL '1 second'")
	connection.isEnded(t, "the expired session's")
}

// What people wrote is not handed to a token that may not read it.
func TestATokenThatMayNotReadIsNotHandedWhatWasWritten(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	room := makeRoom(t, handler, owner, "general", "public")
	without, _ := issueToken(t, handler, owner, "without", []string{"channel.post"})
	with, _ := issueToken(t, handler, owner, "with", []string{"channel.read", "channel.post"})

	nothing := "/00000000-0000-0000-0000-000000000000"
	for _, ask := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/me/notifications", nil},
		{http.MethodGet, "/api/me/notifications/count", nil},
		{http.MethodPost, "/api/me/notifications" + nothing + "/read", nil},
		{http.MethodPost, "/api/me/notifications/rooms/" + room + "/read", nil},
		{http.MethodPost, "/api/me/push/subscriptions", map[string]any{"endpoint": "https://push.example.test/a",
			"keys": map[string]string{"p256dh": "x", "auth": "y"}}},
		{http.MethodGet, "/api/me/files", nil},
		{http.MethodGet, "/api/me/scheduled", nil},
		{http.MethodPatch, "/api/me/scheduled" + nothing, map[string]any{}},
		{http.MethodPost, "/api/me/scheduled" + nothing + "/send", nil},
		{http.MethodGet, "/api/search?q=mkutano", nil},
		{http.MethodGet, "/api/search/everything?q=mkutano", nil},
		{http.MethodPost, "/api/rooms/" + room + "/translations", map[string]any{"messages": []string{"x"}}},
	} {
		if code := call(t, handler, ask.method, ask.path, ask.body, without).Code; code != http.StatusForbidden {
			t.Errorf("%s %s answered a token without channel.read with %d", ask.method, ask.path, code)
		}
		for name, token := range map[string]string{"a token with it": with, "the person": owner} {
			if code := call(t, handler, ask.method, ask.path, ask.body, token).Code; code == http.StatusForbidden ||
				code == http.StatusUnauthorized {
				t.Errorf("%s %s refused %s with %d", ask.method, ask.path, name, code)
			}
		}
	}
}

/*
An issue is read without reading channels, and what was said about it, or in the
channel it came from, is not. A file is as the message it was sent with.
*/
func TestATokenThatMayNotReadChannelsReadsAnIssueAlone(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	room := makeRoom(t, handler, owner, "general", "public")
	message := sendMessage(t, handler, owner, room, "mkutano saa kumi")
	startProject(t, handler, owner, "AUTH", "public")
	issue := decode(t, mustCall(t, handler, http.MethodPost, "/api/projects/AUTH/issues", map[string]any{
		"title": "The mkutano", "originChannel": room, "originEvent": message,
	}, owner, http.StatusCreated))
	comment(t, handler, owner, issue["id"].(string), "The mkutano was moved")
	sent, unsent := uploadedID(t, handler, owner, room, "sent.png"), uploadedID(t, handler, owner, room, "unsent.png")
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+room+"/messages",
		map[string]any{"body": "a picture", "attachmentIds": []string{sent}}, owner, http.StatusCreated)
	without, _ := issueToken(t, handler, owner, "without", []string{"channel.post", "moderation.review", "server.configure"})
	with, _ := issueToken(t, handler, owner, "with", []string{"channel.read", "moderation.review", "server.configure"})

	for _, who := range []struct {
		name, token string
		reads       bool
	}{{"a token without channel.read", without, false}, {"a token with it", with, true}, {"the person", owner, true}} {
		t.Run(who.name, func(t *testing.T) {
			found := decode(t, mustCall(t, handler, http.MethodGet, "/api/issues/search?q=mkutano", nil, who.token, http.StatusOK))
			if issues := found["issues"].([]any); len(issues) != 1 {
				t.Errorf("%d issues were found", len(issues))
			}
			if said := found["discussions"].([]any); (len(said) == 1) != who.reads {
				t.Errorf("what was said was found as %v", said)
			}
			read := decode(t, mustCall(t, handler, http.MethodGet, "/api/issues/AUTH-1", nil, who.token, http.StatusOK))
			if origin := read["origin"].(map[string]any); origin["disclosed"] != who.reads || (origin["message"] != nil) != who.reads {
				t.Errorf("where it came from reads %v", origin)
			}

			want := map[bool]int{true: http.StatusOK, false: http.StatusForbidden}[who.reads]
			for _, ask := range []struct {
				method, path string
				body         any
				want         int
			}{
				{http.MethodGet, "/api/issues/AUTH-1/discussion/search?q=moved", nil, want},
				{http.MethodGet, "/api/attachments/" + sent, nil, want},
				{http.MethodPut, "/api/attachments/" + sent + "/sensitive", map[string]any{"sensitive": true}, want},
				{http.MethodGet, "/api/attachments/" + unsent, nil, http.StatusOK},
				{http.MethodPut, "/api/attachments/" + unsent + "/sensitive", map[string]any{"sensitive": true}, http.StatusOK},
			} {
				if code := call(t, handler, ask.method, ask.path, ask.body, who.token).Code; code != ask.want {
					t.Errorf("%s %s answered %d, want %d", ask.method, ask.path, code, ask.want)
				}
			}
			stored := mustCall(t, handler, http.MethodGet, "/api/admin/storage/files?conversation="+room, nil, who.token, http.StatusOK)
			if strings.Contains(stored.Body.String(), "sent.png") != who.reads {
				t.Errorf("the stored files are %s", stored.Body)
			}
			preview := call(t, handler, http.MethodGet, "/api/attachments/"+sent+"/preview", nil, who.token).Code
			if (preview != http.StatusForbidden) != who.reads {
				t.Errorf("the preview answered %d", preview)
			}
		})
	}
}

/*
Changing, sending and taking back what its person wrote asks a token for what
writing it does. Moderating keeps its own permission, and a person's session is
asked for nothing more.
*/
func TestATokenThatMayNotPostLeavesWhatItsPersonWrote(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	room := makeRoom(t, handler, owner, "general", "public")
	reading, _ := issueToken(t, handler, owner, "reading", []string{"channel.read"})
	posting, _ := issueToken(t, handler, owner, "posting", []string{"channel.read", "channel.post"})
	moderating, _ := issueToken(t, handler, owner, "moderating", []string{"message.delete.any", "moderation.review"})

	messages := "/api/rooms/" + room + "/messages"
	message := func() string { return messages + "/" + sendMessage(t, handler, owner, room, "mkutano saa kumi") }
	file := func() string {
		id := uploadedID(t, handler, owner, room, "a.png")
		mustCall(t, handler, http.MethodPost, messages,
			map[string]any{"body": "a picture", "attachmentIds": []string{id}}, owner, http.StatusCreated)
		return "/api/attachments/" + id
	}
	scheduled := func() string {
		made := decode(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+room+"/scheduled", map[string]any{
			"body": "later", "sendAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		}, owner, http.StatusCreated))
		return "/api/me/scheduled/" + made["id"].(string)
	}

	for _, ask := range []struct {
		name, method string
		path         func() string
		after        string
		body         any
		moderates    bool
	}{
		{"editing a message", http.MethodPatch, message, "", map[string]any{"body": "mkutano saa tisa"}, false},
		{"deleting a message", http.MethodDelete, message, "", nil, true},
		{"setting when a message expires", http.MethodPut, message, "/lifetime",
			map[string]any{"kind": "after_sending", "seconds": 3600}, true},
		{"deleting a file that was sent", http.MethodDelete, file, "", nil, true},
		{"rewording a scheduled message", http.MethodPatch, scheduled, "", map[string]any{"body": "later still"}, false},
		{"sending a scheduled message now", http.MethodPost, scheduled, "/send", nil, false},
		{"cancelling a scheduled message", http.MethodDelete, scheduled, "", nil, false},
	} {
		t.Run(ask.name, func(t *testing.T) {
			path := ask.path() + ask.after
			refused := call(t, handler, ask.method, path, ask.body, reading)
			if refused.Code != http.StatusForbidden || !strings.Contains(refused.Body.String(), "channel.post") {
				t.Errorf("a token that may only read was answered %d: %s", refused.Code, refused.Body)
			}
			moderated := call(t, handler, ask.method, path, ask.body, moderating).Code
			if (moderated != http.StatusForbidden) != ask.moderates {
				t.Errorf("a token that may only moderate was answered %d", moderated)
			}
			for name, token := range map[string]string{"a token that may post": posting, "the person": owner} {
				if answered := call(t, handler, ask.method, ask.path()+ask.after, ask.body, token); answered.Code >= 300 {
					t.Errorf("%s was answered %d: %s", name, answered.Code, answered.Body)
				}
			}
		})
	}
}

/*
Enquiries and agreements are letters between two people: reading one asks a
token for channel.read, and writing or answering one for channel.post as well.
*/
func TestATokenNeedsItsScopeForDirectoryLetters(t *testing.T) {
	handler, _ := withDirectory(t)
	juma := publicDeveloper(t, handler, "juma")
	client := registerAndSignIn(t, handler, "client")
	id := engagementID(t, handler, client, juma)
	startProject(t, handler, juma, "AUTH", "public")

	tokens := map[string]string{}
	for name, scope := range map[string][]string{
		"reading": {"channel.read"}, "posting": {"channel.post"}, "both": {"channel.read", "channel.post"},
	} {
		tokens[name], _ = issueToken(t, handler, juma, name, scope)
	}
	tokens["the person"] = juma

	nothing := "/00000000-0000-0000-0000-000000000000"
	engagement := "/api/directory/engagements/" + id
	for _, ask := range []struct {
		method, path string
		allowed      []string
	}{
		{http.MethodGet, "/api/directory/me/enquiries", []string{"reading", "both"}},
		{http.MethodGet, "/api/directory/me/engagements", []string{"reading", "both"}},
		{http.MethodGet, "/api/directory/projects/AUTH/engagements", []string{"reading", "both"}},
		{http.MethodGet, engagement, []string{"reading", "both"}},
		{http.MethodGet, engagement + "/proposals", []string{"reading", "both"}},
		{http.MethodGet, engagement + "/agreement/export", []string{"reading", "both"}},
		// What is answered is what was just written, and nobody else's words.
		{http.MethodPost, "/api/directory/profiles/nobody/enquiries", []string{"posting", "both"}},
		{http.MethodPost, "/api/directory/enquiries" + nothing + "/accept", []string{"both"}},
		{http.MethodPost, "/api/directory/enquiries" + nothing + "/decline", []string{"both"}},
		{http.MethodPost, "/api/directory/enquiries" + nothing + "/withdraw", []string{"both"}},
		{http.MethodPost, engagement + "/proposals", []string{"both"}},
		{http.MethodPost, engagement + "/proposals" + nothing + "/responses", []string{"both"}},
		{http.MethodPost, engagement + "/start", []string{"both"}},
		{http.MethodPost, engagement + "/complete", []string{"both"}},
		{http.MethodPost, engagement + "/confirm-completion", []string{"both"}},
		{http.MethodPost, engagement + "/revisions", []string{"both"}},
		{http.MethodPost, engagement + "/revisions/1/withdraw", []string{"both"}},
		{http.MethodPut, "/api/directory/engagements" + nothing + "/project", []string{"both"}},
		{http.MethodDelete, "/api/directory/engagements" + nothing + "/project", []string{"both"}},
		{http.MethodPost, "/api/directory/engagements" + nothing + "/withdraw", []string{"both"}},
	} {
		for name, token := range tokens {
			answered := call(t, handler, ask.method, ask.path, map[string]any{}, token)
			lacks := strings.Contains(answered.Body.String(), "channel.read") || strings.Contains(answered.Body.String(), "channel.post")
			refused := answered.Code == http.StatusForbidden && lacks
			if want := name != "the person" && !slices.Contains(ask.allowed, name); refused != want {
				t.Errorf("%s %s answered %s with %d: %s", ask.method, ask.path, name, answered.Code, answered.Body)
			}
		}
	}
}

// Where channel.read is withdrawn, a channel's files are closed with its
// messages. A file somebody has not sent yet is still theirs.
func TestWithdrawingReadInOneChannelClosesItsFiles(t *testing.T) {
	handler := newTestAPI(t)
	admin := completeSetup(t, handler)
	staff := makeRoom(t, handler, admin, "staff", "public")
	member := registerAndSignIn(t, handler, "amina")
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+staff+"/join", nil, member, http.StatusOK)

	sent, unsent := uploadedID(t, handler, member, staff, "sent.png"), uploadedID(t, handler, member, staff, "unsent.png")
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+staff+"/messages",
		map[string]any{"body": "a picture", "attachmentIds": []string{sent}}, member, http.StatusCreated)
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+sent, nil, member, http.StatusOK)

	withdraw(t, handler, admin, "channel.read", staff)

	mark := map[string]any{"sensitive": true}
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+sent, nil, member, http.StatusForbidden)
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+sent+"/preview", nil, member, http.StatusForbidden)
	mustCall(t, handler, http.MethodPut, "/api/attachments/"+sent+"/sensitive", mark, member, http.StatusForbidden)
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+unsent, nil, member, http.StatusOK)
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+sent, nil, admin, http.StatusOK)
}

/*
How somebody signs in, and what may act as them, is for the person alone: no API
token begins, changes, lists or ends any of it, whatever its scope.
*/
func TestHowSomebodySignsInIsTheirsAlone(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	var scope []string
	held := decode(t, mustCall(t, handler, http.MethodGet, "/api/me/permissions", nil, owner, http.StatusOK))
	for _, name := range held["permissions"].([]any) {
		scope = append(scope, name.(string))
	}
	program, _ := issueToken(t, handler, owner, "everything", scope)
	app := registerApp(t, handler, owner, "moderation.review")["id"].(string)

	nothing := "/00000000-0000-0000-0000-000000000000"
	asks := []struct{ method, path string }{
		{http.MethodGet, "/api/me/second-factor"},
		{http.MethodPost, "/api/me/second-factor/begin"},
		{http.MethodPost, "/api/me/second-factor/confirm"},
		{http.MethodPost, "/api/me/second-factor/recovery-codes"},
		{http.MethodPost, "/api/me/second-factor/disable"},
		{http.MethodGet, "/api/me/passkeys"},
		{http.MethodPost, "/api/me/passkeys/begin"},
		{http.MethodPost, "/api/me/passkeys/finish"},
		{http.MethodPatch, "/api/me/passkeys" + nothing},
		{http.MethodDelete, "/api/me/passkeys" + nothing},
		{http.MethodGet, "/api/me/tokens"},
		{http.MethodPost, "/api/me/tokens"},
		{http.MethodDelete, "/api/me/tokens" + nothing},
		{http.MethodPost, "/api/me/email"},
		{http.MethodGet, "/api/me/sessions"},
		{http.MethodDelete, "/api/me/sessions" + nothing},
		{http.MethodGet, "/api/auth/oauth/testing/start"},
		{http.MethodPost, "/api/me/calendar-feed"},
		{http.MethodDelete, "/api/me/calendar-feed"},
		{http.MethodPut, "/api/me/translation/connections/libretranslate"},
		{http.MethodDelete, "/api/me/translation/connections/libretranslate"},
		{http.MethodPost, "/api/admin/applications/" + app + "/approve"},
		{http.MethodPost, "/api/admin/applications/" + app + "/credentials"},
		{http.MethodDelete, "/api/admin/applications/" + app + "/credentials" + nothing},
	}
	for _, ask := range asks {
		recorder := call(t, handler, ask.method, ask.path, map[string]any{}, program)
		if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(),
			"only the person can do that, signed in, and not a program holding a token") {
			t.Errorf("%s %s answered a token with %d %s", ask.method, ask.path, recorder.Code, recorder.Body)
		}
		if ask.path == "/api/auth/oauth/testing/start" {
			continue // No provider is configured here.
		}
		if recorder := call(t, handler, ask.method, ask.path, map[string]any{}, owner); recorder.Code == http.StatusForbidden {
			t.Errorf("%s %s refused the person: %s", ask.method, ask.path, recorder.Body)
		}
	}

	// It still reads whose it is.
	for _, path := range []string{"/api/me", "/api/me/permissions", "/api/me/email", "/api/me/username"} {
		mustCall(t, handler, http.MethodGet, path, nil, program, http.StatusOK)
	}
}
