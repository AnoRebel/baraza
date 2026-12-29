package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/cache"
)

func trySignIn(t *testing.T, handler http.Handler, username, password string) int {
	t.Helper()
	return call(t, handler, http.MethodPost, "/api/auth/signin",
		map[string]any{"username": username, "password": password}, "").Code
}

// Everybody at a meeting shares an address, and signs in once they have signed
// up. Only what fails counts towards the limit for it.
func TestARoomFullOfPeopleSignsInFromOneAddress(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	issued := issueServerInvitation(t, handler, owner, nil)
	for person := range 40 {
		name := fmt.Sprintf("mgeni%d", person)
		if code := signUp(t, handler, name, issued.Token); code != http.StatusCreated {
			t.Fatalf("person %d signing up was answered %d", person+1, code)
		}
		if code := trySignIn(t, handler, name, testPassword); code != http.StatusOK {
			t.Fatalf("person %d signing in was answered %d", person+1, code)
		}
	}
}

// Wrong passwords for many accounts add up at their address, and signing in to
// an account of one's own between them takes nothing off.
func TestWrongPasswordsAddUpAtAnAddress(t *testing.T) {
	handler := newTestAPI(t)
	completeSetup(t, handler)
	registerAndSignIn(t, handler, "amina")
	for guess := range 30 {
		if code := trySignIn(t, handler, fmt.Sprintf("mtu%d", guess), "wrong password"); code != http.StatusUnauthorized {
			t.Fatalf("guess %d was answered %d", guess+1, code)
		}
		if guess < 29 {
			if code := trySignIn(t, handler, "amina", testPassword); code != http.StatusOK {
				t.Fatalf("the right password after %d guesses was answered %d", guess+1, code)
			}
		}
	}
	for name, password := range map[string]string{"mwingine": "wrong password", "amina": testPassword} {
		if code := trySignIn(t, handler, name, password); code != http.StatusTooManyRequests {
			t.Errorf("%s after thirty guesses was answered %d", name, code)
		}
	}
}

func TestWrongPasswordsSentAtOnceAreAllCounted(t *testing.T) {
	handler := newTestAPI(t)
	completeSetup(t, handler)
	registerAndSignIn(t, handler, "amina")
	people := make([]string, 60)
	for person := range people {
		people[person] = fmt.Sprintf("mtu%d", person)
	}
	answers := atOnce(people, func(name string) int { return trySignIn(t, handler, name, "wrong password") })
	if answers[http.StatusUnauthorized] != 30 || answers[http.StatusTooManyRequests] != 30 {
		t.Errorf("sixty at once were answered %v", answers)
	}
	if code := trySignIn(t, handler, "amina", testPassword); code != http.StatusTooManyRequests {
		t.Errorf("the next was answered %d", code)
	}
}

// The right password among many tried at the same moment is refused as the rest
// are once they have used up the limit.
func TestARightPasswordAmongManyIsRefusedAtTheLimit(t *testing.T) {
	handler, meanwhile := newTestAPIGuessedAt(t)
	completeSetup(t, handler)
	registerAndSignIn(t, handler, "amina")
	meanwhile.limit = "signin:address:"
	if code := trySignIn(t, handler, "amina", testPassword); code != http.StatusTooManyRequests {
		t.Errorf("answered %d", code)
	}
}

// A right password that a second factor is still owed for has not signed anybody
// in, and each gives somebody more codes to try. Those are counted.
func TestAPasswordAwaitingItsSecondFactorIsCounted(t *testing.T) {
	handler := newTestAPI(t)
	completeSetup(t, handler)
	enrolSecondFactor(t, handler, secondFactorAccount(t, handler, "amina"))
	for try := range 30 {
		if code := trySignIn(t, handler, "amina", testPassword); code != http.StatusOK {
			t.Fatalf("try %d was answered %d", try+1, code)
		}
	}
	if code := trySignIn(t, handler, "amina", testPassword); code != http.StatusTooManyRequests {
		t.Errorf("one more was answered %d", code)
	}
}

