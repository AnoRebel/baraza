package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/settings"
)

type issuedInvitation struct {
	ID     string `json:"id"`
	Token  string `json:"token"`
	Code   string `json:"code"`
	URL    string `json:"url"`
	Uses   int32  `json:"uses"`
	Usable bool   `json:"usable"`
}

// issueInvitation creates one for a channel and returns it.
func issueInvitation(
	t *testing.T,
	handler http.Handler,
	token, roomID string,
	terms map[string]any,
) issuedInvitation {
	t.Helper()

	recorder := call(t, handler, http.MethodPost,
		"/api/rooms/"+roomID+"/invitations", terms, token)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("issuing returned %d: %s", recorder.Code, truncate(recorder.Body.String()))
	}

	var issued issuedInvitation
	if err := json.Unmarshal(recorder.Body.Bytes(), &issued); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	return issued
}

// redeem attempts to accept an invitation and returns the status.
func redeem(t *testing.T, handler http.Handler, token string, body map[string]any) int {
	t.Helper()
	return call(t, handler, http.MethodPost, "/api/invitations/redeem", body, token).Code
}

/*
TestAcceptingAnInvitationGrantsThatChannelOnly is the rule the whole feature
turns on.

An invitation names one channel. Accepting it must admit somebody to that and
nothing else — otherwise a link to a public channel becomes a way into every
private one on the server.
*/
func TestAcceptingAnInvitationGrantsThatChannelOnly(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	invited := makeRoom(t, handler, owner, "wageni", "private")
	other := makeRoom(t, handler, owner, "nyingine", "private")

	issued := issueInvitation(t, handler, owner, invited, nil)

	newcomer := registerAndSignIn(t, handler, "amina")

	if code := redeem(t, handler, newcomer, map[string]any{"token": issued.Token}); code != http.StatusOK {
		t.Fatalf("redeeming returned %d", code)
	}

	// In the invited channel.
	inside := call(t, handler, http.MethodGet, "/api/rooms/"+invited, nil, newcomer)
	if inside.Code != http.StatusOK {
		t.Errorf("the invited channel returned %d after accepting", inside.Code)
	}

	// And nothing else. The other private channel is still invisible.
	outside := call(t, handler, http.MethodGet, "/api/rooms/"+other, nil, newcomer)
	if outside.Code == http.StatusOK {
		t.Error("accepting one invitation granted a channel it did not name")
	}
}

/*
TestEveryRefusalLooksTheSame is the rule that stops this being an oracle.

Expired, exhausted, revoked and never-existent must be indistinguishable. A
response that said "expired" would tell somebody guessing codes that they had
guessed a real one, which is most of the work of guessing it.
*/
func TestEveryRefusalLooksTheSame(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")

	// Exhausted: one use, already taken.
	oneUse := issueInvitation(t, handler, owner, roomID, map[string]any{"maxUses": 1})
	firstTaker := registerAndSignIn(t, handler, "wa-kwanza")
	if code := redeem(t, handler, firstTaker, map[string]any{"token": oneUse.Token}); code != http.StatusOK {
		t.Fatalf("the first use returned %d", code)
	}

	// Revoked.
	revoked := issueInvitation(t, handler, owner, roomID, nil)
	if r := call(t, handler, http.MethodDelete, "/api/invitations/"+revoked.ID, nil, owner); r.Code != http.StatusNoContent {
		t.Fatalf("revoking returned %d: %s", r.Code, truncate(r.Body.String()))
	}

	// Bound to somebody else.
	bound := issueInvitation(t, handler, owner, roomID,
		map[string]any{"boundTo": "mtu.mwingine@example.com"})

	stranger := registerAndSignIn(t, handler, "amina")

	refusals := map[string]map[string]any{
		"exhausted":        {"token": oneUse.Token},
		"revoked":          {"token": revoked.Token},
		"bound to another": {"token": bound.Token},
		"never existed":    {"token": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"},
		"empty":            {"token": ""},
	}

	bodies := map[string]string{}
	for name, body := range refusals {
		recorder := call(t, handler, http.MethodPost, "/api/invitations/redeem", body, stranger)

		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s returned %d, expected 404 like every other refusal",
				name, recorder.Code)
		}
		bodies[name] = recorder.Body.String()
	}

	// Every message identical, not merely every status.
	var first string
	for name, body := range bodies {
		if first == "" {
			first = body
			continue
		}
		if body != first {
			t.Errorf("%s answered %q where another refusal answered %q; "+
				"a difference here tells somebody guessing when they guessed right",
				name, body, first)
		}
	}
}

/*
TestRevocationIsImmediate is what makes revoking mean anything.

Somebody who has already been sent a link cannot be un-sent it. The only way to
withdraw it is for the server to stop honouring it, at once — not at the next
expiry, and not for new holders only.
*/
func TestRevocationIsImmediate(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")

	issued := issueInvitation(t, handler, owner, roomID, nil)

	// Somebody already holds it.
	holder := registerAndSignIn(t, handler, "amina")

	if r := call(t, handler, http.MethodDelete, "/api/invitations/"+issued.ID, nil, owner); r.Code != http.StatusNoContent {
		t.Fatalf("revoking returned %d", r.Code)
	}

	if code := redeem(t, handler, holder, map[string]any{"token": issued.Token}); code != http.StatusNotFound {
		t.Errorf("a revoked invitation was still accepted, returning %d", code)
	}
}

// TestAUseLimitIsEnforced covers the count.
func TestAUseLimitIsEnforced(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")

	issued := issueInvitation(t, handler, owner, roomID, map[string]any{"maxUses": 2})

	for i, name := range []string{"amina", "juma", "neema"} {
		person := registerAndSignIn(t, handler, name)
		code := redeem(t, handler, person, map[string]any{"token": issued.Token})

		if i < 2 && code != http.StatusOK {
			t.Errorf("use %d returned %d, expected it to be accepted", i+1, code)
		}
		if i == 2 && code == http.StatusOK {
			t.Error("a third person used an invitation limited to two")
		}
	}
}

