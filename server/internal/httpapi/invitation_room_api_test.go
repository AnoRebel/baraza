package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/cache"
)

// signUp registers somebody, with an invitation or with none, and says how it
// was answered. Everybody here shares one address.
func signUp(t *testing.T, handler http.Handler, username, invitation string) int {
	t.Helper()
	body := map[string]any{"username": username, "password": testPassword}
	if invitation != "" {
		body["invitation"] = invitation
	}
	return tryRegister(t, handler, body)
}

func accountsLike(t *testing.T, prefix string) (count int) {
	t.Helper()
	if err := poolForTest.QueryRow(t.Context(),
		"SELECT count(*) FROM users WHERE username LIKE $1 || '%'", prefix).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

/*
TestARoomFullOfPeopleSignsUpFromOneAddress: with an invitation that works, how
many come from one address is for the invitation to limit. Without one it is five
an hour as before, and neither uses up the other.
*/
func TestARoomFullOfPeopleSignsUpFromOneAddress(t *testing.T) {
	for name, secretOf := range map[string]func(issuedInvitation) string{
		"link": func(i issuedInvitation) string { return i.Token },
		"code": func(i issuedInvitation) string { return i.Code },
	} {
		t.Run(name, func(t *testing.T) {
			handler := newTestAPI(t)
			owner := completeSetup(t, handler)
			roomID := makeRoom(t, handler, owner, "wageni", "private")
			issued := issueInvitation(t, handler, owner, roomID, map[string]any{"withCode": true})
			setSetting(t, handler, owner, "registration.policy", "invitation")

			for person := range 40 {
				if code := signUp(t, handler, fmt.Sprintf("mgeni%d", person), secretOf(issued)); code != http.StatusCreated {
					t.Fatalf("person %d was answered %d", person+1, code)
				}
			}
			if counted, people := usesOf(t, issued.ID); counted != 40 || people != 40 {
				t.Errorf("%d uses by %d people", counted, people)
			}

			setSetting(t, handler, owner, "registration.policy", "open")
			for person := range 7 {
				want := http.StatusCreated
				if person >= 5 {
					want = http.StatusTooManyRequests
				}
				if code := signUp(t, handler, fmt.Sprintf("mwingine%d", person), ""); code != want {
					t.Errorf("person %d without an invitation was answered %d, want %d", person+1, code, want)
				}
			}
			if code := signUp(t, handler, "wa-mwisho", secretOf(issued)); code != http.StatusCreated {
				t.Errorf("an invited person after them was answered %d", code)
			}
		})
	}
}

// An invitation that does not work is none: five an hour, and the refusal at
// the limit is one and the same.
func TestSigningUpWithAnInvitationThatDoesNotWorkIsLimited(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, handler http.Handler, owner, roomID string) string{
		"wrong link": func(*testing.T, http.Handler, string, string) string { return "AAAA" },
		"wrong code": func(*testing.T, http.Handler, string, string) string { return "AAAAAAAAAA" },
		"used up": func(t *testing.T, handler http.Handler, owner, roomID string) string {
			issued := issueInvitation(t, handler, owner, roomID, map[string]any{"maxUses": 1})
			redeem(t, handler, registerAndSignIn(t, handler, "neema"), map[string]any{"token": issued.Token})
			return issued.Token
		},
		"expired": func(t *testing.T, handler http.Handler, owner, roomID string) string {
			issued := issueInvitation(t, handler, owner, roomID, map[string]any{"expiresInHours": 1})
			if _, err := poolForTest.Exec(t.Context(),
				"UPDATE invitations SET expires_at = now() - interval '1 minute' WHERE id = $1", issued.ID); err != nil {
				t.Fatal(err)
			}
			return issued.Token
		},
		"cancelled": func(t *testing.T, handler http.Handler, owner, roomID string) string {
			issued := issueInvitation(t, handler, owner, roomID, nil)
			mustCall(t, handler, http.MethodDelete, "/api/invitations/"+issued.ID, nil, owner, http.StatusNoContent)
			return issued.Token
		},
	} {
		t.Run(name, func(t *testing.T) {
			handler := newTestAPI(t)
			owner := completeSetup(t, handler)
			roomID := makeRoom(t, handler, owner, "wageni", "private")
			secret := spoil(t, handler, owner, roomID)
			before := map[string]int{"used up": 1}[name]
			setSetting(t, handler, owner, "registration.policy", "invitation")
			for attempt := before; attempt < 7; attempt++ {
				want := http.StatusForbidden
				if attempt >= 5 {
					want = http.StatusTooManyRequests
				}
				if code := signUp(t, handler, fmt.Sprintf("mgeni%d", attempt), secret); code != want {
					t.Errorf("attempt %d was answered %d, want %d", attempt+1, code, want)
				}
			}
		})
	}
}

