package api

import (
	"net/http"
	"slices"
	"testing"
)

// What somebody wrote for one baraza, sent when another is in use, however that
// came about.
func TestWhatIsForOneBarazaGoesToNoOther(t *testing.T) {
	const asha, elsewhere = "asha@one.test", "asha@two.test"
	first, _, _, s := aKeptMachine(t)
	second := newBaraza(t)
	theirs := []Request{
		{Method: http.MethodPost, Path: "/api/rooms/r/messages", As: asha},
		{Method: http.MethodPost, Path: "/api/rooms/r/read", As: asha},
		{Method: http.MethodPut, Path: "/api/me/preferences/chats", As: asha},
		{Method: http.MethodPut, Path: "/api/uploads/u/pieces/0", As: asha},
		{Method: http.MethodGet, Path: "/api/rooms", As: asha},
		// Begun as somebody, and sent once nobody is known to be here.
		{Method: http.MethodPost, Path: "/api/rooms/r/messages"},
		{Method: http.MethodPost, Path: "/api/rooms/r/read"},
		{Method: http.MethodPut, Path: "/api/me/preferences/chats"},
		{Method: http.MethodPut, Path: "/api/uploads/u/pieces/0"},
	}
	sent := func(b *aBaraza, wanted bool) {
		t.Helper()
		for _, request := range theirs {
			b.change(func() { b.asked = nil })
			answer, err := s.Send(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			b.change(func() {
				if got := len(b.asked) > 0; got != wanted {
					t.Errorf("%s %s as %q: sent is %v, answered %d", request.Method, request.Path, request.As, got, answer.Status)
				}
			})
			// What a server says too, and which keeps a message waiting.
			if !wanted && answer.Status != http.StatusPreconditionFailed {
				t.Errorf("%s: answered %d", request.Path, answer.Status)
			}
		}
	}

	mustUse(t, s, second.URL)
	sent(second, false)
	second.signIn(t, s, "second", elsewhere)
	sent(second, false)

	mustUse(t, s, first.URL)
	theirs = slices.DeleteFunc(theirs, func(r Request) bool { return r.As == "" })
	sent(first, true)

	if err := s.ForgetServer(first.URL); err != nil {
		t.Fatal(err)
	}
	sent(second, false)
	done(t, s)
}

// Asking who is here, signing in and out, and what a guest of a call does, are
// nobody's in particular.
func TestSomeThingsAreSentForAnybody(t *testing.T) {
	baraza, _, _, s := aKeptMachine(t)
	for _, request := range []Request{
		{Method: http.MethodGet, Path: "/api/me", As: "juma@one.test"},
		{Method: http.MethodPost, Path: "/api/auth/signin", As: "juma@one.test"},
		{Method: http.MethodPost, Path: "/api/setup"},
		{Method: http.MethodPost, Path: "/api/rooms/r/call/join"},
		{Method: http.MethodPost, Path: "/api/auth/signout", As: "juma@one.test"},
	} {
		baraza.change(func() { baraza.asked = nil })
		if _, err := s.Send(t.Context(), request); err != nil {
			t.Fatal(err)
		}
		baraza.change(func() {
			if len(baraza.asked) == 0 {
				t.Errorf("%s was not sent", request.Path)
			}
		})
	}
	done(t, s)
}

// Going to another baraza is not signing out of this one, whichever of the two
// is heard of first.
func TestGoingElsewhereForgetsNobody(t *testing.T) {
	first, _, _, s := aKeptMachine(t)
	s.SignedOut("asha@one.test")
	mustUse(t, s, newBaraza(t).URL)
	s.SignedOut("asha@one.test")
	if who := s.signedInTo(first.URL); who != "asha@one.test" {
		t.Errorf("at the first is %q", who)
	}
	// Over by itself, it is.
	mustUse(t, s, first.URL)
	first.change(func() { delete(first.who, "first") })
	mustSend(t, s, "/api/me")
	s.SignedOut("asha@one.test")
	if who := s.signedInTo(first.URL); who != "" {
		t.Errorf("their session over, there is still %q", who)
	}
	done(t, s)
}