/*
TestAnInvitationBoundToSomebodyDoesNotTravel covers forwarding.

An invitation meant for one person should not work for whoever they pass it to,
which is the whole reason binding exists.
*/
func TestAnInvitationBoundToSomebodyDoesNotTravel(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")

	issued := issueInvitation(t, handler, owner, roomID,
		map[string]any{"boundTo": "amina@example.com"})

	// The person it was meant for.
	intended := registerWithEmail(t, handler, "amina", "amina@example.com")
	if code := redeem(t, handler, intended, map[string]any{"token": issued.Token}); code != http.StatusOK {
		t.Errorf("the person it was issued to was refused with %d", code)
	}

	// And somebody they might forward it to.
	forwarded := registerWithEmail(t, handler, "juma", "juma@example.com")
	if code := redeem(t, handler, forwarded, map[string]any{"token": issued.Token}); code == http.StatusOK {
		t.Error("a bound invitation worked for somebody it was not issued to")
	}
}

// TestAcceptingTwiceIsNotARefusal covers somebody clicking a link again.
//
// They are already in, which is what they wanted, and they held a working
// invitation to learn it — so this is not a disclosure and not an error.
func TestAcceptingTwiceIsNotARefusal(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")

	issued := issueInvitation(t, handler, owner, roomID, map[string]any{"maxUses": 1})
	person := registerAndSignIn(t, handler, "amina")

	if code := redeem(t, handler, person, map[string]any{"token": issued.Token}); code != http.StatusOK {
		t.Fatalf("the first acceptance returned %d", code)
	}
	if code := redeem(t, handler, person, map[string]any{"token": issued.Token}); code != http.StatusOK {
		t.Errorf("accepting again returned %d; they are already in", code)
	}
}

// TestTheSecretIsNeverShownAgain is what makes hashed storage meaningful.
//
// An invitation listed with its token would mean anybody who can list them can
// use them, which is the whole thing hashing is meant to prevent.
func TestTheSecretIsNeverShownAgain(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")

	issued := issueInvitation(t, handler, owner, roomID, map[string]any{"withCode": true})
	if issued.Token == "" || issued.Code == "" {
		t.Fatal("issuing did not return the secrets it was asked for")
	}

	listed := call(t, handler, http.MethodGet, "/api/rooms/"+roomID+"/invitations", nil, owner)
	body := listed.Body.String()

	if contains(body, issued.Token) {
		t.Error("listing invitations returned a usable token")
	}
	if contains(body, issued.Code) {
		t.Error("listing invitations returned a usable code")
	}
}

/*
TestAChannelsInvitationsAreForWhoeverMayInviteThere: a member who may not invite
sees nothing of them and can neither make nor cancel one, whether the permission
is missing everywhere or in this channel alone. Whoever may invite in another
channel only has no say here either.
*/
func TestAChannelsInvitationsAreForWhoeverMayInviteThere(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	elsewhere := makeRoom(t, handler, owner, "wengine", "private")
	issued := issueInvitation(t, handler, owner, roomID, nil)
	other := issueInvitation(t, handler, owner, elsewhere, nil)
	server := issueServerInvitation(t, handler, owner, nil)

	amina := registerAndSignIn(t, handler, "amina")
	juma := registerAndSignIn(t, handler, "juma")
	invitations := "/api/rooms/" + roomID + "/invitations"
	mayInvite := func(token string) any {
		return decode(t, mustCall(t, handler, http.MethodGet, "/api/rooms/"+roomID, nil, token, http.StatusOK))["mayInvite"]
	}
	if code := redeem(t, handler, amina, map[string]any{"token": issued.Token}); code != http.StatusOK {
		t.Fatalf("redeeming returned %d", code)
	}

	// Everybody may invite until somebody decides otherwise.
	mustCall(t, handler, http.MethodGet, invitations, nil, amina, http.StatusOK)
	if mayInvite(amina) != true {
		t.Error("a member who may invite is not told so")
	}

	// Not in the channel: neither its invitations nor one of them by its ID.
	mustCall(t, handler, http.MethodGet, invitations, nil, juma, http.StatusNotFound)
	for _, id := range []string{other.ID, server.ID} {
		mustCall(t, handler, http.MethodDelete, "/api/invitations/"+id, nil, amina, http.StatusNotFound)
	}

	withdraw(t, handler, owner, "channel.invite", roomID)
	if mayInvite(amina) != false {
		t.Error("a member who may not invite is told that they may")
	}
	refused := call(t, handler, http.MethodGet, invitations, nil, amina)
	if refused.Code != http.StatusForbidden || strings.Contains(refused.Body.String(), issued.ID) {
		t.Errorf("listing answered %d %s", refused.Code, truncate(refused.Body.String()))
	}
	mustCall(t, handler, http.MethodPost, invitations, nil, amina, http.StatusForbidden)
	mustCall(t, handler, http.MethodDelete, "/api/invitations/"+issued.ID, nil, amina, http.StatusNotFound)

	// Nothing they tried stopped any of them.
	for _, one := range []issuedInvitation{issued, other, server} {
		if recorder := look(t, handler, juma, map[string]any{"token": one.Token}); recorder.Code != http.StatusOK {
			t.Errorf("%s no longer works: %d", one.ID, recorder.Code)
		}
	}
}

// TestInvitingToTheBarazaIsEnoughToTakeItBack: the People page's own
// permission, and none in any channel.
func TestInvitingToTheBarazaIsEnoughToTakeItBack(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	amina := registerAndSignIn(t, handler, "amina")
	member := roleNamed(t, handler, owner, "Member")
	for permission, granted := range map[string]bool{"user.invite": true, "channel.invite": false} {
		mustCall(t, handler, http.MethodPut, "/api/admin/roles/"+member+"/permissions",
			map[string]any{"permission": permission, "granted": granted}, owner, http.StatusNoContent)
	}

	issued := issueServerInvitation(t, handler, amina, nil)
	mustCall(t, handler, http.MethodDelete, "/api/invitations/"+issued.ID, nil, amina, http.StatusNoContent)
	refusedAlike(t, handler, amina, issued.Token)

	channels := issueInvitation(t, handler, owner, roomID, nil)
	mustCall(t, handler, http.MethodDelete, "/api/invitations/"+channels.ID, nil, amina, http.StatusNotFound)
}

