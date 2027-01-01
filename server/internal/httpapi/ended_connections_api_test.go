package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
	with, _ := issueToken(t, handler, owner, "with", []string{"channel.read"})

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