// newTestAPIWithLimits builds a server and hands back its limiter, to use up a
// limit without the hundreds of requests that would take.
func newTestAPIWithLimits(t *testing.T) (http.Handler, cache.Rates) {
	t.Helper()
	var limits cache.Rates
	limiterForTest = func(rates cache.Rates) cache.Rates { limits = rates; return rates }
	t.Cleanup(func() { limiterForTest = nil })
	return newTestAPI(t), limits
}

func useUp(t *testing.T, limits cache.Rates, key string, attempts int, limit cache.RateLimit) {
	t.Helper()
	for range attempts {
		if _, err := limits.Allow(t.Context(), key, limit); err != nil {
			t.Fatal(err)
		}
	}
}

// Three hundred an address may send in 15 minutes, right or wrong, given up or
// not, together or one after the other. They are counted before the password is
// checked, and the limit ends with the 15 minutes.
func TestAnAddressSignsInThreeHundredTimes(t *testing.T) {
	limit := cache.RateLimit{Attempts: 300, Window: 15 * time.Minute}
	start := func(t *testing.T, used int) http.Handler {
		handler, limits := newTestAPIWithLimits(t)
		completeSetup(t, handler)
		mustCall(t, handler, http.MethodPost, "/api/auth/register",
			map[string]string{"username": "amina", "password": testPassword}, "", http.StatusCreated)
		// Setting the server up signed somebody in.
		if err := limits.Reset(t.Context(), "signin:any:192.0.2.1"); err != nil {
			t.Fatal(err)
		}
		useUp(t, limits, "signin:any:192.0.2.1", used, limit)
		return handler
	}
	t.Run("right ones", func(t *testing.T) {
		handler := start(t, 299)
		if code := trySignIn(t, handler, "amina", testPassword); code != http.StatusOK {
			t.Errorf("the last one was answered %d", code)
		}
		refused := call(t, handler, http.MethodPost, "/api/auth/signin",
			map[string]any{"username": "amina", "password": testPassword}, "")
		wait, _ := strconv.Atoi(refused.Header().Get("Retry-After"))
		if refused.Code != http.StatusTooManyRequests || wait < 1 || wait > 900 {
			t.Errorf("one more was answered %d, to come back in %d", refused.Code, wait)
		}
	})
	t.Run("many at once", func(t *testing.T) {
		handler := start(t, 290)
		people := make([]string, 40)
		for person := range people {
			people[person] = fmt.Sprintf("mtu%d", person)
		}
		answers := atOnce(people, func(name string) int { return trySignIn(t, handler, name, "wrong password") })
		if answers[http.StatusUnauthorized] != 10 || answers[http.StatusTooManyRequests] != 30 {
			t.Errorf("forty at once were answered %v", answers)
		}
	})
	t.Run("given up", func(t *testing.T) {
		handler := start(t, 299)
		gone, leave := context.WithCancel(t.Context())
		leave()
		handler.ServeHTTP(httptest.NewRecorder(), signInRequestIn(gone, "amina", testPassword))
		if code := trySignIn(t, handler, "amina", testPassword); code != http.StatusTooManyRequests {
			t.Errorf("one more was answered %d", code)
		}
	})
}

func signInRequestIn(ctx context.Context, username, password string) *http.Request {
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/auth/signin",
		strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)))
	request.Header.Set("Content-Type", "application/json")
	return request
}

// givesUp is a limiter like the shared one, which does nothing for a request
// nobody waits for, under which one is given up as its wrong password is counted.
type givesUp struct {
	cache.Rates
	leave context.CancelFunc
}

func (g *givesUp) Allow(ctx context.Context, key string, limit cache.RateLimit) (cache.Decision, error) {
	if g.leave != nil && strings.HasPrefix(key, "signin:address:") {
		g.leave()
	}
	if ctx.Err() != nil {
		return cache.Decision{}, ctx.Err()
	}
	return g.Rates.Allow(ctx, key, limit)
}