// TestADirectConversationHasNoInvitations: it is the people in it, so there is
// no link into one, and one made before that was so leads nowhere.
func TestADirectConversationHasNoInvitations(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	amina := registerAndSignIn(t, handler, "amina")
	room := decode(t, mustCall(t, handler, http.MethodPost, "/api/direct",
		map[string]any{"usernames": []string{"amina"}}, owner, http.StatusOK))
	direct, _ := room["id"].(string)
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+direct+"/invitations", nil, owner, http.StatusNotFound)
	if opened := decode(t, mustCall(t, handler, http.MethodGet, "/api/rooms/"+direct, nil, amina, http.StatusOK)); opened["mayInvite"] != false {
		t.Errorf("mayInvite is %v in a direct conversation", opened["mayInvite"])
	}

	issued := issueInvitation(t, handler, owner, makeRoom(t, handler, owner, "wageni", "private"), nil)
	if _, err := poolForTest.Exec(t.Context(),
		"UPDATE invitations SET room_id = $1 WHERE id = $2", direct, issued.ID); err != nil {
		t.Fatal(err)
	}
	refusedAlike(t, handler, registerAndSignIn(t, handler, "juma"), issued.Token)
}

/*
TestARightToInviteInOneChannelIsForThatOne: given in one channel only, it is
enough to make, list and cancel its invitations, and nothing elsewhere.
*/
func TestARightToInviteInOneChannelIsForThatOne(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	here := makeRoom(t, handler, owner, "wageni", "public")
	elsewhere := makeRoom(t, handler, owner, "wengine", "public")
	others := issueInvitation(t, handler, owner, elsewhere, nil)
	amina := registerAndSignIn(t, handler, "amina")
	for _, room := range []string{here, elsewhere} {
		mustCall(t, handler, http.MethodPost, "/api/rooms/"+room+"/join", nil, amina, http.StatusOK)
	}
	mustCall(t, handler, http.MethodPut,
		"/api/admin/roles/"+roleNamed(t, handler, owner, "Member")+"/permissions",
		map[string]any{"permission": "channel.invite", "granted": false}, owner, http.StatusNoContent)
	grantInChannel(t, handler, owner, amina, here, "channel.invite")

	issued := issueInvitation(t, handler, amina, here, nil)
	mustCall(t, handler, http.MethodGet, "/api/rooms/"+here+"/invitations", nil, amina, http.StatusOK)
	mustCall(t, handler, http.MethodDelete, "/api/invitations/"+issued.ID, nil, amina, http.StatusNoContent)

	mustCall(t, handler, http.MethodPost, "/api/rooms/"+elsewhere+"/invitations", nil, amina, http.StatusForbidden)
	mustCall(t, handler, http.MethodGet, "/api/rooms/"+elsewhere+"/invitations", nil, amina, http.StatusForbidden)
	mustCall(t, handler, http.MethodDelete, "/api/invitations/"+others.ID, nil, amina, http.StatusNotFound)
}

/*
TestWorkingInvitationsAreListedFirst: one that still works can be cancelled only
from the list, so none is ever left out for the sake of newer ones that are over.
*/
func TestWorkingInvitationsAreListedFirst(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")

	for name, one := range map[string]struct {
		path string
		room any
	}{
		"a channel":  {"/api/rooms/" + roomID + "/invitations", roomID},
		"the baraza": {"/api/admin/invitations", nil},
	} {
		// Sixty that work, each older than the one before; and newer than them
		// all, sixty that are over: cancelled, ended, or used up.
		if _, err := poolForTest.Exec(t.Context(), `
			INSERT INTO invitations (id, token_hash, room_id, created_by_address, max_uses, uses,
			                         expires_at, revoked_at, created_at)
			SELECT gen_random_uuid(), decode(md5($2 || n), 'hex'), $1::uuid, 'neema@baraza.test',
			       CASE WHEN n > 60 AND n % 3 = 0 THEN 1 END, CASE WHEN n > 60 THEN 1 ELSE 0 END,
			       CASE WHEN n > 60 AND n % 3 = 1 THEN now() - interval '1 hour' END,
			       CASE WHEN n > 60 AND n % 3 = 2 THEN now() END,
			       now() - interval '1 day' + (CASE WHEN n > 60 THEN n ELSE -n END) * interval '1 minute'
			FROM generate_series(1, 120) n`, one.room, name); err != nil {
			t.Fatal(err)
		}

		var listed []struct {
			Usable    bool      `json:"usable"`
			CreatedAt time.Time `json:"createdAt"`
		}
		recorder := mustCall(t, handler, http.MethodGet, one.path, nil, owner, http.StatusOK)
		if err := json.Unmarshal(recorder.Body.Bytes(), &listed); err != nil {
			t.Fatal(err)
		}
		working := 0
		for i, each := range listed {
			if each.Usable {
				working++
			}
			if i > 0 && (each.Usable && !listed[i-1].Usable ||
				each.Usable == listed[i-1].Usable && each.CreatedAt.After(listed[i-1].CreatedAt)) {
				t.Errorf("%s: number %d is out of order", name, i)
			}
		}
		if working != 60 || len(listed) != 110 {
			t.Errorf("%s: %d that work of %d listed, want 60 of 110", name, working, len(listed))
		}
	}
}

// TestAnInvitationThatCannotBeMeantIsNotMade: what could not be read, or makes
// no sense, is said to be wrong rather than taken for one with no end.
func TestAnInvitationThatCannotBeMeantIsNotMade(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")

	for _, path := range []string{"/api/rooms/" + roomID + "/invitations", "/api/admin/invitations"} {
		for _, body := range []string{
			`{"expiresInHours": "a week"}`, `{"expiresInHours": 24`, `not json`,
			`{"expiresInHours": -1}`, `{"expiresInHours": 9000}`, `{"expiresInHours": 5124095576030432}`,
			`{"maxUses": -1}`, `{"maxUses": 0}`,
		} {
			request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+owner)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Errorf("%s to %s answered %d", body, path, recorder.Code)
			}
		}
		// None at all is one with no end, as it was.
		made := decode(t, mustCall(t, handler, http.MethodPost, path, nil, owner, http.StatusCreated))
		if made["usable"] != true || made["expiresAt"] != nil {
			t.Errorf("with no body: %v, %v", made["usable"], made["expiresAt"])
		}
	}
}

