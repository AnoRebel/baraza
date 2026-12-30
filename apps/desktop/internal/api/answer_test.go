package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
)

/*
Answering, marking as read and declining from a notification, which may be
about another baraza than the one on screen, and may be pressed long after.
*/

// A baraza that records what reaches it, and drops or refuses as told.
type barazaStub struct {
	*httptest.Server
	mu    sync.Mutex
	asked []string
	sent  []map[string]string
	// The session the last request came with.
	session string
	drop    int
	code    int
	// What it answers with, in place of a message.
	says string
	// Who /api/me says is asking, by the session they ask with.
	who       map[string]string
	refusesMe int
	// What happens while a request is being answered.
	meanwhile func()
}

func newBarazaStub(t *testing.T) *barazaStub {
	t.Helper()
	stub := &barazaStub{code: http.StatusCreated}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stub.mu.Lock()
		meanwhile := stub.meanwhile
		stub.mu.Unlock()
		if meanwhile != nil && r.URL.Path != "/api/auth/signout" {
			meanwhile()
		}
		stub.mu.Lock()
		defer stub.mu.Unlock()
		if cookie, _ := r.Cookie("baraza_session"); cookie != nil {
			stub.session = cookie.Value
		}
		if r.URL.Path == "/api/me" && stub.refusesMe != 0 {
			w.WriteHeader(stub.refusesMe)
			return
		}
		if r.URL.Path == "/api/me" {
			_ = json.NewEncoder(w).Encode(map[string]string{"address": stub.who[stub.session]})
			return
		}
		body := map[string]string{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		stub.asked = append(stub.asked, r.Method+" "+r.URL.Path)
		stub.sent = append(stub.sent, body)
		if stub.drop > 0 {
			stub.drop--
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(stub.code)
		switch {
		case stub.says != "":
			_, _ = w.Write([]byte(stub.says))
		case stub.code < 300:
			_, _ = w.Write([]byte(`{"id":"$answer","sequence":7,"sender":"me@first.test"}`))
		default:
			_, _ = w.Write([]byte(`{"message":"words of another baraza"}`))
		}
	}))
	t.Cleanup(stub.Close)
	return stub
}

// does sets how many requests are dropped, and what the rest are told, and
// forgets what came before.
func (b *barazaStub) does(drop, code int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.drop, b.code, b.asked, b.sent = drop, code, nil, nil
}

func (b *barazaStub) before(meanwhile func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.meanwhile = meanwhile
}

// signs gives the application a session here, as signing in does.
func (b *barazaStub) signs(t *testing.T, s *Service, session, who string) {
	t.Helper()
	b.mu.Lock()
	if b.who == nil {
		b.who = map[string]string{}
	}
	b.who[session] = who
	b.mu.Unlock()
	address, err := url.Parse(b.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.clients[b.URL].Jar.SetCookies(address, []*http.Cookie{{Name: "baraza_session", Value: session, Path: "/"}})
}

// signedInAt is one person signed in to one baraza, and a message there.
func signedInAt(t *testing.T, s *Service, stub *barazaStub) Target {
	t.Helper()
	if _, err := s.UseServer(stub.URL); err != nil {
		t.Fatal(err)
	}
	stub.signs(t, s, "mine", "me@first.test")
	s.SignedInAs("me@first.test", "")
	return Target{Server: stub.URL, Room: "room-1", Message: "$m/1", Who: "me@first.test"}
}

// got is what reached it, the requests and their bodies.
func (b *barazaStub) got() ([]string, []map[string]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.asked), slices.Clone(b.sent)
}

// Signed in to one baraza, and then to another, which is the one on screen.
func signedInToBoth(t *testing.T) (*Service, *barazaStub, *barazaStub, Target) {
	t.Helper()
	service, first, second := New(), newBarazaStub(t), newBarazaStub(t)
	for _, step := range []struct{ server, who string }{
		{first.URL, "me@first.test"}, {second.URL, "me@second.test"},
	} {
		if _, err := service.UseServer(step.server); err != nil {
			t.Fatal(err)
		}
		service.SignedInAs(step.who, "")
	}
	return service, first, second, Target{
		Server: first.URL, Room: "room-1", Message: "$m/1", Who: "me@first.test",
	}
}