// Only wrong codes count as guesses, however many that work are tried between
// them, and the sixth locks out: then the right one is refused like any other.
func TestOnlyWrongCodesCountAsGuesses(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	setSetting(t, handler, owner, "registration.policy", "invitation")
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	working := issueInvitation(t, handler, owner, roomID, map[string]any{"withCode": true})
	amina := registerInvited(t, handler, "amina", working.Token)

	try := map[string]func(code string) (answer int, retry string){
		"looking": func(code string) (int, string) {
			recorder := look(t, handler, amina, map[string]any{"code": code})
			return recorder.Code, recorder.Header().Get("Retry-After")
		},
		"signing up": func(code string) (int, string) {
			recorder := call(t, handler, http.MethodPost, "/api/auth/register", map[string]any{
				"username": "juma", "password": testPassword, "invitation": code,
			}, "")
			return recorder.Code, recorder.Header().Get("Retry-After")
		},
	}
	for guess := range 20 {
		how := "looking"
		if guess%7 == 1 {
			how = "signing up"
		}
		for range 3 {
			if code, _ := try["looking"](working.Code); code != http.StatusOK {
				t.Fatalf("a working code after %d guesses was answered %d", guess, code)
			}
		}
		if code, _ := try[how]("AAAAAAAAAA"); code != http.StatusNotFound && code != http.StatusForbidden {
			t.Errorf("guess %d, by %s, was answered %d", guess+1, how, code)
		}
	}
	for _, how := range []string{"looking", "signing up"} {
		for name, code := range map[string]string{"a wrong code": "BBBBBBBBBB", "the right code": working.Code} {
			answer, retry := try[how](code)
			seconds, _ := strconv.Atoi(retry)
			if answer != http.StatusTooManyRequests || seconds < 800 || seconds > int((15*time.Minute).Seconds()) {
				t.Errorf("%s with %s after twenty guesses was answered %d, to come back in %q", how, name, answer, retry)
			}
		}
	}
	// A link is no guess at a code.
	if code := look(t, handler, amina, map[string]any{"token": working.Token}).Code; code != http.StatusOK {
		t.Errorf("a working link was answered %d", code)
	}
}

// guessedMeanwhile is a limiter under which others at the same address use up
// what one limit leaves, just after a request has been let through by it.
type guessedMeanwhile struct {
	cache.Rates
	// limit is how the limit's keys begin, and is emptied once used up.
	limit string
}

func newTestAPIGuessedAt(t *testing.T) (http.Handler, *guessedMeanwhile) {
	t.Helper()
	meanwhile := &guessedMeanwhile{}
	limiterForTest = func(rates cache.Rates) cache.Rates {
		meanwhile.Rates = rates
		return meanwhile
	}
	t.Cleanup(func() { limiterForTest = nil })
	return newTestAPI(t), meanwhile
}

func (g *guessedMeanwhile) Check(ctx context.Context, key string, limit cache.RateLimit) (cache.Decision, error) {
	decision, err := g.Rates.Check(ctx, key, limit)
	if g.limit != "" && strings.HasPrefix(key, g.limit) {
		g.limit = ""
		for range limit.Attempts {
			if _, err := g.Allow(ctx, key, limit); err != nil {
				return decision, err
			}
		}
	}
	return decision, err
}