// TestNoInvitationIsMadeWhereNoneCouldBeUsed: making one asks what using one
// does.
func TestNoInvitationIsMadeWhereNoneCouldBeUsed(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	for change, want := range map[string]int{
		"archived_at = now()":               http.StatusConflict,
		"home_server = 'elsewhere.example'": http.StatusConflict,
		"kind = 'event'":                    http.StatusNotFound,
	} {
		roomID := makeRoom(t, handler, owner, "wageni"+fmt.Sprint(len(change)), "private")
		if _, err := poolForTest.Exec(t.Context(),
			"UPDATE rooms SET "+change+" WHERE id = $1", roomID); err != nil {
			t.Fatal(err)
		}
		mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/invitations", nil, owner, want)
	}
}

// contains is a small helper so the assertions above read plainly.
func contains(haystack, needle string) bool {
	return needle != "" && len(haystack) >= len(needle) &&
		func() bool {
			for i := 0; i+len(needle) <= len(haystack); i++ {
				if haystack[i:i+len(needle)] == needle {
					return true
				}
			}
			return false
		}()
}

// registerWithEmail creates an account carrying an address, for the binding
// tests.
func registerWithEmail(t *testing.T, handler http.Handler, username, email string) string {
	t.Helper()

	recorder := call(t, handler, http.MethodPost, "/api/auth/register", map[string]string{
		"username": username, "email": email, "password": testPassword,
	}, "")
	if recorder.Code != http.StatusCreated {
		t.Fatalf("register %q: %d %s", username, recorder.Code, truncate(recorder.Body.String()))
	}
	return signIn(t, handler, username, testPassword)
}

// look asks what an invitation is for.
func look(t *testing.T, handler http.Handler, token string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, handler, http.MethodPost, "/api/invitations/look", body, token)
}

// registerInvited creates an account with an invitation and signs it in.
func registerInvited(t *testing.T, handler http.Handler, username, invitation string) string {
	t.Helper()
	if code := tryRegister(t, handler, map[string]any{
		"username": username, "password": testPassword, "invitation": invitation,
	}); code != http.StatusCreated {
		t.Fatalf("registering %q returned %d", username, code)
	}
	return signIn(t, handler, username, testPassword)
}

// canRead reports whether somebody is let into a channel.
func canRead(t *testing.T, handler http.Handler, token, roomID string) bool {
	t.Helper()
	return call(t, handler, http.MethodGet, "/api/rooms/"+roomID, nil, token).Code == http.StatusOK
}

// issueServerInvitation creates one for the server itself.
func issueServerInvitation(t *testing.T, handler http.Handler, token string, terms map[string]any) issuedInvitation {
	t.Helper()
	recorder := call(t, handler, http.MethodPost, "/api/admin/invitations", terms, token)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("issuing returned %d: %s", recorder.Code, truncate(recorder.Body.String()))
	}
	var issued issuedInvitation
	if err := json.Unmarshal(recorder.Body.Bytes(), &issued); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	return issued
}

// TestLookingSaysWhatAnInvitationIsFor is what the page a link opens shows
// before anybody presses Join.
func TestLookingSaysWhatAnInvitationIsFor(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	amina := registerAndSignIn(t, handler, "amina")

	channel := issueInvitation(t, handler, owner, roomID, map[string]any{"withCode": true})
	for name, body := range map[string]map[string]any{
		"link": {"token": channel.Token}, "code": {"code": channel.Code},
	} {
		recorder := look(t, handler, amina, body)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: looking returned %d: %s", name, recorder.Code, truncate(recorder.Body.String()))
		}
		seen := decode(t, recorder)
		room, _ := seen["room"].(map[string]any)
		if seen["kind"] != "channel" || seen["from"] != "founder" || seen["member"] != false ||
			room["id"] != roomID || room["name"] != "wageni" || room["private"] != true {
			t.Errorf("%s: looking said %v", name, seen)
		}
	}
	if seen := decode(t, look(t, handler, owner, map[string]any{"token": channel.Token})); seen["member"] != true {
		t.Errorf("somebody already in the channel was told %v", seen)
	}

	server := issueServerInvitation(t, handler, owner, nil)
	seen := decode(t, look(t, handler, amina, map[string]any{"token": server.Token}))
	if _, named := seen["room"]; seen["kind"] != "server" || seen["member"] != true || named {
		t.Errorf("looking at an invitation to the server said %v", seen)
	}

	// Nothing is said to somebody who has not signed in.
	if code := look(t, handler, "", map[string]any{"token": channel.Token}).Code; code != http.StatusUnauthorized {
		t.Errorf("looking without signing in returned %d", code)
	}
}

// TestLookingDoesNotUseItUp covers an invitation with a single use, opened
// several times before it is accepted.
func TestLookingDoesNotUseItUp(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	issued := issueInvitation(t, handler, owner, roomID, map[string]any{"maxUses": 1})
	amina := registerAndSignIn(t, handler, "amina")

	for range 3 {
		if code := look(t, handler, amina, map[string]any{"token": issued.Token}).Code; code != http.StatusOK {
			t.Fatalf("looking returned %d", code)
		}
	}
	if canRead(t, handler, amina, roomID) {
		t.Error("looking let somebody in")
	}
	recorder := call(t, handler, http.MethodPost, "/api/invitations/redeem", map[string]any{"token": issued.Token}, amina)
	if recorder.Code != http.StatusOK {
		t.Fatalf("redeeming after looking returned %d", recorder.Code)
	}
	// Accepting answers as looking does, so a page needs no second request.
	if seen := decode(t, recorder); seen["kind"] != "channel" || seen["member"] != true {
		t.Errorf("redeeming said %v", seen)
	}
}