func TestAnAnswerGoesToTheBarazaItsNotificationCameFrom(t *testing.T) {
	service, first, second, target := signedInToBoth(t)

	if err := service.Answer(context.Background(), target, "on my way"); err != nil {
		t.Fatal(err)
	}
	asked, sent := first.got()
	onScreen, _ := second.got()
	if !slices.Equal(asked, []string{"POST /api/rooms/room-1/messages/$m/1/answer"}) || len(onScreen) != 0 {
		t.Fatalf("the first was asked %v, and the one on screen %v", asked, onScreen)
	}
	if sent[0]["body"] != "on my way" || sent[0]["clientToken"] == "" {
		t.Errorf("what was sent is %v", sent[0])
	}
}

func TestADroppedAnswerIsSentOnceMoreWithTheSameToken(t *testing.T) {
	service, first, _, target := signedInToBoth(t)

	first.does(1, http.StatusCreated)
	if err := service.Answer(context.Background(), target, "yes"); err != nil {
		t.Fatalf("the second try: %v", err)
	}
	if _, sent := first.got(); len(sent) != 2 || sent[0]["clientToken"] != sent[1]["clientToken"] {
		t.Errorf("what was sent is %v", sent)
	}

	first.does(5, http.StatusCreated)
	err := service.Answer(context.Background(), target, "yes")
	if _, sent := first.got(); !errors.Is(err, ErrMaybeSent) || len(sent) != 2 {
		t.Errorf("dropped every time, it tried %d times and said %v", len(sent), err)
	}
}

func TestARefusedAnswerIsNotSentAgain(t *testing.T) {
	service, first, _, target := signedInToBoth(t)

	// 404 is also what a baraza too old to know of answering says.
	for code, maybe := range map[int]bool{
		http.StatusNotFound: false, http.StatusConflict: false,
		// Given up on, by the baraza or by something in between.
		http.StatusInternalServerError: true, http.StatusGatewayTimeout: true,
	} {
		first.does(0, code)
		err := service.Answer(context.Background(), target, "yes")
		if _, sent := first.got(); err == nil || errors.Is(err, ErrMaybeSent) != maybe || len(sent) != 1 {
			t.Errorf("%d: it tried %d times and said %v", code, len(sent), err)
		}
		if err != nil && strings.Contains(err.Error(), "words of another baraza") {
			t.Errorf("%d: it repeats what the baraza said: %v", code, err)
		}
	}
}

/*
Where another baraza hosts the conversation a second try would post twice, and
a lost connection says nothing about whether the first arrived.
*/
func TestAnAnswerHostedElsewhereIsTriedOnce(t *testing.T) {
	service, first, _, target := signedInToBoth(t)
	target.HostedElsewhere = true

	first.does(5, http.StatusCreated)
	err := service.Answer(context.Background(), target, "yes")
	if _, sent := first.got(); !errors.Is(err, ErrMaybeSent) || len(sent) != 1 {
		t.Errorf("dropped, it tried %d times and said %v", len(sent), err)
	}

	first.does(0, http.StatusBadGateway)
	if err := service.Answer(context.Background(), target, "yes"); !errors.Is(err, ErrMaybeSent) {
		t.Errorf("given up on by something in between, it said %v", err)
	}

	// Refused by the hosting baraza, or not heard from in time: both are this.
	first.does(0, http.StatusConflict)
	if err := service.Answer(context.Background(), target, "yes"); !errors.Is(err, ErrMaybeSent) {
		t.Errorf("not taken by the hosting baraza, it said %v", err)
	}

	first.does(0, http.StatusNotFound)
	if err := service.Answer(context.Background(), target, "yes"); err == nil || errors.Is(err, ErrMaybeSent) {
		t.Errorf("refused, it said %v", err)
	}

	// Never reached, so certainly not sent.
	first.Close()
	if err := service.Answer(context.Background(), target, "yes"); err == nil || errors.Is(err, ErrMaybeSent) {
		t.Errorf("with nothing listening, it said %v", err)
	}
}

