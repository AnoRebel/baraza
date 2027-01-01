package httpapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"testing"
)

// pushing is a server that offers notifications to closed browsers.
func pushing(t *testing.T) {
	t.Helper()
	pushOnlyToDevicesForTest = true
	t.Cleanup(func() { pushOnlyToDevicesForTest = false })
}

// device is what a browser registers with, and what it may add.
func device(name string, more map[string]any) map[string]any {
	body := map[string]any{"endpoint": "https://push.example.test/" + name,
		"keys": map[string]string{"p256dh": "key", "auth": "secret"}}
	for key, value := range more {
		body[key] = value
	}
	return body
}

func registerDevice(t *testing.T, handler http.Handler, token, name string) map[string]any {
	t.Helper()
	return decode(t, mustCall(t, handler, http.MethodPost, "/api/me/push/subscriptions",
		device(name, nil), token, http.StatusCreated))
}

// registered is which devices are kept at all, and whether none but those an
// account is still sent to are.
func registered(t *testing.T, want ...string) {
	t.Helper()
	rows, err := poolForTest.Query(t.Context(), "SELECT substr(endpoint, 27) FROM push_subscriptions ORDER BY endpoint")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var kept []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		kept = append(kept, name)
	}
	if len(kept) != len(want) {
		t.Fatalf("registered are %v, want %v", kept, want)
	}
	for i := range want {
		if kept[i] != want[i] {
			t.Fatalf("registered are %v, want %v", kept, want)
		}
	}
}

func devicesOf(t *testing.T, handler http.Handler, token string) int {
	t.Helper()
	var devices []map[string]any
	decodeInto(t, mustCall(t, handler, http.MethodGet, "/api/me/push/subscriptions", nil, token, http.StatusOK), &devices)
	return len(devices)
}

/*
A device's registration ends with the session or the token it was made with, and
with nothing else of the same person's or of anybody else's.
*/
func TestADeviceIsRegisteredForAsLongAsWhatRegisteredIt(t *testing.T) {
	pushing(t)
	handler, post := withMail(t)
	admin := completeSetup(t, handler)
	registerVerified(t, handler, "asha", "asha@example.test")
	juma := registerAndSignIn(t, handler, "juma")
	registerDevice(t, handler, juma, "juma")
	kept := signIn(t, handler, "asha", testPassword)
	registerDevice(t, handler, kept, "asha")
	signedIn := func() string {
		token := signIn(t, handler, "asha", testPassword)
		registerDevice(t, handler, token, "other")
		registered(t, "asha", "juma", "other")
		return token
	}

	t.Run("signing out", func(t *testing.T) {
		mustCall(t, handler, http.MethodPost, "/api/auth/signout", nil, signedIn(), http.StatusNoContent)
		registered(t, "asha", "juma")
	})
	t.Run("a removed device", func(t *testing.T) {
		signedIn()
		mustCall(t, handler, http.MethodDelete, "/api/me/sessions/"+otherSession(t, handler, kept), nil, kept, http.StatusNoContent)
		registered(t, "asha", "juma")
	})
	t.Run("a revoked token", func(t *testing.T) {
		secret, id := issueToken(t, handler, kept, "a script", []string{"channel.read"})
		registerDevice(t, handler, secret, "script")
		registered(t, "asha", "juma", "script")
		mustCall(t, handler, http.MethodDelete, "/api/me/tokens/"+id, nil, kept, http.StatusNoContent)
		registered(t, "asha", "juma")
	})
	t.Run("a session that ran out", func(t *testing.T) {
		signedIn()
		run(t, `UPDATE sessions SET expires_at = NOW() - INTERVAL '1 second'
			WHERE id = (SELECT session_id FROM push_subscriptions WHERE endpoint LIKE '%other')`)
		if count := devicesOf(t, handler, kept); count != 1 {
			t.Errorf("%d devices are sent to", count)
		}
		if _, err := pushServiceForTest(poolForTest, slog.New(slog.NewTextHandler(io.Discard, nil))).Prune(t.Context()); err != nil {
			t.Fatal(err)
		}
		registered(t, "asha", "juma")
	})
	t.Run("a token that ran out, and one that may not read", func(t *testing.T) {
		for _, change := range []string{"expires_at = NOW() - INTERVAL '1 second'", `scope = '["channel.post"]'`} {
			secret, _ := issueToken(t, handler, kept, "a script", []string{"channel.read"})
			registerDevice(t, handler, secret, "script")
			if count := devicesOf(t, handler, kept); count != 2 {
				t.Errorf("%d devices are sent to before %s", count, change)
			}
			run(t, "UPDATE api_tokens SET "+change)
			if count := devicesOf(t, handler, kept); count != 1 {
				t.Errorf("%d devices are sent to after %s", count, change)
			}
		}
	})
	t.Run("a new password", func(t *testing.T) {
		signedIn2 := signIn(t, handler, "asha", testPassword)
		registerDevice(t, handler, signedIn2, "other")
		mustCall(t, handler, http.MethodPost, "/api/auth/recover",
			map[string]string{"email": "asha@example.test"}, "", http.StatusAccepted)
		mustCall(t, handler, http.MethodPost, "/api/auth/recover/redeem",
			map[string]string{"token": tokenFromMail(t, post), "password": testPassword}, "", http.StatusOK)
		registered(t, "juma")
	})
	t.Run("a suspended account", func(t *testing.T) {
		suspend(t, handler, admin, accountID(t, handler, juma))
		registered(t)
	})
}