/*
TestLookingRefusesAsRedeemingDoes keeps looking from being a way to test
guesses: one answer for every invitation that cannot be used, the same one
redeeming gives, and one allowance between the two.
*/
func TestLookingRefusesAsRedeemingDoes(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	closing := makeRoom(t, handler, owner, "zamani", "private")

	usedUp := issueInvitation(t, handler, owner, roomID, map[string]any{"maxUses": 1})
	juma := registerAndSignIn(t, handler, "juma")
	if code := redeem(t, handler, juma, map[string]any{"token": usedUp.Token}); code != http.StatusOK {
		t.Fatalf("the first use returned %d", code)
	}
	revoked := issueInvitation(t, handler, owner, roomID, nil)
	mustCall(t, handler, http.MethodDelete, "/api/invitations/"+revoked.ID, nil, owner, http.StatusNoContent)
	expired := issueInvitation(t, handler, owner, roomID, map[string]any{"expiresInHours": 1})
	if _, err := poolForTest.Exec(t.Context(),
		"UPDATE invitations SET expires_at = now() - interval '1 minute' WHERE id = $1", expired.ID); err != nil {
		t.Fatal(err)
	}
	bound := issueInvitation(t, handler, owner, roomID, map[string]any{"boundTo": "mwingine@example.com"})
	archived := issueInvitation(t, handler, owner, closing, map[string]any{"maxUses": 1})
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+closing+"/archive", nil, owner, http.StatusOK)

	amina := registerAndSignIn(t, handler, "amina")
	first := ""
	for name, body := range map[string]map[string]any{
		"expired": {"token": expired.Token}, "revoked": {"token": revoked.Token},
		"used up": {"token": usedUp.Token}, "bound to another": {"token": bound.Token},
		"archived channel": {"token": archived.Token}, "empty": {}, "invented": {"token": "AAAA"},
	} {
		for _, route := range []string{"look", "redeem"} {
			recorder := call(t, handler, http.MethodPost, "/api/invitations/"+route, body, amina)
			if first == "" {
				first = recorder.Body.String()
			}
			if recorder.Code != http.StatusNotFound || recorder.Body.String() != first {
				t.Errorf("%s: %s returned %d %s", name, route, recorder.Code, truncate(recorder.Body.String()))
			}
		}
	}

	// Five guesses at a code an hour, whichever way they are made.
	for guess, route := range []string{"look", "redeem", "look", "redeem", "look"} {
		if code := call(t, handler, http.MethodPost, "/api/invitations/"+route,
			map[string]any{"code": "AAAAAAAAAA"}, amina).Code; code != http.StatusNotFound {
			t.Errorf("guess %d returned %d", guess+1, code)
		}
	}
	for _, route := range []string{"look", "redeem"} {
		if code := call(t, handler, http.MethodPost, "/api/invitations/"+route,
			map[string]any{"code": "AAAAAAAAAA"}, amina).Code; code != http.StatusTooManyRequests {
			t.Errorf("a sixth guess by %s returned %d", route, code)
		}
	}
}

/*
TestSigningUpWithAChannelInvitationLeadsIn covers a new person: signing up
with a channel's invitation is accepting it, whatever the registration policy.
*/
func TestSigningUpWithAChannelInvitationLeadsIn(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")

	once := map[string]any{"maxUses": 1, "withCode": true}
	byLink := issueInvitation(t, handler, owner, roomID, once)
	amina := registerInvited(t, handler, "amina", byLink.Token)
	if !canRead(t, handler, amina, roomID) {
		t.Error("signing up with a channel's invitation left the person outside")
	}
	if code := redeem(t, handler, amina, map[string]any{"token": byLink.Token}); code != http.StatusOK {
		t.Errorf("redeeming the invitation she signed up with returned %d", code)
	}
	if code := look(t, handler, amina, map[string]any{"token": byLink.Token}).Code; code != http.StatusOK {
		t.Errorf("looking at the invitation she signed up with returned %d", code)
	}

	// The short code, where an invitation is needed at all.
	setSetting(t, handler, owner, "registration.policy", "invitation")
	byCode := issueInvitation(t, handler, owner, roomID, once)
	juma := registerInvited(t, handler, "juma", byCode.Code)
	if !canRead(t, handler, juma, roomID) {
		t.Error("signing up with a code left the person outside")
	}
	if code := tryRegister(t, handler, map[string]any{
		"username": "neema", "password": testPassword, "invitation": byCode.Token,
	}); code != http.StatusForbidden {
		t.Errorf("a used-up invitation admitted a second person: %d", code)
	}

	// An invitation is not a way past a closed door.
	setSetting(t, handler, owner, "registration.policy", "closed")
	unused := issueInvitation(t, handler, owner, roomID, once)
	if code := tryRegister(t, handler, map[string]any{
		"username": "neema", "password": testPassword, "invitation": unused.Token,
	}); code != http.StatusForbidden {
		t.Errorf("registering while closed returned %d", code)
	}
}

// TestSigningUpWithAnUnusableInvitationLeadsNowhere covers open registration,
// where the account is made whatever the invitation says.
func TestSigningUpWithAnUnusableInvitationLeadsNowhere(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")

	revoked := issueInvitation(t, handler, owner, roomID, nil)
	mustCall(t, handler, http.MethodDelete, "/api/invitations/"+revoked.ID, nil, owner, http.StatusNoContent)
	bound := issueInvitation(t, handler, owner, roomID, map[string]any{"boundTo": "mwingine@example.com"})
	good := issueInvitation(t, handler, owner, roomID, nil)

	if canRead(t, handler, registerInvited(t, handler, "amina", revoked.Token), roomID) {
		t.Error("a withdrawn invitation let somebody in")
	}
	if canRead(t, handler, registerInvited(t, handler, "juma", bound.Token), roomID) {
		t.Error("an invitation meant for somebody else let somebody in")
	}
	setFeature(t, handler, owner, "invitations", false)
	if canRead(t, handler, registerInvited(t, handler, "neema", good.Token), roomID) {
		t.Error("an invitation let somebody in with invitations switched off")
	}
}