// Something in between may say yes to anything, such as the page a hotel's
// network asks people to sign in on.
func TestOnlyAMessageSaysThatAnAnswerWasSent(t *testing.T) {
	service, first, _, target := signedInToBoth(t)
	for _, c := range []struct {
		code int
		says string
	}{
		{http.StatusOK, `{"id":"$answer"}`}, {http.StatusCreated, "<html>Welcome</html>"},
		{http.StatusCreated, "{}"}, {http.StatusNoContent, ""},
	} {
		first.does(0, c.code)
		first.says = c.says
		if err := service.Answer(context.Background(), target, "yes"); !errors.Is(err, ErrMaybeSent) {
			t.Errorf("%d with %q was taken for %v", c.code, c.says, err)
		}
	}
}

// The first try may have arrived, whatever becomes of the second.
func TestALostTryIsNotForgottenWhenTheNextIsRefused(t *testing.T) {
	service, first, _, target := signedInToBoth(t)
	first.does(1, http.StatusForbidden)
	if err := service.Answer(context.Background(), target, "yes"); !errors.Is(err, ErrMaybeSent) {
		t.Errorf("it said %v", err)
	}
}

/*
The session goes with the person, in one step. Somebody else may sign in to the
same baraza at any moment, and their session is there before anybody has said
whose it is.
*/
func TestAnAnswerGoesWithTheSessionOfWhoeverWroteIt(t *testing.T) {
	stub := newBarazaStub(t)
	service := New()
	target := signedInAt(t, service, stub)
	ctx := context.Background()

	// While the first try is lost.
	stub.does(1, http.StatusCreated)
	stub.before(func() { stub.signs(t, service, "theirs", "other@first.test") })
	err := service.Answer(ctx, target, "yes")
	if asked, _ := stub.got(); !errors.Is(err, ErrMaybeSent) || len(asked) != 1 {
		t.Errorf("it was asked %v and said %v", asked, err)
	}

	// Theirs is there now, and nobody has said so yet.
	stub.before(nil)
	stub.does(0, http.StatusCreated)
	err = service.Answer(ctx, target, "yes")
	if asked, _ := stub.got(); !errors.Is(err, ErrNotSignedIn) || len(asked) != 0 {
		t.Errorf("it was asked %v and said %v", asked, err)
	}

	// The same person with a new session, as after a change to their account.
	stub.signs(t, service, "mine-again", "me@first.test")
	if err := service.Answer(ctx, target, "yes"); err != nil || stub.session != "mine-again" {
		t.Errorf("with a new session, %q: %v", stub.session, err)
	}
}

// Only as the person the notification was for.
func TestNothingIsSentAsAnybodyElse(t *testing.T) {
	for name, change := range map[string]func(*Service, string){
		"signed out": func(s *Service, _ string) { s.SignedOut("") },
		"signed in as somebody else": func(s *Service, _ string) {
			s.SignedOut("")
			s.SignedInAs("other@first.test", "")
		},
		"removed": func(s *Service, server string) { _ = s.ForgetServer(server) },
	} {
		service, first, _, target := signedInToBoth(t)
		if _, err := service.UseServer(first.URL); err != nil {
			t.Fatal(err)
		}
		change(service, first.URL)

		ctx := context.Background()
		for what, err := range map[string]error{
			"answering": service.Answer(ctx, target, "yes"),
			"seen":      service.Seen(ctx, target),
			"declining": service.Decline(ctx, target),
		} {
			if !errors.Is(err, ErrNotSignedIn) {
				t.Errorf("%s, %s: %v", name, what, err)
			}
		}
		if asked, _ := first.got(); len(asked) != 0 {
			t.Errorf("%s: it was asked %v", name, asked)
		}
	}

	// A notification that names nobody is nobody's to act on.
	service, first, _, target := signedInToBoth(t)
	target.Who = ""
	err := service.Answer(context.Background(), target, "yes")
	if asked, _ := first.got(); !errors.Is(err, ErrNotSignedIn) || len(asked) != 0 {
		t.Errorf("naming nobody, it was asked %v and said %v", asked, err)
	}
}

