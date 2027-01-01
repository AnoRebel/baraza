package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/apps/desktop/internal/credentials"
)

// aCode is one of the shape the server gives.
func aCode(of string) string {
	hash := sha256.Sum256([]byte(of))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}

/*
aRound is a sign-in through a provider from the server's side and the browser's:
what the server was told, and what the browser does once it is opened.
*/
type aRound struct {
	*aBaraza
	t          *testing.T
	service    *Service
	keychain   *fakeKeychain
	port, hash string
	// opened is told when the browser is, and has the address.
	opened chan string
	// What the server answers to the right code and secret, in turn.
	answers []string
	replies []map[string]any
	// An older server, which knows nothing of ports.
	old bool
}

func (a *aRound) OpenURL(address string) error { a.opened <- address; return nil }

func newRound(t *testing.T, answers ...string) *aRound {
	t.Helper()
	a := &aRound{
		aBaraza: newBaraza(t), t: t, opened: make(chan string, 1), answers: answers,
		keychain: &fakeKeychain{held: map[string]credentials.Credential{}},
	}
	a.instead = a.serve
	a.service = start(t, filepath.Join(t.TempDir(), "servers.json"), a.keychain)
	mustUse(t, a.service, a.URL)
	UseOpener(a.service, a)
	return a
}

func (a *aRound) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/auth/oauth/github/start":
		a.port, a.hash = r.URL.Query().Get("port"), r.URL.Query().Get("challenge")
		_ = json.NewEncoder(w).Encode(map[string]any{"url": "https://provider.test/authorize?state=x", "app": !a.old})
	case "/api/auth/oauth/finish":
		var request map[string]any
		_ = json.NewDecoder(r.Body).Decode(&request)
		verifier, _ := request["verifier"].(string)
		if request["handle"] != aCode("right") || aCode(verifier) != a.hash {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":"sign_in_unknown","message":"this sign-in has expired"}`)
			return
		}
		delete(request, "handle")
		delete(request, "verifier")
		a.replies = append(a.replies, request)
		answer := a.answers[0]
		a.answers = a.answers[1:]
		if strings.Contains(answer, "refused") {
			w.WriteHeader(http.StatusUnauthorized)
		}
		_, _ = io.WriteString(w, answer)
	}
}

// browse asks at the port as a browser does, and says what it is shown.
func (a *aRound) browse(query string) (int, string) {
	a.t.Helper()
	a.mu.Lock()
	address := "http://127.0.0.1:" + a.port + "/" + query
	a.mu.Unlock()
	request, err := http.NewRequestWithContext(a.t.Context(), http.MethodGet, address, http.NoBody)
	if err != nil {
		a.t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	page, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(page)
}

type ended struct {
	response Response
	err      error
}

func (a *aRound) begin(ctx context.Context) chan ended {
	over := make(chan ended, 1)
	go func() {
		response, err := a.service.SignInThrough(ctx, "github", "/rooms")
		over <- ended{response, err}
	}()
	return over
}

func (a *aRound) waitUntilOpened() string {
	a.t.Helper()
	select {
	case address := <-a.opened:
		return address
	case <-time.After(5 * time.Second):
		a.t.Fatal("the browser was not opened")
		return ""
	}
}

func waitFor(t *testing.T, over chan ended) Response {
	t.Helper()
	select {
	case end := <-over:
		if end.err != nil {
			t.Fatal(end.err)
		}
		return end.response
	case <-time.After(10 * time.Second):
		t.Fatal("it is still waiting")
		return Response{}
	}
}

func (a *aRound) isClosed() {
	a.t.Helper()
	connection, err := (&net.Dialer{}).DialContext(a.t.Context(), "tcp4", "127.0.0.1:"+a.port)
	if err == nil {
		_ = connection.Close()
		a.t.Error("the port is still open")
	}
}

const aSession = `{"status":"signed-in","token":"provider's","user":{"address":"asha@one.test"},"expiresAt":"2999-01-01T00:00:00Z"}`

func TestSigningInThroughAProvider(t *testing.T) {
	a := newRound(t, aSession)
	a.service.KeepSignedIn(true)

	var written bytes.Buffer
	before, output := slog.Default(), log.Writer()
	slog.SetDefault(slog.New(slog.NewTextHandler(&written, &slog.HandlerOptions{Level: slog.LevelDebug})))
	log.SetOutput(&written)
	t.Cleanup(func() { slog.SetDefault(before); log.SetOutput(output) })

	over := a.begin(t.Context())
	if address := a.waitUntilOpened(); address != "https://provider.test/authorize?state=x" {
		t.Errorf("the browser was sent to %q", address)
	}
	status, page := a.browse("?code=" + aCode("right"))
	if status != http.StatusOK || !strings.Contains(page, "You can go back to Baraza.") ||
		!strings.Contains(page, "Unaweza kurudi kwenye Baraza.") || strings.Contains(page, aCode("right")) {
		t.Errorf("the browser is shown %d %s", status, page)
	}

	response := waitFor(t, over)
	if response.word("status") != "signed-in" || strings.Contains(string(response.Body), "provider's") {
		t.Errorf("the window is told %s", response.Body)
	}
	a.isClosed()
	a.service.SignedInAs("asha@one.test", "")
	done(t, a.service)
	holdsFor(t, a.keychain, a.URL, "asha", "provider's")
	if written.Len() != 0 {
		t.Errorf("it wrote %s", &written)
	}
}

func TestTheWaitingGoesOnUntilTheRightCode(t *testing.T) {
	a := newRound(t, aSession)
	over := a.begin(t.Context())
	a.waitUntilOpened()

	for _, query := range []string{"", "favicon.ico", "?code=", "?code=short", "?error=x", "?code=" + aCode("wrong"),
		"elsewhere?code=" + aCode("right")} {
		status, page := a.browse(query)
		if status != http.StatusNotFound || !strings.Contains(page, "There is nothing here.") ||
			!strings.Contains(page, "Hakuna kitu hapa.") {
			t.Errorf("%q is answered with %d %s", query, status, page)
		}
	}
	// By a name that only leads to this machine.
	request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://127.0.0.1:"+a.port+"/?code="+aCode("right"), http.NoBody)
	request.Host = "elsewhere.test:" + a.port
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Errorf("another name is answered with %d", response.StatusCode)
	}

	select {
	case end := <-over:
		t.Fatalf("the waiting ended with %s (%v)", end.response.Body, end.err)
	default:
	}
	a.browse("?code=" + aCode("right"))
	if status := waitFor(t, over).word("status"); status != "signed-in" {
		t.Errorf("the right code gave %q", status)
	}
}