func TestAWrongPasswordIsCountedThoughNobodyWaits(t *testing.T) {
	limits := &givesUp{}
	limiterForTest = func(rates cache.Rates) cache.Rates { limits.Rates = rates; return limits }
	t.Cleanup(func() { limiterForTest = nil })
	handler := newTestAPI(t)
	completeSetup(t, handler)
	for guess := range 30 {
		request, leave := context.WithCancel(t.Context())
		limits.leave = leave
		handler.ServeHTTP(httptest.NewRecorder(), signInRequestIn(request, fmt.Sprintf("mtu%d", guess), "wrong password"))
		leave()
	}
	limits.leave = nil
	if code := trySignIn(t, handler, "mwingine", "wrong password"); code != http.StatusTooManyRequests {
		t.Errorf("one more was answered %d", code)
	}
}

// An account has eight tries, by whichever of its names. A name nobody has gets
// the same eight.
func TestAnAccountHasOneCountForItsNames(t *testing.T) {
	handler := newTestAPI(t)
	completeSetup(t, handler)
	mustCall(t, handler, http.MethodPost, "/api/auth/register", map[string]string{
		"username": "amina", "email": "amina@example.test", "password": testPassword,
	}, "", http.StatusCreated)
	for who, names := range map[string][]string{
		"an account": {"amina", "Amina@Example.test"}, "nobody": {"hayupo", " HAYUPO"},
	} {
		for try := range 8 {
			if code := trySignIn(t, handler, names[try%2], "wrong password"); code != http.StatusUnauthorized {
				t.Errorf("%s: try %d was answered %d", who, try+1, code)
			}
		}
		for _, name := range names {
			if code := trySignIn(t, handler, name, testPassword); code != http.StatusTooManyRequests {
				t.Errorf("%s: one more as %q was answered %d", who, name, code)
			}
		}
	}
}

// countsWrong counts the wrong passwords that were worked out: each is counted
// at its address once it has been.
type countsWrong struct {
	cache.Rates
	wrong atomic.Int64
}

func (c *countsWrong) Allow(ctx context.Context, key string, limit cache.RateLimit) (cache.Decision, error) {
	if strings.HasPrefix(key, "signin:address:") {
		c.wrong.Add(1)
	}
	return c.Rates.Allow(ctx, key, limit)
}

// Of many sent at once, those still waiting when the address has used up its
// thirty are refused without their passwords being worked out.
func TestPasswordsStillWaitingAreNotWorkedOut(t *testing.T) {
	counts := &countsWrong{}
	limiterForTest = func(rates cache.Rates) cache.Rates { counts.Rates = rates; return counts }
	t.Cleanup(func() { limiterForTest = nil })
	handler := newTestAPI(t)
	completeSetup(t, handler)
	people := make([]string, 299)
	for person := range people {
		people[person] = fmt.Sprintf("mtu%d", person)
	}
	answers := atOnce(people, func(name string) int { return trySignIn(t, handler, name, "wrong password") })
	if answers[http.StatusUnauthorized] != 30 || answers[http.StatusTooManyRequests] != 269 {
		t.Errorf("answered %v", answers)
	}
	// Some are being worked out as the thirtieth is counted.
	if wrong := counts.wrong.Load(); wrong < 30 || wrong > 150 {
		t.Errorf("%d passwords were worked out, want little more than 30", wrong)
	}
	t.Logf("%d of %d were worked out", counts.wrong.Load(), len(people))
}

