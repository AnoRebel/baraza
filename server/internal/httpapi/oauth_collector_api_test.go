package httpapi_test

import (
	"crypto/sha256"
	"encoding/base64"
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

	"github.com/AnoRebel/baraza/server/internal/audit"
	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/cache"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/httpapi"
	"github.com/AnoRebel/baraza/server/internal/identity"
	"github.com/AnoRebel/baraza/server/internal/oauth"
	"github.com/AnoRebel/baraza/server/internal/settings"
)

/*
A sign-in through a provider belongs to whoever began it.

Each rule is here twice: who may, and who may not. The browser and the installed
application keep what they finish with in different places, so each has its own.
*/

// application is an installed application: it has no cookies, keeps a secret and
// listens at a port.
type application struct {
	handler  http.Handler
	verifier string
	port     int
	// token is its session, once it has one.
	token string
}

func newApplication(t *testing.T, handler http.Handler) *application {
	t.Helper()
	return &application{handler: handler, verifier: "a-secret-of-this-application-" + t.Name(), port: 43117}
}

func (a *application) start(t *testing.T, next string) *httptest.ResponseRecorder {
	t.Helper()
	sum := sha256.Sum256([]byte(a.verifier))
	return call(t, a.handler, http.MethodGet, "/api/auth/oauth/testing/start?"+url.Values{
		"next": {next}, "port": {strconv.Itoa(a.port)},
		"challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
	}.Encode(), nil, a.token)
}

func (a *application) begin(t *testing.T, next string) string {
	t.Helper()
	recorder := a.start(t, next)
	if recorder.Code != http.StatusOK {
		t.Fatalf("start: status %d, body %s", recorder.Code, recorder.Body.String())
	}
	return stateSent(t, decode(t, recorder))
}

// callback plays the provider returning to the system browser, which knows
// nothing of the application, and returns the code it is sent on with.
func (a *application) callback(t *testing.T, state string) string {
	t.Helper()
	recorder := newBrowser(t, a.handler).send(t, http.MethodGet,
		"/api/auth/oauth/callback?code=granted&state="+url.QueryEscape(state), nil)
	code, found := strings.CutPrefix(recorder.Header().Get("Location"),
		"http://127.0.0.1:"+strconv.Itoa(a.port)+"/?code=")
	if recorder.Code != http.StatusFound || !found {
		t.Fatalf("callback: status %d, sent to %q", recorder.Code, recorder.Header().Get("Location"))
	}
	return code
}

func (a *application) finish(t *testing.T, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, a.handler, http.MethodPost, "/api/auth/oauth/finish", body, a.token)
}

// rowsIn is how many rows a table holds.
func rowsIn(t *testing.T, from string, args ...any) int {
	t.Helper()
	var rows int
	if err := poolForTest.QueryRow(t.Context(), "SELECT count(*) FROM "+from, args...).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

// run does something to the database that no route does in a test's time.
func run(t *testing.T, statement string, args ...any) {
	t.Helper()
	if _, err := poolForTest.Exec(t.Context(), statement, args...); err != nil {
		t.Fatal(err)
	}
}

func TestAProviderReturnsToTheBrowserThatBegan(t *testing.T) {
	provider := newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "amina"})
	handler := withProvider(t, provider)
	completeSetup(t, handler)
	mine, other := newBrowser(t, handler), newBrowser(t, handler)

	state := mine.begin(t, "")
	for name, query := range map[string]string{
		"answered": "code=granted&state=" + url.QueryEscape(state),
		"declined": "error=access_denied&state=" + url.QueryEscape(state),
	} {
		if status := other.status(t, other.returns(t, query)); status != "expired" {
			t.Errorf("another browser, %s, is told %v", name, status)
		}
	}
	// Holding the cookie of some other sign-in is not holding this one's.
	other.begin(t, "")
	if status := other.status(t, other.callback(t, state)); status != "expired" {
		t.Errorf("another browser with a sign-in of its own is told %v", status)
	}
	if provider.lastTokenForm != nil {
		t.Error("the provider was asked about a sign-in begun in another browser")
	}

	if status := mine.status(t, mine.callback(t, state)); status != "signed-in" {
		t.Errorf("the browser that began is told %v", status)
	}
}