/*
Two people share a browser, which has one place to be sent to. It is for
whoever registered it last, and the other's signing out changes nothing of it.
*/
func TestTwoPeopleInOneBrowser(t *testing.T) {
	pushing(t)
	handler := newTestAPI(t)
	completeSetup(t, handler)
	asha, juma := registerAndSignIn(t, handler, "asha"), registerAndSignIn(t, handler, "juma")

	registerDevice(t, handler, asha, "shared")
	mustCall(t, handler, http.MethodPost, "/api/auth/signout", nil, juma, http.StatusNoContent)
	if devicesOf(t, handler, asha) != 1 {
		t.Error("another's signing out ended it")
	}
	juma = signIn(t, handler, "juma", testPassword)
	registerDevice(t, handler, juma, "shared")
	mustCall(t, handler, http.MethodPost, "/api/auth/signout", nil, asha, http.StatusNoContent)
	if devicesOf(t, handler, juma) != 1 {
		t.Error("whoever had it before signed out, and that ended it")
	}
}

/*
The application registers again by itself what somebody turned on in a browser:
where it is still registered for them, or was until the session it was made with
ended. Not what they have removed, nor for somebody who never turned it on.
*/
func TestTheApplicationRegistersAgainByItself(t *testing.T) {
	pushing(t)
	handler := newTestAPI(t)
	completeSetup(t, handler)
	asha, juma := registerAndSignIn(t, handler, "asha"), registerAndSignIn(t, handler, "juma")
	again := func(token, madeWith string, want int) map[string]any {
		t.Helper()
		recorder := mustCall(t, handler, http.MethodPost, "/api/me/push/subscriptions",
			device("browser", map[string]any{"renew": true, "madeWith": madeWith}), token, want)
		return decode(t, recorder)
	}

	again(asha, "", http.StatusNotFound)
	first := registerDevice(t, handler, asha, "browser")
	session, _ := first["session"].(string)
	if session == "" {
		t.Fatalf("the answer does not say which session it ends with: %v", first)
	}
	again(juma, "", http.StatusNotFound)
	if same := again(asha, session, http.StatusCreated); same["session"] != session {
		t.Errorf("it is now made with %v", same["session"])
	}

	// From before the session was kept, and tied to this one.
	run(t, "UPDATE push_subscriptions SET session_id = NULL, made_before = NOW()")
	again(asha, "", http.StatusCreated)

	mustCall(t, handler, http.MethodDelete, "/api/me/push/subscriptions/"+first["id"].(string), nil, asha, http.StatusNoContent)
	again(asha, session, http.StatusNotFound)
	registered(t)

	registerDevice(t, handler, asha, "browser")
	mustCall(t, handler, http.MethodPost, "/api/auth/signout", nil, asha, http.StatusNoContent)
	registered(t)
	asha = signIn(t, handler, "asha", testPassword)
	if back := again(asha, session, http.StatusCreated); back["session"] == session {
		t.Error("it is made with the session that ended")
	}
	registered(t, "browser")
}

/*
A registration from before this was kept is sent to for as long as its person
has a session from then that could have made it, in the same kind of browser
whatever its version, and no longer.
*/
func TestADeviceRegisteredBeforeThisWasKept(t *testing.T) {
	pushing(t)
	handler := newTestAPI(t)
	completeSetup(t, handler)
	asha := registerAndSignIn(t, handler, "asha")
	for _, name := range []string{"firefox", "chrome"} {
		registerDevice(t, handler, asha, name)
	}
	run(t, "UPDATE push_subscriptions SET session_id = NULL, made_before = NOW(), user_agent = 'Chrome/141.0 (X11)' WHERE endpoint LIKE '%chrome'")
	run(t, "UPDATE push_subscriptions SET session_id = NULL, made_before = NOW(), user_agent = 'Firefox/140.0' WHERE endpoint LIKE '%firefox'")
	run(t, "UPDATE sessions SET user_agent = 'Chrome/140.1 (X11)'")
	if count := devicesOf(t, handler, asha); count != 1 {
		t.Errorf("%d devices are sent to, want the one in the browser signed in", count)
	}

	later := signIn(t, handler, "asha", testPassword)
	run(t, "UPDATE sessions SET user_agent = 'Chrome/142.0 (X11)' WHERE created_at = (SELECT max(created_at) FROM sessions)")
	mustCall(t, handler, http.MethodPost, "/api/auth/signout", nil, asha, http.StatusNoContent)
	registered(t)
	if count := devicesOf(t, handler, later); count != 0 {
		t.Errorf("%d devices outlast every session that could have made them", count)
	}
}
