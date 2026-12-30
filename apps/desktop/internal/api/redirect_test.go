package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// sendsOnTo sends every request on, as it came, and notes what for.
func sendsOnTo(t *testing.T, status int, to func() string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	asked := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Method+" "+r.URL.Path)
		mu.Unlock()
		http.Redirect(w, r, to()+r.URL.Path, status)
	}))
	t.Cleanup(server.Close)
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string{}, asked...)
	}
}

func TestOnlyReadingIsSentOnToAnotherAddress(t *testing.T) {
	var mu sync.Mutex
	got := []string{}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+string(body))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"id":"1"}`))
	}))
	defer other.Close()

	for _, status := range []int{301, 302, 303, 307, 308} {
		first, _ := sendsOnTo(t, status, func() string { return other.URL })
		s := New()
		mustUse(t, s, first.URL)
		for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
			response, err := s.Send(t.Context(), Request{
				Method: method, Path: "/api/auth/signin", Body: []byte(`{"password":"secret"}`),
			})
			if err != nil || response.OK || response.Leads == nil {
				t.Fatalf("%d, %s: %+v, %v", status, method, response, err)
			}
			want := Leads{From: strings.TrimPrefix(first.URL, "http://"), To: other.URL}
			if *response.Leads != want {
				t.Errorf("%d, %s: it leads %+v, want %+v", status, method, *response.Leads, want)
			}
		}
		if len(got) != 0 {
			t.Errorf("%d: the other address was given %q", status, got)
		}
		if response, err := s.Send(t.Context(), Request{Method: "GET", Path: "/api/rooms"}); err != nil || !response.OK {
			t.Errorf("%d: reading: %+v, %v", status, response, err)
		}
		got = nil
	}
}

func TestASessionInUseElsewhereSendsNothingOnEither(t *testing.T) {
	baraza, _, _, s := aKeptMachine(t)
	other := newBaraza(t)
	baraza.change(func() {
		baraza.instead = func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+r.URL.Path, http.StatusPermanentRedirect)
		}
	})
	client, _ := s.frozen(baraza.URL)
	response, err := send(t.Context(), client, baraza.URL, Request{Method: "POST", Path: "/api/x", Body: []byte(`{}`)})
	if err != nil || response.Leads == nil {
		t.Errorf("it said %+v, %v", response, err)
	}
	// An answer to a notification was certainly not sent.
	if mayHaveArrived(response, err) {
		t.Error("it is said to have arrived, maybe")
	}
	if err := NewLiveBridge(s, func(string, ...any) bool { return true }, nil).Connect(); err == nil {
		t.Error("the live connection was opened elsewhere")
	}
	if len(other.asked) != 0 {
		t.Errorf("the other address was asked %q", other.asked)
	}
}

func TestNothingIsSentOnOutOfHTTPS(t *testing.T) {
	ask := func(address string) *http.Request {
		request, err := http.NewRequest(http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		return request
	}
	for to, may := range map[string]bool{
		"https://one.example/b":  true,
		"https://two.example/b":  true,
		"http://one.example/b":   false,
		"http://two.example/b":   false,
		"http://localhost:80/b":  false,
		"ftp://one.example/file": false,
	} {
		if err := mayFollow(ask(to), []*http.Request{ask("https://one.example/a")}); (err == nil) != may {
			t.Errorf("from https to %s: %v", to, err)
		}
	}
	for to, exposed := range map[string]bool{"https://two.example": false, "http://two.example": true} {
		if leads := leadsTo(ask("https://one.example/a").URL, ask(to+"/b?c").URL); *leads != (Leads{"one.example", to, exposed}) {
			t.Errorf("it leads %+v", leads)
		}
	}
	if leads := leadsTo(ask("https://one.example").URL, ask("https://b\u0430raza.or.tz:443").URL); leads.To != "https://xn--braza-4ve.or.tz" {
		t.Errorf("it leads to %q", leads.To)
	}
	// Not by way of another address either.
	via := []*http.Request{ask("http://localhost:1/a"), ask("https://one.example/a")}
	if mayFollow(ask("http://localhost:1/a"), via) == nil {
		t.Error("it went back out of https")
	}
	if mayFollow(ask("https://one.example/a"), make([]*http.Request, 10)) == nil {
		t.Error("it goes round for ever")
	}
}

func TestTheSameAddressWrittenAnotherWayIsTheSame(t *testing.T) {
	first, _ := http.NewRequest(http.MethodPost, "https://xn--braza-4ve.or.tz/a", nil)
	next, _ := http.NewRequest(http.MethodPost, "https://B\u0430raza.or.tz:443/b", nil)
	if err := mayFollow(next, []*http.Request{first}); err != nil {
		t.Errorf("it says %v", err)
	}
}

// An address may have a secret in it, as that of a link to a new password has.
func TestAnotherAddressIsNotToldWhereFrom(t *testing.T) {
	var from string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		from = r.Header.Get("Referer")
	}))
	defer other.Close()
	first, _ := sendsOnTo(t, http.StatusFound, func() string { return other.URL })
	s := New()
	mustUse(t, s, first.URL)
	if _, err := s.Send(t.Context(), Request{Method: "GET", Path: "/api/auth/recover?token=secret"}); err != nil || from != "" {
		t.Errorf("it was told %q, %v", from, err)
	}
}

// What another address refuses says nothing about who is signed in at this one.
func TestAnotherAddressSignsNobodyOut(t *testing.T) {
	baraza, _, _, s := aKeptMachine(t)
	other := newBaraza(t)
	baraza.change(func() {
		baraza.instead = func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
		}
	})
	other.change(func() {
		other.instead = func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"unauthenticated"}`))
		}
	})
	response, err := s.Send(t.Context(), Request{Method: "GET", Path: "/api/me"})
	if err != nil || response.Status == http.StatusUnauthorized || response.Body != nil ||
		response.Leads == nil || response.Leads.To != other.URL {
		t.Errorf("the window is told %+v, %v", response, err)
	}
	if there := s.WhoIsAt(t.Context(), baraza.URL); there.Answers {
		t.Errorf("a notification is told %+v", there)
	}
	if here := s.SessionHere(t.Context(), false); !here.Held {
		t.Error("the session is gone")
	}
}