func TestOnlyTheBrowserThatBeganCollects(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "amina"}))
	completeSetup(t, handler)
	mine, other := newBrowser(t, handler), newBrowser(t, handler)
	other.begin(t, "")

	handle := mine.throughProvider(t)
	for name, body := range map[string]map[string]any{
		"its handle":       {"handle": handle},
		"a secret made up": {"handle": handle, "verifier": handle},
		"no handle":        {},
	} {
		if recorder := other.finish(t, body); recorder.Code != http.StatusBadRequest {
			t.Errorf("another browser with %s: status %d, body %s", name, recorder.Code, recorder.Body.String())
		}
	}
	if users := rowsIn(t, "users WHERE username = 'amina'"); users != 0 {
		t.Error("an account was made for another browser")
	}
	if status := mine.status(t, handle); status != "signed-in" {
		t.Errorf("the browser that began is told %v", status)
	}
	if left := mine.jar.Cookies(&url.URL{Scheme: "http", Host: "example.com", Path: "/api/auth/oauth/finish"}); len(left) != 1 {
		t.Errorf("%d cookies are left, want the session's alone", len(left))
	}
}

func TestTheCookieOfASignIn(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one"}))
	completeSetup(t, handler)
	recorder := newBrowser(t, handler).start(t, "")

	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("starting set %d cookies", len(cookies))
	}
	cookie := cookies[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/api/auth/oauth" ||
		cookie.Domain != "" || cookie.MaxAge <= 0 || cookie.MaxAge > 30*60 || len(cookie.Value) < 43 {
		t.Errorf("the cookie is %q", cookie.Raw)
	}
	if _, present := decode(t, recorder)["state"]; present {
		t.Error("starting returns the state")
	}
	if kept := rowsIn(t, "oauth_authorizations WHERE collector_hash = sha256($1)", []byte(cookie.Value)); kept != 1 {
		t.Error("the sign-in does not keep the hash of the cookie")
	}
}

// Over HTTPS the browser itself holds the cookie to this server alone.
func TestTheCookieOfASignInOverHTTPS(t *testing.T) {
	address := canonicalAddressForTest
	secureCookiesForTest, canonicalAddressForTest = true, "https://example.com"
	defer func() { secureCookiesForTest, canonicalAddressForTest = false, address }()
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "amina"}))
	completeSetup(t, handler)
	b := newBrowser(t, handler)
	b.secure = true

	recorder := b.start(t, "")
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("starting set %d cookies", len(cookies))
	}
	cookie := cookies[0]
	if !strings.HasPrefix(cookie.Name, "__Host-baraza_signin_") || !cookie.Secure || cookie.Path != "/" || cookie.Domain != "" {
		t.Errorf("the cookie is %q", cookie.Raw)
	}

	// The same under a name that is not held to this server is not looked at.
	state := stateSent(t, decode(t, recorder))
	other := newBrowser(t, handler)
	other.secure = true
	renamed := *cookie
	renamed.Name = strings.TrimPrefix(cookie.Name, "__Host-")
	other.jar.SetCookies(&url.URL{Scheme: "https", Host: "example.com", Path: "/"}, []*http.Cookie{&renamed})
	if status := other.status(t, other.callback(t, state)); status == "signed-in" {
		t.Error("it finished with the other name")
	}
	if status := b.status(t, b.callback(t, state)); status != "signed-in" {
		t.Errorf("the browser that began is told %v", status)
	}
	if left := b.jar.Cookies(&url.URL{Scheme: "https", Host: "example.com", Path: "/"}); slices.ContainsFunc(left,
		func(kept *http.Cookie) bool { return kept.Name == cookie.Name }) {
		t.Error("the cookie is left once it is finished")
	}
}