// One refused as its turn comes is told the same, whoever it was for and
// whether it was right.
func TestARefusalInTheLineSaysNothing(t *testing.T) {
	first := ""
	for name, given := range map[string][2]string{
		"right": {"amina", testPassword}, "wrong": {"amina", "wrong password"}, "nobody's": {"hayupo", "wrong password"},
	} {
		handler, meanwhile := newTestAPIGuessedAt(t)
		counts := &countsWrong{Rates: meanwhile.Rates}
		meanwhile.Rates = counts
		completeSetup(t, handler)
		registerAndSignIn(t, handler, "amina")
		meanwhile.limit = "signin:address:"
		before := counts.wrong.Load()
		recorder := call(t, handler, http.MethodPost, "/api/auth/signin",
			map[string]any{"username": given[0], "password": given[1]}, "")
		answer := fmt.Sprint(recorder.Code, recorder.Header(), recorder.Body)
		if first == "" {
			first = answer
		}
		if recorder.Code != http.StatusTooManyRequests || answer != first {
			t.Errorf("%s was answered %s, another %s", name, answer, first)
		}
		// The thirty used up meanwhile, and none for this one.
		if counted := counts.wrong.Load() - before; counted != 30 {
			t.Errorf("%s: %d were counted, want 30", name, counted)
		}
	}
}

// A passkey has the limits a password has, and shares its counts: what fails,
// and whatever is sent.
func TestPasskeysHaveTheLimitsOfPasswords(t *testing.T) {
	wrong := cache.RateLimit{Attempts: 30, Window: 15 * time.Minute, LockoutAfter: 5 * time.Minute}
	all := cache.RateLimit{Attempts: 300, Window: 15 * time.Minute}
	const begin, finish = "/api/auth/passkey/signin/begin", "/api/auth/passkey/signin/finish"
	start := func(t *testing.T) (http.Handler, cache.Rates, func() int) {
		var limits cache.Rates
		limiterForTest = func(rates cache.Rates) cache.Rates { limits = rates; return rates }
		t.Cleanup(func() { limiterForTest = nil })
		handler := withPasskeys(t)
		completeSetup(t, handler)
		token := registerAndSignIn(t, handler, "amina")
		authenticator, credential := enrolPasskey(t, handler, token, "Phone")
		handle := webauthnHandle(t, handler, token)
		return handler, limits, func() int {
			return signInWithPasskey(t, handler, authenticator, credential, handle).Code
		}
	}
	status := func(t *testing.T, handler http.Handler, path string) int {
		return call(t, handler, http.MethodPost, path, map[string]any{}, "").Code
	}

	t.Run("right ones are not counted as wrong", func(t *testing.T) {
		_, limits, signIn := start(t)
		useUp(t, limits, "signin:address:192.0.2.1", 29, wrong)
		for person := range 25 {
			if code := signIn(); code != http.StatusOK {
				t.Fatalf("person %d was answered %d", person+1, code)
			}
		}
	})
	t.Run("wrong ones are", func(t *testing.T) {
		handler, limits, _ := start(t)
		useUp(t, limits, "signin:address:192.0.2.1", 29, wrong)
		if code := status(t, handler, finish); code != http.StatusUnauthorized {
			t.Errorf("the thirtieth was answered %d", code)
		}
		if code := status(t, handler, finish); code != http.StatusTooManyRequests {
			t.Errorf("one more was answered %d", code)
		}
		if code := status(t, handler, begin); code != http.StatusTooManyRequests {
			t.Errorf("beginning after it was answered %d", code)
		}
		if code := trySignIn(t, handler, "amina", testPassword); code != http.StatusTooManyRequests {
			t.Errorf("a password after it was answered %d", code)
		}
	})
	t.Run("all of them have an end", func(t *testing.T) {
		handler, limits, _ := start(t)
		used, err := limits.Check(t.Context(), "signin:any:192.0.2.1", all)
		if err != nil {
			t.Fatal(err)
		}
		useUp(t, limits, "signin:any:192.0.2.1", used.Remaining-1, all)
		if code := status(t, handler, begin); code != http.StatusOK {
			t.Errorf("the last one was answered %d", code)
		}
		if code := status(t, handler, begin); code != http.StatusTooManyRequests {
			t.Errorf("one more was answered %d", code)
		}
	})
}