/*
TestAReturningPersonIsNotLetBackIn covers somebody removed from a channel. An
invitation admits a person once, whether it was used by signing up or by
redeeming it, and however many uses it has left.
*/
func TestAReturningPersonIsNotLetBackIn(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	issued := issueInvitation(t, handler, owner, roomID, nil)

	signedUp := registerInvited(t, handler, "amina", issued.Token)
	redeemed := registerAndSignIn(t, handler, "juma")
	if code := redeem(t, handler, redeemed, map[string]any{"token": issued.Token}); code != http.StatusOK {
		t.Fatalf("redeeming returned %d", code)
	}

	for name, person := range map[string]string{"signed up": signedUp, "redeemed": redeemed} {
		if !canRead(t, handler, person, roomID) {
			t.Fatalf("%s: not in the channel to begin with", name)
		}
		mustCall(t, handler, http.MethodDelete,
			"/api/rooms/"+roomID+"/members/"+accountID(t, handler, person), nil, owner, http.StatusNoContent)

		for _, route := range []string{"look", "redeem"} {
			if code := call(t, handler, http.MethodPost, "/api/invitations/"+route,
				map[string]any{"token": issued.Token}, person).Code; code != http.StatusNotFound {
				t.Errorf("%s: %s returned %d after being removed", name, route, code)
			}
		}
		if canRead(t, handler, person, roomID) {
			t.Errorf("%s: let back in after being removed", name)
		}
	}
}

/*
TestSigningUpThroughAProviderAcceptsTheInvitation covers somebody who follows
a link and signs up with an account they have elsewhere. The page they came
from is kept with the sign-in, and it names the invitation.
*/
func TestSigningUpThroughAProviderAcceptsTheInvitation(t *testing.T) {
	provider := newFakeProvider(t, map[string]any{
		"sub": "subject-invited", "email": "amina@example.test", "email_verified": true,
	})
	handler := withProvider(t, provider)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	issued := issueInvitation(t, handler, owner, roomID, map[string]any{"maxUses": 1})
	setSetting(t, handler, owner, "registration.policy", "invitation")

	started := decode(t, mustCall(t, handler, http.MethodGet,
		"/api/auth/oauth/testing/start?next=/invite/"+issued.Token, nil, "", http.StatusOK))
	state, _ := started["state"].(string)
	handle := callback(t, handler, state)
	recorder := finish(t, handler, map[string]any{"handle": handle, "username": "amina"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("signing up returned %d: %s", recorder.Code, truncate(recorder.Body.String()))
	}
	done := decode(t, recorder)
	if done["redirectTo"] != "/invite/"+issued.Token {
		t.Errorf("sent on to %v rather than back to the invitation", done["redirectTo"])
	}
	person, _ := done["token"].(string)
	if !canRead(t, handler, person, roomID) {
		t.Error("signing up through a provider left the person outside")
	}
}

// refusalOf reads the word a refusal carries for an application to act on.
func refusalOf(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	code, _ := decode(t, recorder)["code"].(string)
	return code
}

// usesOf counts who has used an invitation, by both of the places it is kept.
func usesOf(t *testing.T, id string) (counted, people int) {
	t.Helper()
	if err := poolForTest.QueryRow(t.Context(),
		`SELECT uses, (SELECT count(*) FROM invitation_uses WHERE invitation_id = invitations.id)
		 FROM invitations WHERE id = $1`, id).Scan(&counted, &people); err != nil {
		t.Fatal(err)
	}
	return counted, people
}

// refusedAlike fails unless looking and redeeming both give the one refusal.
func refusedAlike(t *testing.T, handler http.Handler, person, invitation string) {
	t.Helper()
	never := look(t, handler, person, map[string]any{"token": "never-existed"}).Body.String()
	for _, route := range []string{"look", "redeem"} {
		recorder := call(t, handler, http.MethodPost, "/api/invitations/"+route,
			map[string]any{"token": invitation}, person)
		if recorder.Code != http.StatusNotFound || recorder.Body.String() != never {
			t.Errorf("%s answered %d %s", route, recorder.Code, truncate(recorder.Body.String()))
		}
	}
}

// ban keeps somebody out of a channel.
func ban(t *testing.T, handler http.Handler, by, roomID, userID string) {
	t.Helper()
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/bans",
		map[string]any{"user": userID, "reason": "matusi"}, by, http.StatusNoContent)
}

// TestABannedPersonIsRefused covers an invitation the person has not used: a
// ban is how a channel keeps somebody out, whichever way they come.
func TestABannedPersonIsRefused(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	issued := issueInvitation(t, handler, owner, roomID, nil)
	amina := registerAndSignIn(t, handler, "amina")

	ban(t, handler, owner, roomID, accountID(t, handler, amina))
	refusedAlike(t, handler, amina, issued.Token)
	if canRead(t, handler, amina, roomID) {
		t.Error("an invitation let a banned person in")
	}
	if counted, people := usesOf(t, issued.ID); counted != 0 || people != 0 {
		t.Errorf("refusing used it up: %d uses by %d people", counted, people)
	}

	mustCall(t, handler, http.MethodDelete,
		"/api/rooms/"+roomID+"/bans/"+accountID(t, handler, amina), nil, owner, http.StatusNoContent)
	if code := redeem(t, handler, amina, map[string]any{"token": issued.Token}); code != http.StatusOK {
		t.Errorf("redeeming after the ban was lifted returned %d", code)
	}
}

// TestASuspendedPersonCannotUseAnInvitation covers somebody kept out of the
// whole baraza.
func TestASuspendedPersonCannotUseAnInvitation(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	issued := issueInvitation(t, handler, owner, roomID, nil)
	amina := registerAndSignIn(t, handler, "amina")
	mustCall(t, handler, http.MethodPost, "/api/admin/users/"+accountID(t, handler, amina)+"/suspend",
		map[string]any{"reason": "matusi"}, owner, http.StatusNoContent)

	for _, route := range []string{"look", "redeem"} {
		if code := call(t, handler, http.MethodPost, "/api/invitations/"+route,
			map[string]any{"token": issued.Token}, amina).Code; code != http.StatusUnauthorized {
			t.Errorf("%s returned %d for somebody suspended", route, code)
		}
	}
	if counted, people := usesOf(t, issued.ID); counted != 0 || people != 0 {
		t.Errorf("a suspended person used it: %d uses by %d people", counted, people)
	}
}