func TestSignInsInSeveralTabsAtOnce(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "amina"}))
	completeSetup(t, handler)
	b := newBrowser(t, handler)

	first, second := b.begin(t, ""), b.begin(t, "")
	later, earlier := b.callback(t, second), b.callback(t, first)
	for name, handle := range map[string]string{"first": earlier, "second": later} {
		if status := b.status(t, handle); status != "signed-in" {
			t.Errorf("the %s tab is told %v", name, status)
		}
	}
}

func TestNobodyIsSignedInBeforeTheSignInIsCollected(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "amina"}))
	completeSetup(t, handler)
	mustFinish(t, newBrowser(t, handler))
	run(t, "DELETE FROM sessions")

	b := newBrowser(t, handler)
	b.device, b.address = "At the provider", "192.0.2.40"
	state := b.begin(t, "")
	recorder := b.send(t, http.MethodGet, "/api/auth/oauth/callback?code=granted&state="+url.QueryEscape(state), nil)
	if cookies := recorder.Result().Cookies(); len(cookies) != 0 {
		t.Errorf("returning from the provider set %v", cookies)
	}
	if sessions := rowsIn(t, "sessions"); sessions != 0 {
		t.Errorf("%d sessions before anybody collected", sessions)
	}
	if rowsIn(t, "oauth_outcomes WHERE detail::text ILIKE '%token%'") != 0 {
		t.Error("what is kept holds a token")
	}

	b.device, b.address = "Where it is collected", "192.0.2.41"
	if status := b.status(t, strings.TrimPrefix(recorder.Header().Get("Location"), "/signin#oauth=")); status != "signed-in" {
		t.Fatalf("collecting said %v", status)
	}
	if rowsIn(t, "sessions") != 1 || rowsIn(t, "sessions WHERE user_agent = $1 AND host(ip_address) = $2", b.device, b.address) != 1 {
		t.Error("the session is not recorded for whoever collected it")
	}
	if rowsIn(t, "audit_entries WHERE action = 'auth.signin.succeeded' AND user_agent = $1", b.device) != 1 {
		t.Error("the sign-in is not on record")
	}
}

// mustFinish signs somebody in through the provider, all the way.
func mustFinish(t *testing.T, b *browser) map[string]any {
	t.Helper()
	recorder := b.finish(t, map[string]any{"handle": b.throughProvider(t)})
	done := decode(t, recorder)
	if recorder.Code != http.StatusOK || done["status"] != "signed-in" {
		t.Fatalf("signing in: status %d, body %s", recorder.Code, recorder.Body.String())
	}
	return done
}

func TestAnInstalledApplicationFinishesWithItsSecret(t *testing.T) {
	provider := newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "amina"})
	handler := withProvider(t, provider)
	completeSetup(t, handler)
	app := newApplication(t, handler)

	recorder := app.start(t, "/files")
	started := decode(t, recorder)
	if started["app"] != true {
		t.Error("the application is not told that it is answered at its port")
	}
	if cookies := recorder.Result().Cookies(); len(cookies) != 0 {
		t.Errorf("an application was given %v", cookies)
	}
	code := app.callback(t, stateSent(t, started))

	for name, body := range map[string]map[string]any{
		"the code alone":         {"handle": code},
		"somebody else's secret": {"handle": code, "verifier": "another"},
		"the challenge":          {"handle": code, "verifier": challengeOf(app.verifier)},
	} {
		if refused := app.finish(t, body); refused.Code != http.StatusBadRequest ||
			!strings.Contains(refused.Body.String(), `"code":"sign_in_unknown"`) {
			t.Errorf("%s: status %d, body %s", name, refused.Code, refused.Body.String())
		}
	}
	if sessions := rowsIn(t, "sessions s JOIN users u ON u.id = s.user_id WHERE u.username = 'amina'"); sessions != 0 {
		t.Error("somebody was signed in without the secret")
	}

	done := decode(t, app.finish(t, map[string]any{"handle": code, "verifier": app.verifier}))
	token, _ := done["token"].(string)
	if done["status"] != "signed-in" || done["redirectTo"] != "/files" || token == "" {
		t.Fatalf("finishing with the secret gave %v", done)
	}
	if again := app.finish(t, map[string]any{"handle": code, "verifier": app.verifier}); again.Code != http.StatusBadRequest {
		t.Errorf("a second time: status %d", again.Code)
	}
}

func challengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func TestAnApplicationIsToldWhenThePersonDeclines(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one"}))
	completeSetup(t, handler)
	app := newApplication(t, handler)
	recorder := newBrowser(t, handler).send(t, http.MethodGet,
		"/api/auth/oauth/callback?error=access_denied&state="+url.QueryEscape(app.begin(t, "")), nil)
	code, found := strings.CutPrefix(recorder.Header().Get("Location"), "http://127.0.0.1:43117/?code=")
	if !found {
		t.Fatalf("sent to %q", recorder.Header().Get("Location"))
	}
	if status := decode(t, app.finish(t, map[string]any{"handle": code, "verifier": app.verifier}))["status"]; status != "declined" {
		t.Errorf("told %v", status)
	}
}

// What an application may choose is a port of its own, and nothing else.
func TestWhereAnApplicationMayListen(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one"}))
	completeSetup(t, handler)
	good := challengeOf("secret")
	for name, one := range map[string]struct {
		port, challenge string
		want            int
	}{
		"lowest":              {"1024", good, http.StatusOK},
		"highest":             {"65535", good, http.StatusOK},
		"the system's":        {"1023", good, http.StatusBadRequest},
		"past the last":       {"65536", good, http.StatusBadRequest},
		"below none":          {"-4000", good, http.StatusBadRequest},
		"an address":          {"4000@elsewhere.test", good, http.StatusBadRequest},
		"a path":              {"4000/there", good, http.StatusBadRequest},
		"no port":             {"", good, http.StatusBadRequest},
		"no challenge":        {"4000", "", http.StatusBadRequest},
		"a short challenge":   {"4000", good[:40], http.StatusBadRequest},
		"a challenge unfit":   {"4000", strings.Repeat("=", 43), http.StatusBadRequest},
		"a challenge too big": {"4000", good + "AAAA", http.StatusBadRequest},
	} {
		code := call(t, handler, http.MethodGet, "/api/auth/oauth/testing/start?"+
			url.Values{"port": {one.port}, "challenge": {one.challenge}}.Encode(), nil, "").Code
		if code != one.want {
			t.Errorf("%s: status %d, want %d", name, code, one.want)
		}
	}
}

// An application that cannot be answered at a port is told before it opens a
// browser.
func TestAnApplicationWithNoPortIsToldPlainly(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one"}))
	completeSetup(t, handler)
	old := newBrowser(t, handler)
	old.device = "Go-http-client/1.1"
	recorder := old.send(t, http.MethodGet, "/api/auth/oauth/testing/start", nil)
	message, _ := decode(t, recorder)["message"].(string)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(message, "install the latest one") {
		t.Errorf("status %d, body %s", recorder.Code, recorder.Body.String())
	}
	if rowsIn(t, "oauth_authorizations") != 0 {
		t.Error("a sign-in was begun for it")
	}
}

