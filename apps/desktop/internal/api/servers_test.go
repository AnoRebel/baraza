package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func writeServers(t *testing.T, held string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "servers.json")
	if err := os.WriteFile(path, []byte(held), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func holds(t *testing.T, service *Service, current string, servers ...string) {
	t.Helper()
	if got := service.Servers(); !slices.Equal(got, servers) {
		t.Errorf("the barazas are %v, want %v", got, servers)
	}
	if got := service.CurrentServer(); got != current {
		t.Errorf("the one in use is %q, want %q", got, current)
	}
	if current != "" && service.clients[current] == nil {
		t.Error("the one in use cannot be asked anything")
	}
}

func TestBarazasAreThereTheNextTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "baraza", "servers.json")
	service := New()
	KeepServersIn(service, path)
	holds(t, service, "")
	mustUse(t, service, "https://somebody:secret@one.example/rooms?x=1")
	mustUse(t, service, "two.example")
	mustUse(t, service, "https://three.example")
	mustUse(t, service, "https://two.example")

	again := New()
	KeepServersIn(again, path)
	holds(t, again, "https://two.example", "https://one.example", "https://two.example", "https://three.example")

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "somebody") {
		t.Errorf("more than addresses is kept: %s", raw)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the file is %v (%v), not its owner's alone", info.Mode(), err)
	}

	// Gone from the file as soon as it is gone from the list.
	if err := again.ForgetServer("https://two.example"); err != nil {
		t.Fatal(err)
	}
	last := New()
	KeepServersIn(last, path)
	holds(t, last, "https://one.example", "https://one.example", "https://three.example")
}

// Somebody may edit the file, and gets no further with it than by typing.
func TestAnEditedFileLeadsNowhereTypingCannot(t *testing.T) {
	service := New()
	KeepServersIn(service, writeServers(t, `{
		"servers": ["http://office.example", "file:///etc/passwd", "", "https://one.example/x", "https://one.example", "http://localhost:8080"],
		"current": "http://office.example"
	}`))
	holds(t, service, "https://one.example", "https://one.example", "http://localhost:8080")
}

func TestAListThatCannotBeReadIsPutAside(t *testing.T) {
	for _, held := range []string{`{"servers": ["https://o`, `["https://one.example"]`, ``} {
		path := writeServers(t, held)
		service := New()
		KeepServersIn(service, path)
		holds(t, service, "")
		aside, _ := filepath.Glob(path + ".unreadable-*")
		if len(aside) != 1 {
			t.Fatalf("put aside: %v", aside)
		}
		if raw, _ := os.ReadFile(aside[0]); string(raw) != held {
			t.Errorf("what was put aside is %q", raw)
		}
		mustUse(t, service, "https://two.example")
		again := New()
		KeepServersIn(again, path)
		holds(t, again, "https://two.example", "https://two.example")
	}
}

// Being on the list is no reason to talk to one, nor is a notification from an
// earlier run that somebody presses: nobody can be signed in there.
func TestARememberedBarazaIsNotContacted(t *testing.T) {
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer server.Close()

	service := New()
	KeepServersIn(service, writeServers(t, `{"servers": ["https://one.example", "`+server.URL+`"], "current": "https://one.example"}`))
	holds(t, service, "https://one.example", "https://one.example", server.URL)
	if there := service.WhoIsAt(t.Context(), server.URL); there != (Presence{Answers: true}) {
		t.Errorf("who is there: %+v", there)
	}
	if service.SessionHere(t.Context(), false).Held {
		t.Error("there is a session at one nobody has signed in to")
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("it was asked %d times", n)
	}
}

func TestSigningInMakesASession(t *testing.T) {
	stub := newBarazaStub(t)
	service := New()
	if service.SessionHere(t.Context(), false).Held {
		t.Error("there is a session with no baraza chosen")
	}
	signedInAt(t, service, stub)
	if here := service.SessionHere(t.Context(), false); here != (Here{Held: true, Who: "me@first.test"}) {
		t.Error("signed in, there is no session")
	}
}