/*
TestAChannelOfAnotherBarazaHasNoInvitationsHere covers a channel this server
only holds a copy of. Who is in it is decided where it is hosted, so nothing
issued here could let anybody in.
*/
func TestAChannelOfAnotherBarazaHasNoInvitationsHere(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	issued := issueInvitation(t, handler, owner, roomID, nil)
	amina := registerAndSignIn(t, handler, "amina")
	if _, err := poolForTest.Exec(t.Context(),
		"UPDATE rooms SET home_server = 'elsewhere.example' WHERE id = $1", roomID); err != nil {
		t.Fatal(err)
	}

	refused := call(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/invitations", nil, owner)
	if refused.Code != http.StatusConflict || !strings.Contains(refused.Body.String(), "another baraza") {
		t.Errorf("issuing answered %d %s", refused.Code, truncate(refused.Body.String()))
	}
	refusedAlike(t, handler, amina, issued.Token)

	if canRead(t, handler, registerInvited(t, handler, "juma", issued.Token), roomID) {
		t.Error("signing up let somebody into another baraza's channel")
	}
	setSetting(t, handler, owner, "registration.policy", "invitation")
	recorder := call(t, handler, http.MethodPost, "/api/auth/register",
		map[string]any{"username": "neema", "password": testPassword, "invitation": issued.Token}, "")
	if recorder.Code != http.StatusForbidden || refusalOf(t, recorder) != "invitation_unusable" {
		t.Errorf("signing up where one is needed answered %d %s", recorder.Code, truncate(recorder.Body.String()))
	}
	if counted, people := usesOf(t, issued.ID); counted != 0 || people != 0 {
		t.Errorf("left half used: %d uses by %d people", counted, people)
	}
}

// TestRegistrationSaysWhyAnInvitationIsNeeded is what lets an application tell
// "bring one" from "that one is no good" without reading the message.
func TestRegistrationSaysWhyAnInvitationIsNeeded(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	setSetting(t, handler, owner, "registration.policy", "invitation")

	for invitation, want := range map[string]string{
		"": "invitation_required", "  ": "invitation_required", "invented": "invitation_unusable",
	} {
		recorder := call(t, handler, http.MethodPost, "/api/auth/register",
			map[string]any{"username": "amina", "password": testPassword, "invitation": invitation}, "")
		if recorder.Code != http.StatusForbidden || refusalOf(t, recorder) != want {
			t.Errorf("%q answered %d %s, want %s",
				invitation, recorder.Code, truncate(recorder.Body.String()), want)
		}
	}
}

// atOnce does something for several people at the same moment.
func atOnce(people []string, do func(person string) int) map[int]int {
	answers := make(chan int, len(people))
	ready := make(chan struct{})
	for _, person := range people {
		go func() {
			<-ready
			answers <- do(person)
		}()
	}
	close(ready)
	counts := map[int]int{}
	for range people {
		counts[<-answers]++
	}
	return counts
}

// TestTheLastUseGoesToOnePerson covers two people pressing Join together.
func TestTheLastUseGoesToOnePerson(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	people := []string{
		registerAndSignIn(t, handler, "amina"), registerAndSignIn(t, handler, "juma"),
		registerAndSignIn(t, handler, "neema"),
	}
	for round := range 5 {
		roomID := makeRoom(t, handler, owner, fmt.Sprintf("wageni-%d", round), "private")
		issued := issueInvitation(t, handler, owner, roomID, map[string]any{"maxUses": 1})
		answers := atOnce(people, func(person string) int {
			return call(t, handler, http.MethodPost, "/api/invitations/redeem",
				map[string]any{"token": issued.Token}, person).Code
		})
		inside := 0
		for _, person := range people {
			if canRead(t, handler, person, roomID) {
				inside++
			}
		}
		counted, used := usesOf(t, issued.ID)
		if answers[http.StatusOK] != 1 || answers[http.StatusNotFound] != 2 || inside != 1 || counted != 1 || used != 1 {
			t.Errorf("answers %v, %d inside, %d uses by %d people", answers, inside, counted, used)
		}
	}
}

/*
TestTheLastUseMakesOneAccount covers two people signing up together where an
account needs an invitation. The account and the use of the invitation are one
step, so the second is refused and nothing is left of the attempt.
*/
func TestTheLastUseMakesOneAccount(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	setSetting(t, handler, owner, "registration.policy", "invitation")

	for name, issued := range map[string]issuedInvitation{
		"channel": issueInvitation(t, handler, owner, roomID, map[string]any{"maxUses": 1}),
		"server":  issueServerInvitation(t, handler, owner, map[string]any{"maxUses": 1}),
	} {
		answers := atOnce([]string{"amina-" + name, "juma-" + name}, func(username string) int {
			return tryRegister(t, handler, map[string]any{
				"username": username, "password": testPassword, "invitation": issued.Token,
			})
		})
		var accounts int
		if err := poolForTest.QueryRow(t.Context(),
			"SELECT count(*) FROM users WHERE username LIKE '%-' || $1", name).Scan(&accounts); err != nil {
			t.Fatal(err)
		}
		if answers[http.StatusCreated] != 1 || answers[http.StatusForbidden] != 1 || accounts != 1 {
			t.Errorf("%s: answers %v, %d accounts", name, answers, accounts)
		}
	}
}

// signUpThroughProvider follows a link into a provider and names a new account.
func signUpThroughProvider(t *testing.T, handler http.Handler, next, username string) *httptest.ResponseRecorder {
	t.Helper()
	started := decode(t, mustCall(t, handler, http.MethodGet,
		"/api/auth/oauth/testing/start?next="+url.QueryEscape(next), nil, "", http.StatusOK))
	state, _ := started["state"].(string)
	return finish(t, handler, map[string]any{"handle": callback(t, handler, state), "username": username})
}

/*
TestWhatAProviderSignUpBrings covers what the page somebody came from may be:
the link with something added by whatever it was shared through, one that no
longer works, one with a short code for its secret, and none.
*/
func TestWhatAProviderSignUpBrings(t *testing.T) {
	for name, one := range map[string]struct {
		next    func(issuedInvitation) string
		refusal string
	}{
		"added to":       {next: func(i issuedInvitation) string { return "/invite/" + i.Token + "?fbclid=x#top" }},
		"trailing slash": {next: func(i issuedInvitation) string { return "/invite/" + i.Token + "/" }},
		"dead":           {next: func(issuedInvitation) string { return "/invite/invented" }, refusal: "invitation_unusable"},
		"short code":     {next: func(i issuedInvitation) string { return "/invite/" + i.Code }, refusal: "invitation_required"},
		"none":           {next: func(issuedInvitation) string { return "/files" }, refusal: "invitation_required"},
	} {
		t.Run(name, func(t *testing.T) {
			handler := withProvider(t, newFakeProvider(t, map[string]any{
				"sub": "subject", "email": "amina@example.test", "email_verified": true,
			}))
			owner := completeSetup(t, handler)
			roomID := makeRoom(t, handler, owner, "wageni", "private")
			issued := issueInvitation(t, handler, owner, roomID, map[string]any{"withCode": true})
			setSetting(t, handler, owner, "registration.policy", "invitation")

			recorder := signUpThroughProvider(t, handler, one.next(issued), "amina")
			if one.refusal != "" {
				if recorder.Code != http.StatusForbidden || refusalOf(t, recorder) != one.refusal {
					t.Errorf("answered %d %s", recorder.Code, truncate(recorder.Body.String()))
				}
				return
			}
			if recorder.Code != http.StatusOK {
				t.Fatalf("answered %d %s", recorder.Code, truncate(recorder.Body.String()))
			}
			person, _ := decode(t, recorder)["token"].(string)
			if !canRead(t, handler, person, roomID) {
				t.Error("left outside the channel")
			}
		})
	}
}

// TestAnUnprovedAddressDoesNotMatchAnInvitation covers one meant for a single
// address, brought by somebody whose provider only repeats what they typed.
func TestAnUnprovedAddressDoesNotMatchAnInvitation(t *testing.T) {
	for _, verified := range []bool{true, false} {
		handler := withProvider(t, newFakeProvider(t, map[string]any{
			"sub": "subject", "email": "amina@example.test", "email_verified": verified,
		}))
		owner := completeSetup(t, handler)
		roomID := makeRoom(t, handler, owner, "wageni", "private")
		issued := issueInvitation(t, handler, owner, roomID, map[string]any{"boundTo": "amina@example.test"})

		// Open to all, so the account is made either way.
		recorder := signUpThroughProvider(t, handler, "/invite/"+issued.Token, "amina")
		if recorder.Code != http.StatusOK {
			t.Fatalf("verified %v: answered %d %s", verified, recorder.Code, truncate(recorder.Body.String()))
		}
		person, _ := decode(t, recorder)["token"].(string)
		if canRead(t, handler, person, roomID) != verified {
			t.Errorf("verified %v: let in is %v", verified, !verified)
		}
	}
}

// TestSigningInThroughAProviderDoesNotLetABannedPersonIn covers an account that
// exists already, coming back from the provider with another invitation.
func TestSigningInThroughAProviderDoesNotLetABannedPersonIn(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{
		"sub": "subject", "email": "amina@example.test", "email_verified": true,
	}))
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	first := issueInvitation(t, handler, owner, roomID, nil)
	second := issueInvitation(t, handler, owner, roomID, nil)

	amina, _ := decode(t, signUpThroughProvider(t, handler, "/invite/"+first.Token, "amina"))["token"].(string)
	ban(t, handler, owner, roomID, accountID(t, handler, amina))

	again, _ := decode(t, signUpThroughProvider(t, handler, "/invite/"+second.Token, ""))["token"].(string)
	refusedAlike(t, handler, again, second.Token)
	if canRead(t, handler, again, roomID) {
		t.Error("let back in")
	}
}