func TestASignInLastsAsLongAsItSays(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{
		"sub": "one", "email": "amina@example.test", "email_verified": true,
	}))
	completeSetup(t, handler)
	register(t, handler, "amina", "amina@example.test")
	b := newBrowser(t, handler)
	past := "SET created_at = now() - interval '1 hour', expires_at = now() - interval '1 second'"

	state := b.begin(t, "")
	run(t, "UPDATE oauth_authorizations "+past)
	if status := b.status(t, b.callback(t, state)); status != "expired" {
		t.Errorf("returning too late is told %v", status)
	}

	handle := b.throughProvider(t)
	run(t, "UPDATE oauth_outcomes "+past)
	if recorder := b.finish(t, map[string]any{"handle": handle}); recorder.Code != http.StatusBadRequest {
		t.Errorf("collecting too late: status %d", recorder.Code)
	}

	// A question is given longer, once, and a wrong answer gives no more.
	handle = b.throughProvider(t)
	if status := b.status(t, handle); status != "link-offered" {
		t.Fatalf("asked %v", status)
	}
	left := func() time.Duration {
		var until time.Time
		if err := poolForTest.QueryRow(t.Context(), "SELECT max(expires_at) FROM oauth_outcomes").Scan(&until); err != nil {
			t.Fatal(err)
		}
		return time.Until(until)
	}
	if given := left(); given < 9*time.Minute || given > 10*time.Minute {
		t.Errorf("there are %v to answer", given)
	}
	run(t, "UPDATE oauth_outcomes SET expires_at = now() + interval '1 minute'")
	b.finish(t, map[string]any{"handle": handle, "accept": true, "password": "wrong password"})
	if b.status(t, handle) != "link-offered" || left() > time.Minute {
		t.Errorf("after a wrong answer there are %v", left())
	}
}

func TestAnAccountSuspendedMeanwhileIsNotSignedIn(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "amina"}))
	completeSetup(t, handler)
	mustFinish(t, newBrowser(t, handler))
	run(t, "DELETE FROM sessions")

	b := newBrowser(t, handler)
	handle := b.throughProvider(t)
	run(t, "UPDATE users SET suspended_at = now() WHERE username = 'amina'")
	if status := b.status(t, handle); status != "failed" {
		t.Errorf("a suspended account is told %v", status)
	}
	if rowsIn(t, "sessions") != 0 {
		t.Error("a suspended account was given a session")
	}
	if rowsIn(t, "audit_entries WHERE action = 'auth.signin.failed' AND actor_label = 'amina'") != 1 {
		t.Error("the refusal is not on record")
	}

	// Gone altogether, there is nobody to sign in, and nothing that says so.
	handle = b.throughProvider(t)
	run(t, "DELETE FROM users WHERE username = 'amina'")
	if status := b.status(t, handle); status != "signed-in" {
		t.Errorf("with the account gone it is %v, want a new one", status)
	}
}

func TestAddingAProviderToAnAccount(t *testing.T) {
	attached := func(t *testing.T, username string) int {
		t.Helper()
		return rowsIn(t, "credentials c JOIN users u ON u.id = c.user_id WHERE c.kind = 'oauth2' AND u.username = $1", username)
	}
	begun := func(t *testing.T) (http.Handler, *browser, string) {
		t.Helper()
		handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "somebody"}))
		completeSetup(t, handler)
		register(t, handler, "amina", "")
		register(t, handler, "juma", "")
		b := newBrowser(t, handler)
		b.signIn(t, "amina")
		handle := b.throughProvider(t)
		if attached(t, "amina") != 0 {
			t.Fatal("attached before it was collected")
		}
		return handler, b, handle
	}

	t.Run("by the account that began", func(t *testing.T) {
		_, b, handle := begun(t)
		if status := b.status(t, handle); status != "linked" || attached(t, "amina") != 1 {
			t.Errorf("told %v, with %d attached", status, attached(t, "amina"))
		}
	})
	t.Run("with another account signed in there by then", func(t *testing.T) {
		_, b, handle := begun(t)
		b.signIn(t, "juma")
		if status := b.status(t, handle); status != "expired" {
			t.Errorf("told %v", status)
		}
		if rowsIn(t, "credentials WHERE kind = 'oauth2'") != 0 {
			t.Error("attached to somebody")
		}
	})
	t.Run("with nobody signed in there by then", func(t *testing.T) {
		_, b, handle := begun(t)
		b.send(t, http.MethodPost, "/api/auth/signout", nil)
		if status := b.status(t, handle); status != "expired" || rowsIn(t, "credentials WHERE kind = 'oauth2'") != 0 {
			t.Errorf("told %v", status)
		}
	})
	t.Run("one that is somebody else's", func(t *testing.T) {
		handler, b, handle := begun(t)
		if status := b.status(t, handle); status != "linked" {
			t.Fatalf("told %v", status)
		}
		other := newBrowser(t, handler)
		other.signIn(t, "juma")
		if status := other.status(t, other.throughProvider(t)); status != "already-attached" || attached(t, "juma") != 0 {
			t.Errorf("told %v", status)
		}
	})
	t.Run("in an installed application", func(t *testing.T) {
		handler, _, _ := begun(t)
		app := newApplication(t, handler)
		app.token = signInAs(t, handler, "amina")
		code := app.callback(t, app.begin(t, ""))
		app.token = signInAs(t, handler, "juma")
		if status := decode(t, app.finish(t, map[string]any{"handle": code, "verifier": app.verifier}))["status"]; status != "expired" {
			t.Errorf("another account there is told %v", status)
		}
		app.token = signInAs(t, handler, "amina")
		code = app.callback(t, app.begin(t, ""))
		if status := decode(t, app.finish(t, map[string]any{"handle": code, "verifier": app.verifier}))["status"]; status != "linked" {
			t.Errorf("the account that began is told %v", status)
		}
	})
	t.Run("with a token", func(t *testing.T) {
		handler, _, _ := begun(t)
		issued := decode(t, mustCall(t, handler, http.MethodPost, "/api/me/tokens",
			map[string]any{"label": "a program", "scope": []string{"channel.read"}}, signInAs(t, handler, "amina"), http.StatusCreated))
		app := newApplication(t, handler)
		app.token, _ = issued["token"].(string)
		if code := app.start(t, "").Code; code != http.StatusForbidden {
			t.Errorf("starting: status %d", code)
		}
	})
}