// Many codes sent at the same moment are no way past the limit: the right one
// among them is refused as the rest are, and lets nobody in.
func TestCodesTriedAtOnceKeepToTheLimit(t *testing.T) {
	for _, way := range []string{"look", "redeem", "register"} {
		t.Run(way, func(t *testing.T) {
			handler, meanwhile := newTestAPIGuessedAt(t)
			owner := completeSetup(t, handler)
			roomID := makeRoom(t, handler, owner, "wageni", "private")
			working := issueInvitation(t, handler, owner, roomID, map[string]any{"withCode": true})
			amina := registerAndSignIn(t, handler, "amina")

			setSetting(t, handler, owner, "registration.policy", "invitation")
			meanwhile.limit = "redeem-code:"
			var answer int
			if way == "register" {
				answer = signUp(t, handler, "juma", working.Code)
			} else {
				answer = call(t, handler, http.MethodPost, "/api/invitations/"+way,
					map[string]any{"code": working.Code}, amina).Code
			}
			if uses, people := usesOf(t, working.ID); answer != http.StatusTooManyRequests ||
				uses != 0 || people != 0 || accountsLike(t, "juma") != 0 {
				t.Errorf("answered %d, with %d uses by %d people", answer, uses, people)
			}
		})
	}
}

// Two hundred an hour is the most one address may try, whatever it holds.
func TestAnInvitationDoesNotMakeAccountsWithoutEnd(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	issued := issueServerInvitation(t, handler, owner, nil)
	for attempt := range 199 {
		// Refused for its name, which costs a test far less than an account.
		if code := signUp(t, handler, "!", issued.Token); code != http.StatusBadRequest {
			t.Fatalf("attempt %d was answered %d", attempt+1, code)
		}
	}
	if code := signUp(t, handler, "wa-mia-mbili", issued.Token); code != http.StatusCreated {
		t.Errorf("the two hundredth was answered %d", code)
	}
	if code := signUp(t, handler, "mmoja-zaidi", issued.Token); code != http.StatusTooManyRequests {
		t.Errorf("one more was answered %d", code)
	}
}

/*
TestSigningUpAtOnceKeepsToTheUses: an invitation for five lets five in when
twenty try together. Where an account needs no invitation, those who came too
late for it are people without one, of whom an address has five.
*/
func TestSigningUpAtOnceKeepsToTheUses(t *testing.T) {
	for policy, want := range map[string]struct{ accounts, refusal int }{
		"invitation": {5, http.StatusForbidden},
		"open":       {10, http.StatusTooManyRequests},
	} {
		t.Run(policy, func(t *testing.T) {
			handler := newTestAPI(t)
			owner := completeSetup(t, handler)
			roomID := makeRoom(t, handler, owner, "wageni", "private")
			issued := issueInvitation(t, handler, owner, roomID, map[string]any{"maxUses": 5})
			setSetting(t, handler, owner, "registration.policy", policy)
			people := make([]string, 20)
			for person := range people {
				people[person] = fmt.Sprintf("mgeni%d", person)
			}
			answers := atOnce(people, func(username string) int { return signUp(t, handler, username, issued.Token) })
			counted, used := usesOf(t, issued.ID)
			// Under the policy that needs one, the refusal may also be the limit's.
			refused := answers[http.StatusForbidden] + answers[http.StatusTooManyRequests]
			if answers[http.StatusCreated] != want.accounts || accountsLike(t, "mgeni") != want.accounts ||
				refused != 20-want.accounts || answers[want.refusal] == 0 || counted != 5 || used != 5 {
				t.Errorf("answers %v, %d accounts, %d uses by %d people",
					answers, accountsLike(t, "mgeni"), counted, used)
			}
		})
	}
}

// A dead link shown to a whole room does not shut out the one made after it.
func TestADeadLinkDoesNotShutOutTheNext(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	amina := registerAndSignIn(t, handler, "amina")
	for person := range 300 {
		if code := look(t, handler, amina, map[string]any{"token": "dead"}).Code; code != http.StatusNotFound {
			t.Fatalf("try %d was answered %d", person+1, code)
		}
		if person == 298 {
			next := issueInvitation(t, handler, owner, roomID, nil)
			if code := redeem(t, handler, amina, map[string]any{"token": next.Token}); code != http.StatusOK {
				t.Errorf("the next link was answered %d", code)
			}
		}
	}
	if code := look(t, handler, amina, map[string]any{"token": "dead"}).Code; code != http.StatusTooManyRequests {
		t.Errorf("one try more was answered %d", code)
	}
}