func TestMarkingAsReadAndDecliningNameWhatTheyAreAbout(t *testing.T) {
	service, first, second, target := signedInToBoth(t)
	first.does(0, http.StatusNoContent)

	if err := service.Seen(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if err := service.Decline(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /api/rooms/room-1/messages/$m/1/seen", "POST /api/rooms/room-1/call/decline"}
	asked, _ := first.got()
	if onScreen, _ := second.got(); !slices.Equal(asked, want) || len(onScreen) != 0 {
		t.Errorf("the first was asked %v, and the one on screen %v", asked, onScreen)
	}

	first.does(0, http.StatusNotFound)
	if service.Seen(context.Background(), target) == nil || service.Decline(context.Background(), target) == nil {
		t.Error("a refusal was taken for an answer")
	}
}

// What the notification about it says, in both cases, in the language given.
func TestWhatIsSaidOfAnAnswerNotSent(t *testing.T) {
	service := New()
	for _, c := range []struct {
		err         error
		title, body string
	}{
		{ErrNotSignedIn, "Your reply wasn't sent", "Open the conversation to try again"},
		{ErrMaybeSent, "Your reply may not have been sent", "Check the conversation"},
		{ErrSignedOut, "Your reply wasn't sent", "You are signed out"},
		{errors.Join(ErrMaybeSent, ErrSignedOut), "Your reply may not have been sent", "You are signed out"},
	} {
		if title, body := NotSent(service, c.err); title != c.title || body != c.body {
			t.Errorf("%v: it says %q, %q", c.err, title, body)
		}
	}
	service.UseBannerWords(BannerWords{ReplyNotSent: "Jibu lako halijatumwa"})
	if title, _ := NotSent(service, ErrNotSignedIn); title != "Jibu lako halijatumwa" {
		t.Errorf("in Swahili it says %q", title)
	}
}

// What a live notice becomes: what is offered, and what acting on it needs.
func TestAMessageBannerSaysWhatCanBeDone(t *testing.T) {
	message := func(room string, thread any) []byte {
		return messageFrame("amina@example.test", "Are you around?", func(f map[string]any) {
			f["room"] = room
			if thread != nil {
				f["payload"].(map[string]any)["threadRoot"] = thread
			}
		})
	}
	target := Target{Room: "room-1", Message: "evt-1", Who: "me@example.test"}
	inThread, elsewhere := target, target
	inThread.Thread = "$root"
	elsewhere.HostedElsewhere = true

	for name, c := range map[string]struct {
		frame   []byte
		who     string
		private bool
		kind    Kind
		target  Target
	}{
		"hosted here":           {message("general@Example.test", nil), "me@example.test", false, KindMessage, target},
		"in a thread":           {message("general@example.test", "$root"), "me@example.test", false, KindMessage, inThread},
		"hosted elsewhere":      {message("shared@other.test", nil), "me@example.test", false, KindMessage, elsewhere},
		"not said where":        {messageFrame("amina@example.test", "Hello", nil), "me@example.test", false, KindMessage, elsewhere},
		"with its words hidden": {message("general@example.test", nil), "me@example.test", true, KindPlain, target},
		"nobody signed in": {message("general@example.test", nil), "", false, KindPlain,
			Target{Room: "room-1", Message: "evt-1", HostedElsewhere: true}},
	} {
		bridge, spy := bridgeWith(t, c.who)
		hide(bridge.service, c.who, c.private)
		bridge.notify("", c.frame)
		if spy.count() != 1 || spy.shown[0].kind != c.kind || spy.shown[0].target != c.target {
			t.Errorf("%s: it became %+v", name, spy.shown)
		}
	}
}

/*
A call can be declined with message text hidden, since its notification names
the caller either way. Not an invitation to a merged call, which there is
nobody to tell about, nor a reminder.
*/
func TestOnlyACallCanBeDeclined(t *testing.T) {
	bridge, spy := bridgeWith(t, "")
	if _, err := bridge.service.UseServer("https://a.example"); err != nil {
		t.Fatal(err)
	}
	bridge.service.SignedInAs("me@a.example", "")
	hide(bridge.service, "me@a.example", true)
	from := map[string]any{"username": "amina"}
	for _, frame := range []map[string]any{
		{"type": "call.ring", "roomId": "room-7", "payload": map[string]any{"call": "c1", "kind": "direct", "from": from}},
		{"type": "call.ring", "payload": map[string]any{"call": "c2", "kind": "conference", "from": from}},
		{"type": "event.reminder", "roomId": "room-9", "payload": map[string]any{"title": "Go meetup"}},
	} {
		raw, _ := json.Marshal(frame)
		bridge.notify("https://a.example", raw)
	}
	var kinds []Kind
	for _, shown := range spy.shown {
		kinds = append(kinds, shown.kind)
	}
	if !slices.Equal(kinds, []Kind{KindCall, KindPlain, KindPlain}) {
		t.Errorf("they became %v", kinds)
	}
	if ring := spy.shown[0].target; ring.Call != "c1" || ring.Server != "https://a.example" {
		t.Errorf("the ring leads to %+v", ring)
	}
}

// Asked without leaving the baraza on the screen, and without adding any.
func TestABarazaIsAskedWhoIsSignedInWithoutGoingThere(t *testing.T) {
	service, first, second := New(), newBarazaStub(t), newBarazaStub(t)
	target := signedInAt(t, service, first)
	if _, err := service.UseServer(second.URL); err != nil {
		t.Fatal(err)
	}
	ask := func(server string) Presence { return service.WhoIsAt(t.Context(), server) }

	if there := ask(first.URL); there != (Presence{Answers: true, Who: target.Who}) {
		t.Errorf("signed in: %+v", there)
	}
	for code, want := range map[int]Presence{
		http.StatusUnauthorized: {Answers: true}, http.StatusBadGateway: {},
	} {
		first.refusesMe = code
		if there := ask(first.URL); there != want {
			t.Errorf("%d: %+v", code, there)
		}
	}
	first.Close()
	if there := ask(first.URL); there != (Presence{}) {
		t.Errorf("not answering: %+v", there)
	}
	// As after a restart, which forgets the list and not what was shown.
	if there := ask("https://earlier.example"); there != (Presence{Answers: true}) {
		t.Errorf("one not heard of in this run: %+v", there)
	}
	if service.CurrentServer() != second.URL || len(service.Servers()) != 2 {
		t.Errorf("it is at %s, of %v", service.CurrentServer(), service.Servers())
	}

	if err := service.ForgetServer(first.URL); err != nil {
		t.Fatal(err)
	}
	if there := ask(first.URL); there != (Presence{Removed: true}) {
		t.Errorf("one that was removed: %+v", there)
	}
	_, _ = service.UseServer(first.URL)
	if there := ask(first.URL); there.Removed {
		t.Errorf("one that was added again: %+v", there)
	}
}

func TestLeavingTakesTheNotificationsDown(t *testing.T) {
	service, stub := New(), newBarazaStub(t)
	target := signedInAt(t, service, stub)
	var gone []string
	OnForgotten(service, func(server, who string) { gone = append(gone, server+" "+who) })

	service.SignedOut("")
	service.SignedInAs(target.Who, "")
	_, _ = service.Send(t.Context(), Request{Method: http.MethodPost, Path: "/api/auth/signout"})
	if err := service.ForgetServer(stub.URL); err != nil {
		t.Fatal(err)
	}
	if want := []string{stub.URL + " " + target.Who, stub.URL + " "}; !slices.Equal(gone, want) {
		t.Errorf("forgotten were %q, want %q", gone, want)
	}
}

// Told as it is chosen, for what was handed over before and is not shown yet.
func TestHidingMessageTextIsPassedOn(t *testing.T) {
	service := New()
	service.SignedInAs("asha@one.test", "")
	var told []string
	OnHidden(service, func(hidden bool, instead string) { told = append(told, fmt.Sprint(hidden, " ", instead)) })
	hide(service, "asha@one.test", false)
	hide(service, "asha@one.test", true)
	hide(service, "asha@one.test", false)
	// Somebody else's, heard late.
	hide(service, "juma@two.test", true)
	service.SignedOut("")
	want := []string{"false New message", "true New message", "false New message", "true New message"}
	if !slices.Equal(told, want) {
		t.Errorf("told %q", told)
	}
}