// signInAs signs in with a password and returns the session's token.
func signInAs(t *testing.T, handler http.Handler, username string) string {
	t.Helper()
	token, _ := decode(t, mustCall(t, handler, http.MethodPost, "/api/auth/signin",
		map[string]any{"username": username, "password": testPassword}, "", http.StatusOK))["token"].(string)
	return token
}

func TestAQuestionIsAnsweredByWhoeverBegan(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{
		"sub": "one", "email": "amina@example.test", "email_verified": true, "preferred_username": "amina",
	}))
	completeSetup(t, handler)
	register(t, handler, "amina", "amina@example.test")
	b, other := newBrowser(t, handler), newBrowser(t, handler)
	other.begin(t, "")

	handle := b.throughProvider(t)
	if status := b.status(t, handle); status != "link-offered" {
		t.Fatalf("asked %v", status)
	}
	right := map[string]any{"handle": handle, "accept": true, "password": testPassword}
	if recorder := other.finish(t, right); recorder.Code != http.StatusBadRequest {
		t.Errorf("another browser answering: status %d, body %s", recorder.Code, recorder.Body.String())
	}
	for range 2 {
		wrong := map[string]any{"handle": handle, "accept": true, "password": "wrong password"}
		if recorder := b.finish(t, wrong); recorder.Code != http.StatusUnauthorized {
			t.Errorf("a wrong password: status %d", recorder.Code)
		}
		if recorder := other.finish(t, right); recorder.Code != http.StatusBadRequest {
			t.Errorf("another browser after a wrong password: status %d", recorder.Code)
		}
	}
	done := decode(t, b.finish(t, right))
	if user, _ := done["user"].(map[string]any); done["status"] != "linked" || user["username"] != "amina" {
		t.Errorf("the right password gave %v", done)
	}
	if sessions := rowsIn(t, "sessions s JOIN users u ON u.id = s.user_id WHERE u.username = 'amina'"); sessions != 1 {
		t.Errorf("%d sessions, want the one that was collected", sessions)
	}
}

