package httpapi_test

import (
	"net/http"
	"testing"
)

/*
The page somebody's code leads to. It must find whom people search finds for
the same reader, and say nothing about anybody else, so what search answers is
asked for here rather than written down again.
*/

// searchFinds is whether people search shows this reader the person of a name.
func searchFinds(t *testing.T, handler http.Handler, token, username string) bool {
	t.Helper()
	for _, person := range searchEverything(t, handler, token, username).People {
		if person.Username == username {
			return true
		}
	}
	return false
}

func TestAPersonIsFoundAsPeopleSearchFindsThem(t *testing.T) {
	handler := newTestAPI(t)
	admin := completeSetup(t, handler)
	reader := registerAndSignIn(t, handler, "juma")
	ids := map[string]string{}
	for _, name := range []string{"amina_2", "blocked", "blocker", "suspended"} {
		token := registerAndSignIn(t, handler, name)
		ids[name], _ = me(t, handler, token)["id"].(string)
		if name == "blocker" {
			reading := me(t, handler, reader)["id"]
			mustCall(t, handler, http.MethodPost, "/api/me/blocks", map[string]any{"user": reading}, token, http.StatusNoContent)
		}
	}
	mustCall(t, handler, http.MethodPost, "/api/me/blocks", map[string]any{"user": ids["blocked"]}, reader, http.StatusNoContent)
	execSQL(t, `UPDATE users SET suspended_at = NOW() WHERE id = $1`, ids["suspended"])

	nobody := call(t, handler, http.MethodGet, "/api/people/never-used", nil, reader)
	if nobody.Code != http.StatusNotFound {
		t.Fatalf("a name never used: status %d, want 404", nobody.Code)
	}

	compare := func(token, name string) {
		t.Helper()
		answer := call(t, handler, http.MethodGet, "/api/people/"+name, nil, token)
		if !searchFinds(t, handler, token, name) {
			if answer.Code != nobody.Code || answer.Body.String() != nobody.Body.String() {
				t.Errorf("%s, whom search does not find: %d %s, which is not how a name never used is answered",
					name, answer.Code, answer.Body.String())
			}
			return
		}
		if answer.Code != http.StatusOK {
			t.Errorf("%s, whom search finds: status %d", name, answer.Code)
			return
		}
		got := decode(t, answer)
		if got["id"] != ids[name] || got["username"] != name || len(got) != 4 {
			t.Errorf("%s was answered with %v", name, got)
		}
	}
	for _, token := range []string{reader, admin} {
		for name := range ids {
			compare(token, name)
		}
	}

	// As a guest of a call has it: an account that is nobody to find.
	execSQL(t, `UPDATE users SET guest_call = gen_random_uuid() WHERE username = 'amina_2'`)
	if searchFinds(t, handler, reader, "amina_2") {
		t.Fatal("search finds a guest of a call, so there is nobody hidden to ask for")
	}
	compare(reader, "amina_2")
}

// Part of a name, and what search would take for a pattern, are not a name.
func TestAPersonIsFoundByTheirWholeNameOnly(t *testing.T) {
	handler := newTestAPI(t)
	reader := completeSetup(t, handler)
	registerAndSignIn(t, handler, "amina")

	mustCall(t, handler, http.MethodGet, "/api/people/AMINA", nil, reader, http.StatusOK)
	for _, name := range []string{"amin", "amin_", "%25", "%25amina", "am%00ina", "%ff", "%5C"} {
		if code := call(t, handler, http.MethodGet, "/api/people/"+name, nil, reader).Code; code != http.StatusNotFound {
			t.Errorf("%q: status %d, want 404", name, code)
		}
	}
}

func TestAPersonIsFoundByTheNameTheyHad(t *testing.T) {
	handler := newTestAPI(t)
	reader := completeSetup(t, handler)
	amina := registerAndSignIn(t, handler, "amina")
	baraka := registerAndSignIn(t, handler, "baraka")

	mustCall(t, handler, http.MethodPut, "/api/me/username",
		map[string]string{"username": "neema", "password": testPassword}, amina, http.StatusOK)
	got := decode(t, mustCall(t, handler, http.MethodGet, "/api/people/amina", nil, reader, http.StatusOK))
	if got["username"] != "neema" || got["id"] != me(t, handler, amina)["id"] {
		t.Errorf("a code from before the change leads to %v", got)
	}

	// Once somebody else has the name, it is theirs.
	setSetting(t, handler, reader, "accounts.username_hold_days", "0")
	mustCall(t, handler, http.MethodPut, "/api/me/username",
		map[string]string{"username": "amina", "password": testPassword}, baraka, http.StatusOK)
	got = decode(t, mustCall(t, handler, http.MethodGet, "/api/people/amina", nil, reader, http.StatusOK))
	if got["id"] != me(t, handler, baraka)["id"] {
		t.Errorf("a name with a new holder leads to %v", got)
	}

	// The old name of somebody search does not find says nothing either.
	execSQL(t, `UPDATE users SET guest_call = gen_random_uuid() WHERE username = 'amina'`)
	mustCall(t, handler, http.MethodGet, "/api/people/baraka", nil, reader, http.StatusNotFound)
}

func TestFindingAPersonNeedsAnAccountAndIsLimited(t *testing.T) {
	handler := newTestAPI(t)
	reader := completeSetup(t, handler)

	known := mustCall(t, handler, http.MethodGet, "/api/people/founder", nil, "", http.StatusUnauthorized)
	unknown := mustCall(t, handler, http.MethodGet, "/api/people/never-used", nil, "", http.StatusUnauthorized)
	if known.Body.String() != unknown.Body.String() {
		t.Error("signed out, a name in use is answered differently")
	}

	for range 60 {
		mustCall(t, handler, http.MethodGet, "/api/people/never-used", nil, reader, http.StatusNotFound)
	}
	// Whether or not there is somebody of the next name.
	mustCall(t, handler, http.MethodGet, "/api/people/founder", nil, reader, http.StatusTooManyRequests)
}
