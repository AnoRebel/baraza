package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
	drop  int
	code  int
}

func newBarazaStub(t *testing.T) *barazaStub {
	t.Helper()
	stub := &barazaStub{code: http.StatusCreated}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		body := map[string]string{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		stub.asked = append(stub.asked, r.Method+" "+r.URL.Path)
		stub.sent = append(stub.sent, body)
		if stub.drop > 0 {
			stub.drop--
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(stub.code)
		_, _ = w.Write([]byte(`{"message":"words of another baraza"}`))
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
		service.SignedInAs(step.who)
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
	if _, sent := first.got(); err == nil || errors.Is(err, ErrMaybeSent) || len(sent) != 2 {
		t.Errorf("dropped every time, it tried %d times and said %v", len(sent), err)
	}
}

func TestARefusedAnswerIsNotSentAgain(t *testing.T) {
	service, first, _, target := signedInToBoth(t)

	// 404 is also what a baraza too old to know of answering says.
	for _, code := range []int{http.StatusNotFound, http.StatusConflict, http.StatusInternalServerError} {
		first.does(0, code)
		err := service.Answer(context.Background(), target, "yes")
		if _, sent := first.got(); err == nil || errors.Is(err, ErrMaybeSent) || len(sent) != 1 {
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

	first.does(0, http.StatusConflict)
	if err := service.Answer(context.Background(), target, "yes"); err == nil || errors.Is(err, ErrMaybeSent) {
		t.Errorf("refused, it said %v", err)
	}

	// Never reached, so certainly not sent.
	first.Close()
	if err := service.Answer(context.Background(), target, "yes"); err == nil || errors.Is(err, ErrMaybeSent) {
		t.Errorf("with nothing listening, it said %v", err)
	}
}

// Only as the person the notification was for.
func TestNothingIsSentAsAnybodyElse(t *testing.T) {
	for name, change := range map[string]func(*Service, string){
		"signed out": func(s *Service, _ string) { s.SignedOut() },
		"signed in as somebody else": func(s *Service, _ string) {
			s.SignedOut()
			s.SignedInAs("other@first.test")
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
		bridge.service.KeepContentPrivate(c.private, "New message")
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
	bridge.service.SignedInAs("me@a.example")
	bridge.service.KeepContentPrivate(true, "New message")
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