// Somebody who wants an account of their own says so, and then names it. The
// address stays with the account that has it.
func TestASeparateAccountIsNamed(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{
		"sub": "one", "email": "amina@example.test", "email_verified": true, "preferred_username": "amina",
	}))
	completeSetup(t, handler)
	register(t, handler, "amina", "amina@example.test")
	b := newBrowser(t, handler)
	handle := b.throughProvider(t)

	if status := decode(t, b.finish(t, map[string]any{"handle": handle, "accept": false}))["status"]; status != "new-account" {
		t.Fatalf("a taken name is answered with %v, want to be asked for one", status)
	}
	if recorder := b.finish(t, map[string]any{"handle": handle, "username": "amina"}); recorder.Code != http.StatusConflict {
		t.Errorf("a taken name: status %d", recorder.Code)
	}
	done := decode(t, b.finish(t, map[string]any{"handle": handle, "username": "amina-wa-pili"}))
	if user, _ := done["user"].(map[string]any); done["status"] != "signed-in" || user["username"] != "amina-wa-pili" {
		t.Fatalf("a free name gave %v", done)
	}
	if rowsIn(t, "users WHERE username = 'amina-wa-pili' AND email IS NULL") != 1 {
		t.Error("the new account took the address")
	}
	if status := b.status(t, b.throughProvider(t)); status != "linked" && status != "signed-in" {
		t.Errorf("the next time is %v", status)
	}
}

// The password asked for when connecting is the one that signs in, and counts
// with it.
func TestConnectingCountsAsSigningIn(t *testing.T) {
	begun := func(t *testing.T) (http.Handler, func(password string) int) {
		handler := withProvider(t, newFakeProvider(t, map[string]any{
			"sub": "one", "email": "amina@example.test", "email_verified": true,
		}))
		completeSetup(t, handler)
		register(t, handler, "amina", "amina@example.test")
		b := newBrowser(t, handler)
		handle := b.throughProvider(t)
		return handler, func(password string) int {
			return b.finish(t, map[string]any{"handle": handle, "accept": true, "password": password}).Code
		}
	}
	t.Run("for the account", func(t *testing.T) {
		handler, connect := begun(t)
		for try := range 4 {
			if code := connect("wrong password"); code != http.StatusUnauthorized {
				t.Fatalf("try %d: status %d", try+1, code)
			}
			if code := trySignIn(t, handler, "amina", "wrong password"); code != http.StatusUnauthorized {
				t.Fatalf("signing in, try %d: status %d", try+1, code)
			}
		}
		if code := connect(testPassword); code != http.StatusTooManyRequests {
			t.Errorf("connecting after eight: status %d", code)
		}
		if code := trySignIn(t, handler, "amina", testPassword); code != http.StatusTooManyRequests {
			t.Errorf("signing in after eight: status %d", code)
		}
		if failed := rowsIn(t, "audit_entries WHERE action = 'auth.signin.failed' AND actor_label = 'amina'"); failed != 8 {
			t.Errorf("%d failures are on record, want 8", failed)
		}
	})
	t.Run("for the address", func(t *testing.T) {
		handler, connect := begun(t)
		for guess := range 30 {
			trySignIn(t, handler, "mtu"+strconv.Itoa(guess), "wrong password")
		}
		if code := connect(testPassword); code != http.StatusTooManyRequests {
			t.Errorf("connecting after thirty from here: status %d", code)
		}
	})
}