func TestAQuestionIsAnsweredFromTheWindow(t *testing.T) {
	a := newRound(t, `{"status":"link-offered"}`, `{"code":"refused","message":"the password is incorrect"}`,
		`{"status":"new-account"}`, aSession)
	over := a.begin(t.Context())
	a.waitUntilOpened()
	a.browse("?code=" + aCode("right"))
	if status := waitFor(t, over).word("status"); status != "link-offered" {
		t.Fatalf("it is asked %q", status)
	}
	a.isClosed()

	yes, no := true, false
	for _, step := range []struct {
		reply ProviderReply
		want  string
	}{
		{ProviderReply{Accept: &yes, Password: "a guess"}, ""},
		{ProviderReply{Accept: &no}, "new-account"},
		{ProviderReply{Username: "asha"}, "signed-in"},
		// Over by now.
		{ProviderReply{Username: "asha"}, "expired"},
	} {
		response, err := a.service.AnswerProvider(t.Context(), step.reply)
		if err != nil || response.word("status") != step.want {
			t.Errorf("%+v is answered with %s (%v), want %q", step.reply, response.Body, err, step.want)
		}
	}
	if len(a.replies) != 4 || a.replies[1]["password"] != "a guess" || a.replies[2]["accept"] != false ||
		a.replies[3]["username"] != "asha" {
		t.Errorf("the server was told %v", a.replies)
	}
}

func TestTheWaitingEnds(t *testing.T) {
	t.Run("when it is cancelled", func(t *testing.T) {
		a := newRound(t)
		over := a.begin(t.Context())
		a.waitUntilOpened()
		a.service.CancelProvider()
		if status := waitFor(t, over).word("status"); status != providerCancelled {
			t.Errorf("it ended with %q", status)
		}
		a.isClosed()
	})
	t.Run("when another is begun", func(t *testing.T) {
		a := newRound(t, aSession)
		first := a.begin(t.Context())
		a.waitUntilOpened()
		second := a.begin(t.Context())
		a.waitUntilOpened()
		if status := waitFor(t, first).word("status"); status != providerCancelled {
			t.Errorf("the first ended with %q", status)
		}
		a.browse("?code=" + aCode("right"))
		if status := waitFor(t, second).word("status"); status != "signed-in" {
			t.Errorf("the second ended with %q", status)
		}
	})
	t.Run("when the server asks to wait", func(t *testing.T) {
		a := newRound(t)
		over := a.begin(t.Context())
		a.waitUntilOpened()
		a.change(func() {
			a.instead = func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"message":"try again later"}`)
			}
		})
		if status, page := a.browse("?code=" + aCode("right")); status != http.StatusOK || !strings.Contains(page, "go back to Baraza") {
			t.Errorf("the browser is shown %d %s", status, page)
		}
		if response := waitFor(t, over); response.Status != http.StatusTooManyRequests || response.word("message") != "try again later" {
			t.Errorf("the window is told %d %s", response.Status, response.Body)
		}
		a.isClosed()
	})
	t.Run("when the time is up", func(t *testing.T) {
		a := newRound(t)
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		if status := waitFor(t, a.begin(ctx)).word("status"); status != providerExpired {
			t.Errorf("it ended with %q", status)
		}
		a.isClosed()
	})
	t.Run("when another server is chosen", func(t *testing.T) {
		a := newRound(t, aSession)
		over := a.begin(t.Context())
		a.waitUntilOpened()
		mustUse(t, a.service, newBaraza(t).URL)
		a.browse("?code=" + aCode("right"))
		if status := waitFor(t, over).word("status"); status != providerCancelled || len(a.replies) != 0 {
			t.Errorf("it ended with %q, and the server was told %v", status, a.replies)
		}
	})
}

func TestAServerThatCannotAnswerAtAPortIsSaidToBeTooOld(t *testing.T) {
	a := newRound(t)
	a.old = true
	if status := waitFor(t, a.begin(t.Context())).word("status"); status != providerTooOld {
		t.Errorf("it ended with %q", status)
	}
	if len(a.opened) != 0 {
		t.Error("the browser was opened")
	}
	a.isClosed()
}

func TestARefusalToBeginIsPassedOn(t *testing.T) {
	a := newRound(t)
	a.change(func() {
		a.instead = func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"message":"try again later"}`)
		}
	})
	if response := waitFor(t, a.begin(t.Context())); response.OK || response.Status != http.StatusTooManyRequests {
		t.Errorf("it ended with %d %s", response.Status, response.Body)
	}
}
