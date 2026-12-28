package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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
			want := Leads{From: hostOf(t, first.URL), To: other.URL}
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
	// Not by way of another address either.
	via := []*http.Request{ask("http://localhost:1/a"), ask("https://one.example/a")}
	if mayFollow(ask("http://localhost:1/a"), via) == nil {
		t.Error("it went back out of https")
	}
	if mayFollow(ask("https://one.example/a"), make([]*http.Request, 10)) == nil {
		t.Error("it goes round for ever")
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
	if found, err := (&Service{}).Reachable(first.URL); err != nil || found != (Found{LeadsTo: baraza.URL}) {
		t.Errorf("one that leads to a baraza: %+v, %v", found, err)
	}
	first, _ = sendsOnTo(t, http.StatusFound, func() string { return site.URL })
	if found, err := (&Service{}).Reachable(first.URL); err != nil || found != (Found{}) {
		t.Errorf("one that leads to a website: %+v, %v", found, err)
	}
	// It answered, so it is not said that nothing did.
	var round *httptest.Server
	round, asked := sendsOnTo(t, http.StatusFound, func() string { return round.URL })
	if found, err := (&Service{}).Reachable(round.URL); err != nil || found != (Found{}) || len(asked()) > 10 {
		t.Errorf("one that leads to itself: %+v, %v", found, err)
	}
}

func hostOf(t *testing.T, address string) string {
	t.Helper()
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Host
}