// The cookie is given at the address the provider returns to, whatever address
// somebody came by.
func TestSigningInByAnotherAddressBeginsAtTheServersOwn(t *testing.T) {
	previous := canonicalAddressForTest
	canonicalAddressForTest = "https://chat.example.test"
	t.Cleanup(func() { canonicalAddressForTest = previous })
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "amina"}))
	completeSetup(t, handler)
	at := func(b *browser, host, path string) *httptest.ResponseRecorder {
		return b.send(t, http.MethodGet, "http://"+host+path, nil)
	}
	b := newBrowser(t, handler)

	started := at(b, "192.0.2.7:8080", "/api/auth/oauth/testing/start?next=/files")
	first, _ := decode(t, started)["url"].(string)
	if first != "https://chat.example.test/api/auth/oauth/testing/begin?next=%2Ffiles" || len(started.Result().Cookies()) != 0 {
		t.Fatalf("sent to %q with %v", first, started.Result().Cookies())
	}
	page := at(b, "chat.example.test", strings.TrimPrefix(first, "https://chat.example.test"))
	state := stateSent(t, map[string]any{"url": page.Header().Get("Location")})
	if page.Code != http.StatusFound || len(page.Result().Cookies()) != 1 {
		t.Fatalf("status %d, cookies %v", page.Code, page.Result().Cookies())
	}
	back := at(b, "chat.example.test", "/api/auth/oauth/callback?code=granted&state="+url.QueryEscape(state))
	handle := strings.TrimPrefix(back.Header().Get("Location"), "/signin#oauth=")
	done := decode(t, b.send(t, http.MethodPost, "http://chat.example.test/api/auth/oauth/finish", map[string]any{"handle": handle}))
	if done["status"] != "signed-in" || done["redirectTo"] != "/files" {
		t.Errorf("finishing gave %v", done)
	}

	// At the server's own address nobody is sent round, whatever the port; nor
	// is somebody signed in there already, who has nothing to begin.
	direct, _ := decode(t, at(newBrowser(t, handler), "CHAT.example.test:443", "/api/auth/oauth/testing/start"))["url"].(string)
	if !strings.Contains(direct, "/authorize?") {
		t.Errorf("at the server's own address sent to %q", direct)
	}
	if again := at(b, "chat.example.test", "/api/auth/oauth/testing/begin?next=/files"); again.Header().Get("Location") != "/files" {
		t.Errorf("somebody signed in is sent to %q", again.Header().Get("Location"))
	}
	if away := at(b, "chat.example.test", "/api/auth/oauth/testing/begin?next=//elsewhere.test"); away.Header().Get("Location") != "/" {
		t.Errorf("sent to %q", away.Header().Get("Location"))
	}
}

// Many collecting at the same moment are one sign-in.
func TestASignInIsCollectedOnceEvenAtOnce(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "amina"}))
	completeSetup(t, handler)
	app := newApplication(t, handler)
	code := app.callback(t, app.begin(t, ""))

	answers := make(chan int, 12)
	var all sync.WaitGroup
	for range cap(answers) {
		all.Go(func() {
			answers <- app.finish(t, map[string]any{"handle": code, "verifier": app.verifier}).Code
		})
	}
	all.Wait()
	close(answers)
	signedIn := 0
	for answer := range answers {
		if answer == http.StatusOK {
			signedIn++
		}
	}
	if signedIn != 1 || rowsIn(t, "sessions s JOIN users u ON u.id = s.user_id WHERE u.username = 'amina'") != 1 {
		t.Errorf("%d of them were signed in", signedIn)
	}
}

// Each step may reach a different node, which share the database and nothing
// else.
func TestASignInThroughSeveralNodes(t *testing.T) {
	provider := newFakeProvider(t, map[string]any{"sub": "one", "preferred_username": "amina"})
	here := withProvider(t, provider)
	completeSetup(t, here)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	queries := dbgen.New(poolForTest)
	memory := cache.NewMemory()
	defer func() { _ = memory.Close() }()
	there := httpapi.New(httpapi.Config{Node: "two", SessionLifetime: time.Hour}, poolForTest, httpapi.Services{
		Identity: identity.NewService(queries, quiet), Authz: authz.NewService(queries),
		Settings: settings.NewService(poolForTest, quiet),
		Audit:    audit.NewRecorder(queries, quiet), Limiter: cache.NewLimiter(memory),
		OAuth: oauth.NewService(oauthProvidersForTest, queries, oauthClientForTest, quiet),
	}, quiet).Handler()

	b := newBrowser(t, here)
	state := b.begin(t, "")
	b.handler = there
	handle := b.callback(t, state)
	if status := newBrowser(t, here).finish(t, map[string]any{"handle": handle}).Code; status != http.StatusBadRequest {
		t.Errorf("another browser at the first node: status %d", status)
	}
	b.handler = here
	if status := b.status(t, handle); status != "signed-in" {
		t.Errorf("told %v", status)
	}
}