// "See other" says that what was sent was taken, or may have been.
func TestWhatWasTakenAndSentElsewhereMayHaveArrived(t *testing.T) {
	baraza, _, _, s := aKeptMachine(t)
	other := newBaraza(t)
	client, _ := s.frozen(baraza.URL)
	for name, to := range map[string]string{"elsewhere": other.URL + "/there", "here": "/there"} {
		posts := 0
		baraza.change(func() {
			baraza.instead = func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts++
					http.Redirect(w, r, to, http.StatusSeeOther)
					return
				}
				http.NotFound(w, r)
			}
		})
		response, err := send(t.Context(), client, baraza.URL, Request{Method: "POST", Path: "/api/x", Body: []byte(`{}`)})
		// The window goes by the status.
		if err != nil || response.OK || response.Status != http.StatusSeeOther || !mayHaveArrived(response, err) {
			t.Errorf("%s: %+v, %v", name, response, err)
		}
		posts = 0
		target := Target{Server: baraza.URL, Room: "r", Message: "m", Who: "asha@one.test"}
		if err := s.Answer(t.Context(), target, "yes"); !errors.Is(err, ErrMaybeSent) || posts != 1 {
			t.Errorf("%s: an answer was sent %d times, and ended with %v", name, posts, err)
		}
	}
}

// Every client that asks a baraza for something has the rule.
func TestEveryClientHasTheRule(t *testing.T) {
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1"+r.URL.Path, http.StatusFound)
	}))
	defer secure.Close()
	before := mediaTransport
	mediaTransport = secure.Client().Transport
	defer func() { mediaTransport = before }()

	s := New()
	mustUse(t, s, secure.URL)
	s.clients[secure.URL].Transport = secure.Client().Transport
	if _, err := s.FetchMedia(t.Context(), "/api/attachments/x"); err == nil || !strings.Contains(err.Error(), "leads to") {
		t.Errorf("a file for the window: %v", err)
	}
	UseSaveChooser(s, func(string) (string, error) { return t.TempDir() + "/x", nil })
	if _, err := s.SaveMedia(t.Context(), "/api/attachments/x", "x"); err == nil || !strings.Contains(err.Error(), "leads to") {
		t.Errorf("a file to save: %v", err)
	}
	response, err := s.Send(t.Context(), Request{Method: "GET", Path: "/api/rooms"})
	if err != nil || response.Leads == nil {
		t.Errorf("anything else: %+v, %v", response, err)
	}
	client, _ := s.frozen(secure.URL)
	if client.CheckRedirect == nil {
		t.Error("the one for notifications has none")
	}
}

func TestAnAddressIsNotABarazaBecauseItLeadsToOne(t *testing.T) {
	baraza := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version":"0.2.0"}`))
	}))
	defer baraza.Close()
	site := httptest.NewServer(http.NotFoundHandler())
	defer site.Close()

	first, _ := sendsOnTo(t, http.StatusFound, func() string { return baraza.URL })
	if found, err := (&Service{}).Reachable(first.URL); err != nil || found != (Found{Baraza: true, LeadsTo: baraza.URL}) {
		t.Errorf("one that leads to a baraza: %+v, %v", found, err)
	}
	first, _ = sendsOnTo(t, http.StatusFound, func() string { return site.URL })
	if found, err := (&Service{}).Reachable(first.URL); err != nil || found != (Found{LeadsTo: site.URL}) {
		t.Errorf("one that leads to a website: %+v, %v", found, err)
	}
	// It answered, so it is not said that nothing did.
	var round *httptest.Server
	round, asked := sendsOnTo(t, http.StatusFound, func() string { return round.URL })
	if found, err := (&Service{}).Reachable(round.URL); err != nil || found != (Found{}) || len(asked()) > 10 {
		t.Errorf("one that leads to itself: %+v, %v", found, err)
	}
}
