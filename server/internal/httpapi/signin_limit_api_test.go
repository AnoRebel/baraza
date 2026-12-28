package httpapi_test

import (
	"fmt"
	"net/http"
	"testing"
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
