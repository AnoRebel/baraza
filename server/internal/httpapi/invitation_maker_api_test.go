package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/invitations"
)

// listedInvitation is a row of either list.
type listedInvitation struct {
	ID           string `json:"id"`
	Usable       bool   `json:"usable"`
	MakerStopped bool   `json:"makerStopped"`
}

func listInvitations(t *testing.T, handler http.Handler, path, token string) []listedInvitation {
	t.Helper()
	var listed []listedInvitation
	recorder := mustCall(t, handler, http.MethodGet, path, nil, token, http.StatusOK)
	if err := json.Unmarshal(recorder.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	return listed
}

// memberMay sets what the Member role says, in one channel or for the baraza.
func memberMay(t *testing.T, handler http.Handler, admin, permission, roomID string, granted bool) {
	t.Helper()
	body := map[string]any{"permission": permission, "granted": granted}
	if roomID != "" {
		body["channel"] = roomID
	}
	mustCall(t, handler, http.MethodPut,
		"/api/admin/roles/"+roleNamed(t, handler, admin, "Member")+"/permissions", body, admin, http.StatusNoContent)
}

func suspend(t *testing.T, handler http.Handler, admin, userID string) {
	t.Helper()
	mustCall(t, handler, http.MethodPost, "/api/admin/users/"+userID+"/suspend",
		map[string]any{"reason": "matusi"}, admin, http.StatusNoContent)
}

/*
TestAnInvitationStopsWithItsMaker: one works only while whoever made it may
still let people in, however it is used, and works again once they may.
*/
func TestAnInvitationStopsWithItsMaker(t *testing.T) {
	lift := func(t *testing.T, handler http.Handler, admin, _, maker string) {
		mustCall(t, handler, http.MethodDelete, "/api/admin/users/"+maker+"/suspend", nil, admin, http.StatusNoContent)
	}
	suspended := func(t *testing.T, handler http.Handler, admin, _, maker string) {
		suspend(t, handler, admin, maker)
	}
	backIn := func(t *testing.T, handler http.Handler, admin, roomID string) {
		way := issueInvitation(t, handler, admin, roomID, nil)
		if code := redeem(t, handler, signIn(t, handler, "amina", testPassword),
			map[string]any{"token": way.Token}); code != http.StatusOK {
			t.Fatalf("the maker came back in: %d", code)
		}
		mustCall(t, handler, http.MethodDelete, "/api/invitations/"+way.ID, nil, admin, http.StatusNoContent)
	}
	for name, one := range map[string]struct {
		baraza        bool
		stop, restore func(t *testing.T, handler http.Handler, admin, roomID, maker string)
	}{
		"suspended, for a channel":  {false, suspended, lift},
		"suspended, for the baraza": {true, suspended, lift},
		"banned from the channel": {
			false,
			func(t *testing.T, handler http.Handler, admin, roomID, maker string) {
				ban(t, handler, admin, roomID, maker)
			},
			func(t *testing.T, handler http.Handler, admin, roomID, maker string) {
				mustCall(t, handler, http.MethodDelete,
					"/api/rooms/"+roomID+"/bans/"+maker, nil, admin, http.StatusNoContent)
				backIn(t, handler, admin, roomID)
			},
		},
		"removed from the channel": {
			false,
			func(t *testing.T, handler http.Handler, admin, roomID, maker string) {
				mustCall(t, handler, http.MethodDelete,
					"/api/rooms/"+roomID+"/members/"+maker, nil, admin, http.StatusNoContent)
			},
			func(t *testing.T, handler http.Handler, admin, roomID, _ string) {
				backIn(t, handler, admin, roomID)
			},
		},
		"may not invite to the channel": {
			false,
			func(t *testing.T, handler http.Handler, admin, roomID, _ string) {
				memberMay(t, handler, admin, "channel.invite", roomID, false)
			},
			func(t *testing.T, handler http.Handler, admin, roomID, _ string) {
				memberMay(t, handler, admin, "channel.invite", roomID, true)
			},
		},
		"may not invite to the baraza": {
			true,
			func(t *testing.T, handler http.Handler, admin, _, _ string) {
				memberMay(t, handler, admin, "user.invite", "", false)
			},
			func(t *testing.T, handler http.Handler, admin, _, _ string) {
				memberMay(t, handler, admin, "user.invite", "", true)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			handler := newTestAPI(t)
			owner := completeSetup(t, handler)
			setSetting(t, handler, owner, "registration.policy", "open")
			maker := registerAndSignIn(t, handler, "amina")
			makerID := accountID(t, handler, maker)
			guest := registerAndSignIn(t, handler, "juma")

			roomID, path := "", "/api/admin/invitations"
			var others, issued issuedInvitation
			if one.baraza {
				memberMay(t, handler, owner, "user.invite", "", true)
				others = issueServerInvitation(t, handler, owner, nil)
				issued = issueServerInvitation(t, handler, maker, nil)
			} else {
				roomID = makeRoom(t, handler, owner, "wageni", "private")
				path = "/api/rooms/" + roomID + "/invitations"
				others = issueInvitation(t, handler, owner, roomID, nil)
				redeem(t, handler, maker, map[string]any{"token": others.Token})
				issued = issueInvitation(t, handler, maker, roomID, nil)
			}
			setSetting(t, handler, owner, "registration.policy", "invitation")
			signUp := map[string]any{"username": "neema", "password": testPassword, "invitation": issued.Token}

			one.stop(t, handler, owner, roomID, makerID)
			refusedAlike(t, handler, guest, issued.Token)
			refused := call(t, handler, http.MethodPost, "/api/auth/register", signUp, "")
			if refused.Code != http.StatusForbidden || refusalOf(t, refused) != "invitation_unusable" {
				t.Errorf("signing up answered %d %s", refused.Code, truncate(refused.Body.String()))
			}
			// Newer than the other, and below it, since that one works.
			listed := listInvitations(t, handler, path, owner)
			if len(listed) != 2 || listed[0] != (listedInvitation{others.ID, true, false}) ||
				listed[1] != (listedInvitation{issued.ID, false, true}) {
				t.Errorf("listed as %+v", listed)
			}

			one.restore(t, handler, owner, roomID, makerID)
			if listed := listInvitations(t, handler, path, owner); !listed[0].Usable || listed[0].MakerStopped {
				t.Errorf("listed as %+v once they may again", listed)
			}
			if code := redeem(t, handler, guest, map[string]any{"token": issued.Token}); code != http.StatusOK {
				t.Errorf("redeeming once they may again returned %d", code)
			}
			mustCall(t, handler, http.MethodPost, "/api/auth/register", signUp, "", http.StatusCreated)

			// Stopped is not cancelled, which can still be done.
			one.stop(t, handler, owner, roomID, makerID)
			mustCall(t, handler, http.MethodDelete, "/api/invitations/"+issued.ID, nil, owner, http.StatusNoContent)
			for _, each := range listInvitations(t, handler, path, owner) {
				if each.MakerStopped {
					t.Error("a cancelled one is still said to have stopped with its maker")
				}
			}
			one.restore(t, handler, owner, roomID, makerID)
			refusedAlike(t, handler, owner, issued.Token)
		})
	}
}

/*
TestAnInvitationOutlastsItsMakerLeaving: whoever left is judged by what they
could do there, and an account that was closed has nothing to be judged by.
*/
func TestAnInvitationOutlastsItsMakerLeaving(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	guest := registerAndSignIn(t, handler, "juma")
	works := func(when, token string, want int) {
		t.Helper()
		if code := look(t, handler, guest, map[string]any{"token": token}).Code; code != want {
			t.Errorf("%s: %d, want %d", when, code, want)
		}
	}

	// Allowed by a role in this channel only.
	memberMay(t, handler, owner, "channel.invite", "", false)
	way := issueInvitation(t, handler, owner, roomID, nil)
	leaver := registerAndSignIn(t, handler, "amina")
	redeem(t, handler, leaver, map[string]any{"token": way.Token})
	grantInChannel(t, handler, owner, leaver, roomID, "channel.invite")
	byLeaver := issueInvitation(t, handler, leaver, roomID, nil)
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/leave", nil, leaver, http.StatusNoContent)
	works("left", byLeaver.Token, http.StatusOK)
	if _, err := poolForTest.Exec(t.Context(),
		"DELETE FROM role_permissions WHERE scope_id = $1", roomID); err != nil {
		t.Fatal(err)
	}
	works("left, and the right taken away", byLeaver.Token, http.StatusNotFound)

	// An administrator is not held to what members may do.
	promoted := registerAndSignIn(t, handler, "chausiku")
	redeem(t, handler, promoted, map[string]any{"token": way.Token})
	mustCall(t, handler, http.MethodPost,
		"/api/admin/roles/"+roleNamed(t, handler, owner, "Administrator")+"/members",
		map[string]string{"user": accountID(t, handler, promoted)}, owner, http.StatusNoContent)
	withdraw(t, handler, owner, "channel.invite", roomID)
	byPromoted := issueInvitation(t, handler, promoted, roomID, nil)
	works("made by an administrator", byPromoted.Token, http.StatusOK)

	// A suspension that has run out is none.
	promotedID := accountID(t, handler, promoted)
	suspend(t, handler, owner, promotedID)
	works("suspended", byPromoted.Token, http.StatusNotFound)
	if _, err := poolForTest.Exec(t.Context(),
		"UPDATE users SET suspended_until = now() - interval '1 minute' WHERE id = $1", promotedID); err != nil {
		t.Fatal(err)
	}
	works("suspended until a minute ago", byPromoted.Token, http.StatusOK)

	if _, err := poolForTest.Exec(t.Context(), "DELETE FROM users WHERE id = $1", promotedID); err != nil {
		t.Fatal(err)
	}
	works("their account is closed", byPromoted.Token, http.StatusOK)
	if code := redeem(t, handler, guest, map[string]any{"token": byPromoted.Token}); code != http.StatusOK {
		t.Errorf("redeeming one whose maker closed their account returned %d", code)
	}
}

// Only how somebody went last counts, whoever they are to the channel, and what
// they made for the baraza is not the channel's to stop.
func TestAnInvitationStopsOnlyIfItsMakerWasPutOut(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "public")
	guest := registerAndSignIn(t, handler, "juma")
	maker := registerAndSignIn(t, handler, "amina")
	makerID := accountID(t, handler, maker)
	memberMay(t, handler, owner, "user.invite", "", true)

	room := "/api/rooms/" + roomID
	join := func() { mustCall(t, handler, http.MethodPost, room+"/join", nil, maker, http.StatusOK) }
	leave := func() { mustCall(t, handler, http.MethodPost, room+"/leave", nil, maker, http.StatusNoContent) }
	remove := func() {
		mustCall(t, handler, http.MethodDelete, room+"/members/"+makerID, nil, owner, http.StatusNoContent)
	}
	lift := func() {
		mustCall(t, handler, http.MethodDelete, room+"/bans/"+makerID, nil, owner, http.StatusNoContent)
	}
	join()
	issued := issueInvitation(t, handler, maker, roomID, nil)
	toBaraza := issueServerInvitation(t, handler, maker, nil)
	for _, step := range []struct {
		name  string
		do    func()
		works bool
	}{
		{"left", leave, true},
		{"back in", join, true},
		{"removed", remove, false},
		{"back in after a removal", join, true},
		{"left after a removal", leave, true},
		{"banned once gone, and the ban lifted", func() { ban(t, handler, owner, roomID, makerID); lift() }, true},
		{"banned, and the ban lifted", func() { join(); ban(t, handler, owner, roomID, makerID); lift() }, false},
		{"back in after a ban", join, true},
	} {
		step.do()
		for who, token := range map[string]string{"a guest": guest, "its maker": maker} {
			// Somebody who left may use their own way back, and one put out may not.
			got := look(t, handler, token, map[string]any{"token": issued.Token}).Code == http.StatusOK
			if got != step.works {
				t.Errorf("%s: works for %s: %v, want %v", step.name, who, got, step.works)
			}
		}
		if code := look(t, handler, guest, map[string]any{"token": toBaraza.Token}).Code; code != http.StatusOK {
			t.Errorf("%s: the one to the baraza answered %d", step.name, code)
		}
	}
}