/*
withOneConnection makes a request that has a single database connection to
itself, and settings that have to be read again each time they are asked for. A
request that needs a second connection while it holds the first would wait for
ever, so it is given a few seconds.
*/
func withOneConnection(t *testing.T, handler http.Handler, path string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()

	peopleForTest.HoldFormerNames(func(ctx context.Context) time.Duration {
		settingsForTest.Invalidate()
		defer settingsForTest.Invalidate()
		return time.Duration(settingsForTest.Int(ctx, settings.UsernameHoldDays)) * 24 * time.Hour
	})
	for range poolForTest.Stat().MaxConns() - 1 {
		held, err := poolForTest.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

// TestSigningUpNeedsOneConnection keeps many people signing up at once from
// each holding a connection the others are waiting for.
func TestSigningUpNeedsOneConnection(t *testing.T) {
	handler := withProvider(t, newFakeProvider(t, map[string]any{
		"sub": "subject", "email": "juma@example.test", "email_verified": true,
	}))
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	setSetting(t, handler, owner, "registration.policy", "invitation")
	issued := issueInvitation(t, handler, owner, roomID, nil)
	started := decode(t, mustCall(t, handler, http.MethodGet,
		"/api/auth/oauth/testing/start?next=/invite/"+issued.Token, nil, "", http.StatusOK))
	state, _ := started["state"].(string)
	handle := callback(t, handler, state)

	for name, one := range map[string]struct {
		path string
		body map[string]any
		want int
	}{
		"password": {"/api/auth/register", map[string]any{
			"username": "amina", "password": testPassword, "invitation": issued.Token,
		}, http.StatusCreated},
		"provider": {"/api/auth/oauth/finish", map[string]any{
			"handle": handle, "username": "juma",
		}, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := withOneConnection(t, handler, one.path, one.body)
			if recorder.Code != one.want {
				t.Errorf("answered %d %s", recorder.Code, truncate(recorder.Body.String()))
			}
		})
	}
	if counted, people := usesOf(t, issued.ID); counted != 2 || people != 2 {
		t.Errorf("%d uses by %d people, want both let in", counted, people)
	}
}

// TestAnAddressThatIsNotOneIsSaidPlainly covers a mistake somebody can correct.
func TestAnAddressThatIsNotOneIsSaidPlainly(t *testing.T) {
	handler := newTestAPI(t)
	recorder := call(t, handler, http.MethodPost, "/api/auth/register",
		map[string]any{"username": "amina", "password": testPassword, "email": "amina"}, "")
	if recorder.Code != http.StatusBadRequest ||
		decode(t, recorder)["message"] != "that does not look like an email address" {
		t.Errorf("answered %d %s", recorder.Code, truncate(recorder.Body.String()))
	}
}