/*
TestSigningUpThroughAProviderKeepsToTheLimits: it counts towards the two hundred,
and what the provider said is kept when a limit refuses it, to be tried again.
Somebody whose link cannot be tried any more still gets an account where none is
needed for one.
*/
func TestSigningUpThroughAProviderKeepsToTheLimits(t *testing.T) {
	const here = "192.0.2.1"
	for name, one := range map[string]struct {
		policy, bucket string
		limit          cache.RateLimit
		want           int
	}{
		"two hundred made":           {"open", "register-any:", cache.RateLimit{Attempts: 200, Window: time.Hour}, http.StatusTooManyRequests},
		"no links left, one needed":  {"invitation", "redeem-link:", cache.RateLimit{Attempts: 300, Window: time.Hour}, http.StatusTooManyRequests},
		"no links left, none needed": {"open", "redeem-link:", cache.RateLimit{Attempts: 300, Window: time.Hour}, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			var limits cache.Rates
			limiterForTest = func(rates cache.Rates) cache.Rates { limits = rates; return rates }
			t.Cleanup(func() { limiterForTest = nil })
			handler := withProvider(t, newFakeProvider(t, map[string]any{"sub": "neema-1", "preferred_username": "neema"}))
			owner := completeSetup(t, handler)
			roomID := makeRoom(t, handler, owner, "wageni", "private")
			issued := issueInvitation(t, handler, owner, roomID, nil)
			setSetting(t, handler, owner, "registration.policy", one.policy)

			state, _ := decode(t, call(t, handler, http.MethodGet,
				"/api/auth/oauth/testing/start?next=/invite/"+issued.Token, nil, ""))["state"].(string)
			body := map[string]any{"handle": callback(t, handler, state), "username": "neema"}
			for range one.limit.Attempts {
				if _, err := limits.Allow(t.Context(), one.bucket+here, one.limit); err != nil {
					t.Fatal(err)
				}
			}

			recorder := finish(t, handler, body)
			if recorder.Code != one.want || (recorder.Header().Get("Retry-After") != "") != (one.want != http.StatusOK) {
				t.Fatalf("answered %d %s, to come back in %q", recorder.Code,
					truncate(recorder.Body.String()), recorder.Header().Get("Retry-After"))
			}
			if one.want == http.StatusOK {
				if uses, _ := usesOf(t, issued.ID); uses != 0 {
					t.Errorf("the invitation was used %d times", uses)
				}
				return
			}
			if accountsLike(t, "neema") != 0 {
				t.Error("an account was made")
			}
			if err := limits.Reset(t.Context(), one.bucket+here); err != nil {
				t.Fatal(err)
			}
			if again := finish(t, handler, body); again.Code != http.StatusOK {
				t.Errorf("trying again was answered %d %s", again.Code, truncate(again.Body.String()))
			}
			if uses, people := usesOf(t, issued.ID); uses != 1 || people != 1 {
				t.Errorf("%d uses by %d people", uses, people)
			}
		})
	}
}

// With no links left to try, somebody who needs no invitation still signs up,
// with a password as through a provider, and is told of no limit.
func TestSigningUpNeedsNoLinkToTry(t *testing.T) {
	handler, limits := newTestAPIWithLimits(t)
	owner := completeSetup(t, handler)
	issued := issueServerInvitation(t, handler, owner, nil)
	useUp(t, limits, "redeem-link:192.0.2.1", 300, cache.RateLimit{Attempts: 300, Window: time.Hour})
	recorder := call(t, handler, http.MethodPost, "/api/auth/register", map[string]any{
		"username": "neema", "password": testPassword, "invitation": issued.Token,
	}, "")
	if recorder.Code != http.StatusCreated || recorder.Header().Get("Retry-After") != "" {
		t.Errorf("answered %d, to come back in %q", recorder.Code, recorder.Header().Get("Retry-After"))
	}
}