// TestAUseAsksAboutTheMakerAgain covers a suspension between looking at an
// invitation and using it: the use asks for itself, and leaves nothing behind.
func TestAUseAsksAboutTheMakerAgain(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "public")
	maker := registerAndSignIn(t, handler, "amina")
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/join", nil, maker, http.StatusOK)
	issued := issueInvitation(t, handler, maker, roomID, nil)
	guest, err := uuid.Parse(accountID(t, handler, registerAndSignIn(t, handler, "juma")))
	if err != nil {
		t.Fatal(err)
	}

	service := invitations.NewService(poolForTest)
	seen, _, err := service.Look(t.Context(), issued.Token, false, guest, "")
	if err != nil {
		t.Fatal(err)
	}
	suspend(t, handler, owner, accountID(t, handler, maker))
	err = service.Redeem(t.Context(), poolForTest, seen, guest,
		func(context.Context, *dbgen.Queries, uuid.UUID) error {
			t.Error("let in")
			return nil
		})
	if !errors.Is(err, invitations.ErrNotUsable) {
		t.Errorf("using it answered %v", err)
	}
	if counted, people := usesOf(t, issued.ID); counted != 0 || people != 0 {
		t.Errorf("%d uses by %d people", counted, people)
	}
}

/*
TestAnApplicationsInvitationFollowsItsGrant: an application is judged by what it
was approved for, in the channels it was given, and never by its account's roles.
*/
func TestAnApplicationsInvitationFollowsItsGrant(t *testing.T) {
	for name, baraza := range map[string]bool{"for a channel": false, "for the baraza": true} {
		t.Run(name, func(t *testing.T) {
			handler := newTestAPI(t)
			owner := completeSetup(t, handler)
			guest := registerAndSignIn(t, handler, "juma")
			roomID := makeRoom(t, handler, owner, "wageni", "private")
			elsewhere := makeRoom(t, handler, owner, "wengine", "private")

			permissions, path := []string{"channel.invite", "channel.post"}, "/api/rooms/"+roomID+"/invitations"
			if baraza {
				permissions, path = []string{"channel.post", "user.invite"}, "/api/admin/invitations"
			}
			app := registerApp(t, handler, owner, permissions...)
			appID, _ := app["id"].(string)
			credential := approveApp(t, handler, owner, appID, permissions, roomID)
			var issued issuedInvitation
			if err := json.Unmarshal(mustCall(t, handler, http.MethodPost, path, nil, credential,
				http.StatusCreated).Body.Bytes(), &issued); err != nil {
				t.Fatal(err)
			}

			check := func(when string, works bool) {
				t.Helper()
				want := http.StatusNotFound
				if works {
					want = http.StatusOK
				}
				if code := look(t, handler, guest, map[string]any{"token": issued.Token}).Code; code != want {
					t.Errorf("%s: looking returned %d, want %d", when, code, want)
				}
				if listed := listInvitations(t, handler, path, owner); len(listed) != 1 ||
					listed[0] != (listedInvitation{issued.ID, works, !works}) {
					t.Errorf("%s: listed as %+v", when, listed)
				}
			}
			change := func(statement string, arguments ...any) {
				t.Helper()
				if _, err := poolForTest.Exec(t.Context(), statement, arguments...); err != nil {
					t.Fatal(err)
				}
			}

			check("approved", true)
			if !baraza {
				channels := func(id string) {
					mustCall(t, handler, http.MethodPut, "/api/admin/applications/"+appID+"/channels",
						map[string]any{"channels": []string{id}}, owner, http.StatusOK)
				}
				channels(elsewhere)
				check("given another channel instead", false)
				channels(roomID)
				check("given its channel back", true)
			}

			// What its account may do through a role is not its own.
			change(`INSERT INTO user_roles (user_id, role_id)
				SELECT a.account_id, r.id FROM applications a, roles r WHERE a.id = $1 AND r.name = 'Administrator'`, appID)
			change(`UPDATE applications SET granted_permissions = '{channel.post}' WHERE id = $1`, appID)
			check("without the right, and with an administrator's role", false)
			change(`UPDATE applications SET granted_permissions = $2 WHERE id = $1`, appID, permissions)
			check("with the right again", true)

			change(`UPDATE applications SET state = 'registered' WHERE id = $1`, appID)
			check("no longer approved", false)
			change(`UPDATE applications SET state = 'approved' WHERE id = $1`, appID)
			if code := redeem(t, handler, guest, map[string]any{"token": issued.Token}); code != http.StatusOK {
				t.Errorf("redeeming returned %d", code)
			}

			guest = registerAndSignIn(t, handler, "amina")
			mustCall(t, handler, http.MethodPost, "/api/admin/applications/"+appID+"/remove",
				map[string]any{"content": "retain"}, owner, http.StatusOK)
			check("removed", false)
		})
	}
}

// Somebody who is a member may be one whatever is kept of an earlier removal: a
// restored backup, or another version of the server beside this one, may bring
// them back without taking it away.
func TestAnOldRemovalStopsNothingOfAMember(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "wageni", "private")
	issued := issueInvitation(t, handler, owner, roomID, nil)
	if _, err := poolForTest.Exec(t.Context(),
		"INSERT INTO room_removals (room_id, user_id) SELECT room_id, user_id FROM room_members WHERE room_id = $1",
		roomID); err != nil {
		t.Fatal(err)
	}
	amina := registerAndSignIn(t, handler, "amina")
	if code := look(t, handler, amina, map[string]any{"token": issued.Token}).Code; code != http.StatusOK {
		t.Errorf("answered %d", code)
	}
}
