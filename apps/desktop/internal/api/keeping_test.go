package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/apps/desktop/internal/credentials"
)

/*
Staying signed in from one start to the next. The keychain here is a stand-in:
nothing reads or writes that of whoever runs this.
*/

// fakeKeychain is a keychain that can be locked, slow and refusing.
type fakeKeychain struct {
	mu      sync.Mutex
	held    map[string]credentials.Credential
	written []string
	refuses error
	// Closed when somebody unlocks it.
	locked chan struct{}
}

func (f *fakeKeychain) use(do func()) error {
	f.mu.Lock()
	locked := f.locked
	f.mu.Unlock()
	if locked != nil {
		<-locked
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuses != nil {
		return f.refuses
	}
	do()
	return nil
}

func (f *fakeKeychain) Kind() credentials.Kind { return credentials.KindKeychain }

func (f *fakeKeychain) Save(server string, credential credentials.Credential) error {
	return f.use(func() { f.held[server], f.written = credential, append(f.written, server) })
}

func (f *fakeKeychain) Load(server string) (held credentials.Credential, found bool, err error) {
	err = f.use(func() { held, found = f.held[server] })
	return held, found, err
}

func (f *fakeKeychain) Forget(server string) error {
	return f.use(func() { delete(f.held, server) })
}

func (f *fakeKeychain) Servers() (servers []string, err error) {
	err = f.use(func() {
		for server := range f.held {
			servers = append(servers, server)
		}
	})
	return servers, err
}

func (f *fakeKeychain) set(locked chan struct{}, refuses error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locked, f.refuses = locked, refuses
}

// kept is what it holds for a server: who, and with which session.
func (f *fakeKeychain) kept(server string) (who, session string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	held := f.held[server]
	if held.Session != nil {
		session = held.Session.Value
	}
	return held.Username, session
}

/*
aBaraza gives sessions, and says whose one is. A session is over once it is
taken out of who.
*/
type aBaraza struct {
	*httptest.Server
	mu    sync.Mutex
	who   map[string]string
	asked []string
	// Answers in place of the server, as something on the way to it does.
	instead http.HandlerFunc
	gives   string
	// Gives it in its answer alone, as after signing in through a provider.
	noCookie bool
}

func newBaraza(t *testing.T) *aBaraza {
	t.Helper()
	b := &aBaraza{who: map[string]string{}}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		session := ""
		if cookie, _ := r.Cookie(sessionCookie); cookie != nil {
			session = cookie.Value
		}
		b.asked = append(b.asked, r.URL.Path+" "+session)
		if b.instead != nil {
			b.instead(w, r)
			return
		}
		if b.gives != "" {
			if !b.noCookie {
				http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: b.gives, Path: "/", HttpOnly: true, MaxAge: 3600})
			}
			if strings.HasPrefix(r.URL.Path, "/api/auth/") || strings.HasSuffix(r.URL.Path, "/guest") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"user": map[string]string{"address": b.who[b.gives]}, "token": b.gives,
					"expiresAt": time.Now().Add(time.Hour),
				})
			}
			b.gives = ""
			return
		}
		who, known := b.who[session]
		if !known {
			if session != "" {
				http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"authentication is required"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"address": who})
	}))
	t.Cleanup(b.Close)
	return b
}

func (b *aBaraza) change(do func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	do()
}

// start starts the application with what it left on this machine.
func start(t *testing.T, path string, keychain *fakeKeychain) *Service {
	t.Helper()
	s := New()
	KeepServersIn(s, path)
	keepSessionsIn(s, func() (keeper, error) { return keychain, nil })
	return s
}

// signIn is somebody signing in, in any of the ways there are: the server gives
// a session, and then the window says who they are.
func (b *aBaraza) signIn(t *testing.T, s *Service, session, who string) {
	t.Helper()
	b.change(func() { b.who[session], b.gives = who, session })
	mustSend(t, s, "/api/auth/some-way")
	s.SignedInAs(who, "")
}

func done(t *testing.T, s *Service) {
	t.Helper()
	ended := make(chan struct{})
	go func() { s.downloads.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the keychain is still being used")
	}
}

func holdsFor(t *testing.T, keychain *fakeKeychain, server, who, session string) {
	t.Helper()
	if gotWho, got := keychain.kept(server); gotWho != who || got != session {
		t.Errorf("the keychain holds %q with %q, want %q with %q", gotWho, got, who, session)
	}
}

// A machine somebody asked to be kept signed in on, at one baraza.
func aKeptMachine(t *testing.T) (*aBaraza, *fakeKeychain, string, *Service) {
	t.Helper()
	baraza := newBaraza(t)
	keychain := &fakeKeychain{held: map[string]credentials.Credential{}}
	path := filepath.Join(t.TempDir(), "servers.json")
	s := start(t, path, keychain)
	mustUse(t, s, baraza.URL)
	s.KeepSignedIn(true)
	baraza.signIn(t, s, "first", "asha@one.test")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "asha", "first")
	return baraza, keychain, path, s
}

func TestSomebodyStaysSignedInAfterARestart(t *testing.T) {
	baraza, keychain, path, _ := aKeptMachine(t)
	ends := keychain.held[baraza.URL].Session.Ends
	if left := time.Until(ends); left < 59*time.Minute || left > time.Hour {
		t.Errorf("it is kept until %v", ends)
	}

	again := start(t, path, keychain)
	if here := again.SessionHere(t.Context(), false); here != (Here{Held: true, Who: "asha@one.test"}) {
		t.Errorf("after a restart: %+v", here)
	}
	if known := again.Recall(t.Context()); known != (Recalled{Username: "asha", Keep: true}) {
		t.Errorf("the form starts with %+v", known)
	}
	mustSend(t, again, "/api/me")
	if last := baraza.asked[len(baraza.asked)-1]; last != "/api/me first" {
		t.Errorf("it asked %q", last)
	}

	// Not in the file, which anybody may read who reads this person's files.
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "first") || strings.Contains(string(raw), "asha") {
		t.Errorf("the list of barazas says %s (%v)", raw, err)
	}
}

func TestAnotherBarazaIsSignedInToWhenItIsChosen(t *testing.T) {
	first, keychain, path, s := aKeptMachine(t)
	second := newBaraza(t)
	mustUse(t, s, second.URL)
	s.KeepSignedIn(true)
	second.signIn(t, s, "second", "asha@two.test")
	mustUse(t, s, first.URL)
	done(t, s)

	again := start(t, path, keychain)
	if here := again.SessionHere(t.Context(), false); here.Who != "asha@one.test" {
		t.Errorf("it starts as %+v", here)
	}
	if again.clients[second.URL] != nil {
		t.Error("the other baraza is made ready before it is chosen")
	}
	// Pressing one of its notifications asks who is there.
	if there := again.WhoIsAt(t.Context(), second.URL); there.Who != "asha@two.test" {
		t.Errorf("at the other: %+v", there)
	}
	last := start(t, path, keychain)
	mustUse(t, last, second.URL)
	if here := last.SessionHere(t.Context(), false); here.Who != "asha@two.test" {
		t.Errorf("at the other, once chosen: %+v", here)
	}
}

func TestNothingIsKeptThatWasNotAskedFor(t *testing.T) {
	baraza := newBaraza(t)
	keychain := &fakeKeychain{held: map[string]credentials.Credential{}}
	path := filepath.Join(t.TempDir(), "servers.json")
	s := start(t, path, keychain)
	mustUse(t, s, baraza.URL)
	baraza.signIn(t, s, "first", "asha@one.test")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "", "")
	if here := start(t, path, keychain).SessionHere(t.Context(), false); here.Held {
		t.Error("it is signed in after a restart")
	}
}

// Each way it goes: from the keychain, and not used again even if the
// application ends before the keychain has been asked.
func TestWhatIsKeptGoes(t *testing.T) {
	for name, goes := range map[string]func(*testing.T, *aBaraza, *Service){
		"signing out": func(t *testing.T, _ *aBaraza, s *Service) { mustSend(t, s, "/api/auth/signout") },
		"signing out with no connection": func(t *testing.T, b *aBaraza, s *Service) {
			b.Close()
			if _, err := s.Send(t.Context(), Request{Method: http.MethodPost, Path: "/api/auth/signout"}); err == nil {
				t.Error("it was reached")
			}
			if s.SessionHere(t.Context(), false).Held {
				t.Error("signed out, the session is still there")
			}
		},
		"removing the baraza": func(t *testing.T, b *aBaraza, s *Service) {
			if err := s.ForgetServer(b.URL); err != nil {
				t.Fatal(err)
			}
		},
		"unticking the box": func(_ *testing.T, _ *aBaraza, s *Service) { s.KeepSignedIn(false) },
		"somebody else signing in without the box": func(t *testing.T, b *aBaraza, s *Service) {
			s.SignedOut("")
			s.KeepSignedIn(false)
			b.signIn(t, s, "juma's", "juma@one.test")
		},
	} {
		t.Run(name, func(t *testing.T) {
			baraza, keychain, path, s := aKeptMachine(t)
			baraza.change(func() {
				baraza.instead = func(http.ResponseWriter, *http.Request) {
					// While the server is being asked, it is as good as gone.
					raw, _ := os.ReadFile(path)
					if strings.Contains(string(raw), `"kept"`) {
						t.Error("it waits for the answer of the server")
					}
				}
			})
			if strings.HasPrefix(name, "somebody") {
				baraza.change(func() { baraza.instead = nil })
			}
			locked := make(chan struct{})
			keychain.set(locked, nil)
			goes(t, baraza, s)

			// Ended here, with the keychain not asked yet.
			asLeft, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			close(locked)
			keychain.set(nil, nil)
			done(t, s)
			holdsFor(t, keychain, baraza.URL, "", "")

			other := filepath.Join(t.TempDir(), "servers.json")
			if err := os.WriteFile(other, asLeft, 0o600); err != nil {
				t.Fatal(err)
			}
			keychain.held[baraza.URL] = credentials.Credential{Username: "asha", Session: &credentials.Session{Value: "first"}}
			again := start(t, other, keychain)
			if again.SessionHere(t.Context(), false).Held {
				t.Error("it is used after all")
			}
			done(t, again)
			holdsFor(t, keychain, baraza.URL, "", "")
		})
	}
}

func TestOnlyTheServerSaysThatASessionIsOver(t *testing.T) {
	page := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	elsewhere := httptest.NewServer(page(http.StatusUnauthorized, `{"message":"somewhere else"}`))
	defer elsewhere.Close()
	for name, instead := range map[string]http.HandlerFunc{
		"a page on the way to it":  page(http.StatusUnauthorized, "<h1>Sign in to the network</h1>"),
		"a server that has failed": page(http.StatusBadGateway, `{"message":"no"}`),
		"another 401":              page(http.StatusUnauthorized, `{"message":"sign in to the network"}`),
		"a refusal":                page(http.StatusForbidden, `{"message":"no"}`),
		"another address":          func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, elsewhere.URL, http.StatusFound) },
		"no answer":                func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	} {
		baraza, keychain, _, s := aKeptMachine(t)
		baraza.change(func() { baraza.instead = instead })
		_, _ = s.Send(t.Context(), Request{Method: http.MethodGet, Path: "/api/me"})
		done(t, s)
		if who, session := keychain.kept(baraza.URL); who != "asha" || session != "first" {
			t.Errorf("%s: the keychain holds %q with %q", name, who, session)
		}
	}

	// And what is not about who is asking says nothing about it.
	baraza, keychain, path, s := aKeptMachine(t)
	baraza.change(func() { delete(baraza.who, "first") })
	mustSend(t, s, "/api/rooms")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "asha", "first")

	// In the words of an older server, or by its code in any.
	for _, says := range []string{
		`{"message":"authentication is required"}`, `{"code":"unauthenticated","message":"other words"}`,
	} {
		other, itsKeychain, _, there := aKeptMachine(t)
		other.change(func() { other.instead = page(http.StatusUnauthorized, says) })
		mustSend(t, there, "/api/me")
		done(t, there)
		holdsFor(t, itsKeychain, other.URL, "asha", "")
	}

	mustSend(t, s, "/api/me")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "asha", "")
	again := start(t, path, keychain)
	if here := again.SessionHere(t.Context(), false); here.Held {
		t.Errorf("after a restart: %+v", here)
	}
	if known := again.Recall(t.Context()); known != (Recalled{Username: "asha", Keep: true}) {
		t.Errorf("the form starts with %+v", known)
	}
}

func TestANewSessionTakesThePlaceOfTheOneKept(t *testing.T) {
	baraza, keychain, _, s := aKeptMachine(t)
	baraza.change(func() { baraza.who["second"], baraza.gives = "asha@one.test", "second" })
	mustSend(t, s, "/api/me/password")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "asha", "second")

	// Under a new username, they are asked for that one.
	s.SignedInAs("mama.asha@one.test", "asha@one.test")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "mama.asha", "second")
}

func TestTheSessionOfAGuestIsNotKept(t *testing.T) {
	baraza, keychain, _, s := aKeptMachine(t)
	mustSend(t, s, "/api/auth/signout")
	s.SignedOut("")
	baraza.change(func() { baraza.who["for one call"], baraza.gives = "guest-1@one.test", "for one call" })
	mustSend(t, s, "/api/call-links/secret/guest")
	s.SignedInAs("guest-1@one.test", "")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "", "")
}

func TestAPasswordFromAnEarlierVersionGoes(t *testing.T) {
	keychain := &fakeKeychain{held: map[string]credentials.Credential{
		"https://one.example": {Username: "asha"},
		"https://two.example": {Username: "juma", Session: &credentials.Session{Value: "nobody speaks for it"}},
		"something else":      {Username: "not ours"},
	}}
	path := writeServers(t, `{"servers": ["https://one.example"], "current": "https://one.example"}`)
	s := start(t, path, keychain)
	if known := s.Recall(t.Context()); known != (Recalled{Username: "asha", Keep: true}) {
		t.Errorf("the form starts with %+v", known)
	}
	done(t, s)
	holdsFor(t, keychain, "https://one.example", "asha", "")
	// One that is not on the list, which earlier versions did not keep.
	holdsFor(t, keychain, "https://two.example", "juma", "")
	holdsFor(t, keychain, "something else", "not ours", "")

	// Once.
	keychain.held["https://three.example"] = credentials.Credential{Username: "neema", Session: &credentials.Session{Value: "x"}}
	done(t, start(t, path, keychain))
	holdsFor(t, keychain, "https://three.example", "neema", "x")
}

func TestAKeychainThatDoesNotOpen(t *testing.T) {
	refuses := errors.New("the keychain is locked")

	t.Run("refusing", func(t *testing.T) {
		baraza, keychain, path, _ := aKeptMachine(t)
		keychain.set(nil, refuses)
		s := start(t, path, keychain)
		if here := s.SessionHere(t.Context(), true); here.Held {
			t.Errorf("signed in with %+v", here)
		}
		done(t, s)
		holdsFor(t, keychain, baraza.URL, "asha", "first")
		keychain.set(nil, nil)
		if !start(t, path, keychain).SessionHere(t.Context(), false).Held {
			t.Error("it is not used once the keychain opens")
		}
	})

	t.Run("not there", func(t *testing.T) {
		baraza, keychain, path, _ := aKeptMachine(t)
		s := New()
		KeepServersIn(s, path)
		KeepSessionsIn(s, func() (*credentials.Store, error) { return nil, credentials.ErrNoStore })
		if here := s.SessionHere(t.Context(), true); here.Held || s.CredentialStorage() != "none" {
			t.Errorf("signed in with %+v, kept in %q", here, s.CredentialStorage())
		}
		holdsFor(t, keychain, baraza.URL, "asha", "first")
	})

	t.Run("waiting to be unlocked", func(t *testing.T) {
		baraza, keychain, path, _ := aKeptMachine(t)
		locked := make(chan struct{})
		keychain.set(locked, nil)
		s := start(t, path, keychain)
		began := time.Now()
		if s.SessionHere(t.Context(), false).Held {
			t.Error("there is a session before the keychain is open")
		}
		if waited := time.Since(began); waited > startsWithin+2*time.Second {
			t.Errorf("the application waited for %v", waited)
		}
		// The window goes on working meanwhile.
		mustSend(t, s, "/api/server")

		there := make(chan Here)
		go func() { there <- s.SessionHere(t.Context(), true) }()
		close(locked)
		if here := <-there; !here.Held {
			t.Error("unlocked, there is still no session")
		}
		holdsFor(t, keychain, baraza.URL, "asha", "first")
	})

	t.Run("unlocked after somebody else signed in", func(t *testing.T) {
		baraza, keychain, path, _ := aKeptMachine(t)
		locked := make(chan struct{})
		keychain.set(locked, nil)
		s := start(t, path, keychain)
		// The session comes first, and the window says whose it is a little later.
		baraza.change(func() { baraza.who["juma's"], baraza.gives = "juma@one.test", "juma's" })
		mustSend(t, s, "/api/auth/some-way")
		close(locked)
		done(t, s)
		s.SignedInAs("juma@one.test", "")
		done(t, s)
		if here := s.SessionHere(t.Context(), false); here.Who != "juma@one.test" {
			t.Errorf("signed in with %+v", here)
		}
		holdsFor(t, keychain, baraza.URL, "juma", "juma's")
	})
}

// A cookie belongs to a host whatever the port and the scheme. This one does not.
func TestASessionGoesOnlyToTheAddressItIsFrom(t *testing.T) {
	jar := newSessionJar("https://One.example")
	jar.put("", credentials.Session{Value: "kept"}, "")
	for address, goes := range map[string]bool{
		"https://one.example/api/me":      true,
		"https://one.example:443/api/me":  true,
		"https://one.example:8443/api/me": false,
		"http://one.example/api/me":       false,
		"https://www.one.example/api/me":  false,
		"https://two.example/api/me":      false,
	} {
		asked, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(jar.Cookies(asked)) == 1; got != goes {
			t.Errorf("%s is given the session: %v", address, got)
		}
	}

	// Sent on to another port by the server itself.
	baraza, _, _, s := aKeptMachine(t)
	other := newBaraza(t)
	baraza.change(func() {
		baraza.instead = func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/api/rooms", http.StatusFound)
		}
	})
	mustSend(t, s, "/api/rooms")
	if len(other.asked) != 1 || other.asked[0] != "/api/rooms " {
		t.Errorf("the other address was asked %q", other.asked)
	}

	// Nor is one used that the list has under an address nobody can type.
	notes := notesOf(map[string]note{
		"http://office.example": {Entry: entryKept}, "https://one.example/x": {Entry: entryKept},
		"https://one.example": {Entry: "anything"}, "https://two.example": {Keep: true, Entry: entryKept},
	})
	if len(notes) != 1 || notes["https://two.example"].Entry != entryKept {
		t.Errorf("the notes are %v", notes)
	}
}

func TestAKeptSessionThatHasEndedIsNotSent(t *testing.T) {
	baraza, keychain, path, _ := aKeptMachine(t)
	keychain.held[baraza.URL].Session.Ends = time.Now().Add(-time.Minute)
	if start(t, path, keychain).SessionHere(t.Context(), true).Held {
		t.Error("it is used after its time")
	}
}

// Neither what the window is given nor what is logged has a session in it.
func TestASessionIsNeverShown(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	_, keychain, path, s := aKeptMachine(t)
	keychain.set(nil, errors.New("refused"))
	again := start(t, path, keychain)
	shown, err := json.Marshal([]any{
		s.SessionHere(t.Context(), true), s.Recall(t.Context()), s.Servers(), s.CredentialStorage(),
		again.SessionHere(t.Context(), true), again.Recall(t.Context()),
	})
	if err != nil {
		t.Fatal(err)
	}
	response, err := s.Send(t.Context(), Request{Method: http.MethodGet, Path: "/api/me"})
	if err != nil {
		t.Fatal(err)
	}
	given, _ := json.Marshal(response)
	mustSend(t, again, "/api/auth/signout")
	done(t, again)
	if logged.Len() == 0 {
		t.Fatal("nothing was logged, so this proves nothing")
	}
	if all := string(shown) + string(given) + logged.String(); strings.Contains(all, "first") {
		t.Errorf("the session is shown: %s", all)
	}
}

// Signing out is over here at once, whatever happens while the server is asked.
func TestAReloadWhileSigningOutDoesNotKeepIt(t *testing.T) {
	baraza, keychain, path, s := aKeptMachine(t)
	asked, answer := make(chan string, 1), make(chan struct{})
	baraza.change(func() {
		baraza.instead = func(_ http.ResponseWriter, r *http.Request) {
			session := ""
			if cookie, _ := r.Cookie(sessionCookie); cookie != nil {
				session = cookie.Value
			}
			asked <- session
			<-answer
		}
	})
	ended := make(chan struct{})
	go func() {
		_, _ = s.Send(t.Context(), Request{Method: http.MethodPost, Path: "/api/auth/signout"})
		close(ended)
	}()
	if session := <-asked; session != "first" {
		t.Errorf("the server is asked to end %q", session)
	}
	if s.SessionHere(t.Context(), false).Held {
		t.Error("the session is still there")
	}
	s.SignedInAs("asha@one.test", "")
	close(answer)
	<-ended
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "", "")
	if start(t, path, keychain).SessionHere(t.Context(), false).Held {
		t.Error("after a restart, somebody who signed out is signed in")
	}
}

// Who is signed in, asked with one session, is not who has the next.
func TestAnAnswerAboutOneSessionIsNotTakenForAnother(t *testing.T) {
	baraza, keychain, _, s := aKeptMachine(t)
	baraza.change(func() { baraza.who["juma's"], baraza.gives = "juma@one.test", "juma's" })
	mustSend(t, s, "/api/auth/some-way")
	// The window says only now what it asked before that.
	s.SignedInAs("asha@one.test", "")
	if _, err := s.sessionOf(t.Context(), baraza.URL, "asha@one.test"); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("one person is given the other's session (%v)", err)
	}
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "asha", "first")
	s.SignedInAs("juma@one.test", "")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "juma", "juma's")
	if who := s.signedInTo(baraza.URL); who != "juma@one.test" {
		t.Errorf("signed in as %q", who)
	}
}

func TestTheWindowIsNotGivenTheSession(t *testing.T) {
	for _, path := range []string{"/api/auth/signin", "/api/auth/second-factor", "/api/auth/oauth/finish", "/api/call-links/secret/guest"} {
		baraza, _, _, s := aKeptMachine(t)
		baraza.change(func() { baraza.who["second"], baraza.gives = "asha@one.test", "second" })
		answer, err := s.Send(t.Context(), Request{Method: http.MethodPost, Path: path})
		if err != nil {
			t.Fatal(err)
		}
		body := string(answer.Body)
		if strings.Contains(body, "second") || strings.Contains(body, "token") {
			t.Errorf("%s: the window is given %s", path, body)
		}
		if !strings.Contains(body, "asha@one.test") || !strings.Contains(body, "expiresAt") {
			t.Errorf("%s: the rest is missing from %s", path, body)
		}
	}

	// What is not a session is for the window: an API token is shown once.
	baraza, _, _, s := aKeptMachine(t)
	baraza.change(func() {
		baraza.instead = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"token":"to be copied"}`)) }
	})
	answer, err := s.Send(t.Context(), Request{Method: http.MethodPost, Path: "/api/me/tokens", As: "asha@one.test"})
	if err != nil || !strings.Contains(string(answer.Body), "to be copied") {
		t.Errorf("an API token is answered with %s (%v)", answer.Body, err)
	}
}

// The browser a provider was signed in with has the cookie, and not this.
func TestASessionFromAProviderIsKept(t *testing.T) {
	baraza, keychain, _, s := aKeptMachine(t)
	mustSend(t, s, "/api/auth/signout")
	s.SignedOut("")
	baraza.change(func() { baraza.noCookie = true })
	baraza.signIn(t, s, "provider's", "asha@one.test")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "asha", "provider's")
	mustSend(t, s, "/api/me")
	if last := baraza.asked[len(baraza.asked)-1]; last != "/api/me provider's" {
		t.Errorf("it asked %q", last)
	}
}

func TestAMemberWhoOpensACallLinkKeepsTheirs(t *testing.T) {
	baraza, keychain, _, s := aKeptMachine(t)
	mustSend(t, s, "/api/call-links/secret")
	mustSend(t, s, "/api/call-links/secret/join")
	baraza.change(func() { baraza.who["second"], baraza.gives = "asha@one.test", "second" })
	mustSend(t, s, "/api/me/password")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "asha", "second")

	// Even as a guest, for the time that call lasts.
	baraza.change(func() { baraza.who["for one call"], baraza.gives = "guest-1@one.test", "for one call" })
	mustSend(t, s, "/api/call-links/secret/guest")
	s.SignedInAs("guest-1@one.test", "")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "asha", "second")
}

func TestAnotherCookieIsNoSession(t *testing.T) {
	baraza := newBaraza(t)
	s := New()
	mustUse(t, s, baraza.URL)
	baraza.change(func() {
		baraza.instead = func(w http.ResponseWriter, _ *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "route", Value: "node-2", Path: "/"})
		}
	})
	mustSend(t, s, "/api/server")
	if here := s.SessionHere(t.Context(), false); here.Held {
		t.Errorf("signed in with %+v", here)
	}
}

// Choices made while the keychain was locked, and the start after that.
func TestTheCleanUpIsFinishedAtALaterStart(t *testing.T) {
	const one, two, three = "https://one.example", "https://two.example", "https://three.example"
	keychain := &fakeKeychain{held: map[string]credentials.Credential{
		one: {Username: "asha"}, two: {Username: "juma"}, three: {Username: "neema"},
	}, refuses: errors.New("locked")}
	path := writeServers(t, `{"servers": ["`+one+`", "`+two+`", "`+three+`"], "current": "`+one+`"}`)
	s := start(t, path, keychain)
	s.KeepSignedIn(false)
	if err := s.ForgetServer(two); err != nil {
		t.Fatal(err)
	}
	mustUse(t, s, three)
	s.KeepSignedIn(true)
	done(t, s)

	keychain.set(nil, nil)
	again := start(t, path, keychain)
	done(t, again)
	holdsFor(t, keychain, one, "", "")
	holdsFor(t, keychain, two, "", "")
	holdsFor(t, keychain, three, "neema", "")
	if note := again.keeping.notes[one]; note.Keep {
		t.Error("somebody who took the tick away is kept signed in")
	}
	if _, there := again.keeping.notes[two]; there {
		t.Error("a baraza that was removed is there again")
	}
	if !slices.Contains(keychain.written, three) {
		t.Error("an entry was not written again without its password")
	}
}

// The entry is looked at after the clean-up, by whoever is already waiting.
func TestTheUsernameIsThereAfterTheCleanUp(t *testing.T) {
	const one = "https://one.example"
	locked := make(chan struct{})
	keychain := &fakeKeychain{held: map[string]credentials.Credential{
		one: {Username: "asha", Address: "asha@one.example", Session: &credentials.Session{Value: "kept", Secure: true}},
	}, locked: locked}
	// Kept by this version, in a run whose clean-up was not finished.
	path := writeServers(t, `{"servers": ["`+one+`"], "current": "`+one+`", "notes": {"`+one+`": {"keep": true, "entry": "kept"}}}`)
	s := start(t, path, keychain)
	there := make(chan Here)
	go func() { there <- s.SessionHere(t.Context(), true) }()
	time.Sleep(20 * time.Millisecond)
	close(locked)
	if here := <-there; here != (Here{Held: true, Who: "asha@one.example"}) {
		t.Errorf("signed in with %+v", here)
	}
	done(t, s)
	holdsFor(t, keychain, one, "asha", "kept")
}

func TestAnAddressInNumbers(t *testing.T) {
	for _, host := range []string{"[2001:db8::1]:8443", "[2001:db8::1]"} {
		t.Run(host, func(t *testing.T) { sendsAndDrops(t, host) })
	}
}

func sendsAndDrops(t *testing.T, host string) {
	jar := newSessionJar("https://" + host)
	address := &url.URL{Scheme: "https", Host: host, Path: "/"}
	jar.put("", credentials.Session{Value: "kept", Secure: true}, "asha@one.test")
	cookies := jar.Cookies(address)
	if len(cookies) != 1 {
		t.Fatalf("it is sent %v", cookies)
	}
	if plain := jar.jars[jar.home].Cookies(&url.URL{Scheme: "http", Host: address.Host, Path: "/"}); len(plain) != 0 {
		t.Error("a session for encrypted connections is sent without")
	}
	jar.drop("kept")
	if len(jar.Cookies(address)) != 0 || jar.holds().Value != "" {
		t.Error("the session is still there")
	}
}

// Signing in again as the same person changes nothing the window would say.
func TestTheSamePersonSigningInAgainIsKept(t *testing.T) {
	baraza, keychain, _, s := aKeptMachine(t)
	baraza.change(func() { baraza.who["second"], baraza.gives = "asha@one.test", "second" })
	mustSend(t, s, "/api/auth/some-way")
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "asha", "second")
}

func TestASignInAnsweredByAnotherAddressGivesNoSession(t *testing.T) {
	other := newBaraza(t)
	other.who["other's"], other.gives, other.noCookie = "asha@one.test", "other's", true
	baraza, keychain, _, s := aKeptMachine(t)
	baraza.change(func() {
		baraza.instead = func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
		}
	})
	mustSend(t, s, "/api/auth/some-way")
	if len(other.asked) != 1 {
		t.Fatalf("the other address was asked %q", other.asked)
	}
	baraza.change(func() { baraza.instead = nil })
	mustSend(t, s, "/api/rooms")
	if last := baraza.asked[len(baraza.asked)-1]; last != "/api/rooms first" {
		t.Errorf("it asked %q", last)
	}
	done(t, s)
	holdsFor(t, keychain, baraza.URL, "asha", "first")
}

func TestASessionInAnAnswerIsOnlySentEncryptedWhereItCameSo(t *testing.T) {
	for server, secure := range map[string]bool{"https://one.example": true, "http://localhost:8080": false} {
		jar := newSessionJar(server)
		signedIn(jar, "", &Response{OK: true, own: true, Body: json.RawMessage(
			`{"token":"given","user":{"address":"asha@one.test"}}`)}, false)
		if held := jar.holds(); held.Value != "given" || held.Secure != secure {
			t.Errorf("%s: a session is held as %+v", server, held)
		}
	}
}

/*
An address was once kept as it was typed. It is the same baraza, and what was
kept for it is still there, under the one form an address has now.
*/
func TestABarazaKeptInAnotherSpellingIsTheSame(t *testing.T) {
	const old, now = "https://B\u0430raza.example:443", "https://xn--braza-4ve.example"
	for name, address := range map[string]string{"as typed": old, "as Go wrote it": "https://B%D0%B0raza.example:443"} {
		t.Run(name, func(t *testing.T) {
			keychain := &fakeKeychain{held: map[string]credentials.Credential{
				address: {Username: "asha", Address: "asha@one.example", Session: &credentials.Session{Value: "kept", Secure: true}},
			}}
			path := writeServers(t, `{"servers": ["`+address+`", "`+now+`/"], "current": "`+address+
				`", "notes": {"`+address+`": {"keep": true, "entry": "kept"}}, "tidied": true}`)
			for range 2 {
				s := start(t, path, keychain)
				if here := s.SessionHere(t.Context(), true); here != (Here{Held: true, Who: "asha@one.example"}) {
					t.Errorf("signed in with %+v", here)
				}
				done(t, s)
				if servers := s.Servers(); !slices.Equal(servers, []string{now}) || s.CurrentServer() != now {
					t.Errorf("the list is %q, at %q", servers, s.CurrentServer())
				}
				holdsFor(t, keychain, now, "asha", "kept")
				holdsFor(t, keychain, address, "", "")
			}
		})
	}
}

// Of two spellings of one baraza the one in use now is right, and nothing that
// was to go comes back.
func TestAnotherSpellingBringsNothingBack(t *testing.T) {
	const old, now = "https://one.example:443", "https://one.example"
	session := func(value string) *credentials.Session { return &credentials.Session{Value: value, Secure: true} }
	for name, given := range map[string]struct{ held, notes, session string }{
		"both kept":  {now, `"` + old + `": {"keep": true, "entry": "kept"}, "` + now + `": {"keep": true, "entry": "kept"}`, "new"},
		"signed out": {"", `"` + old + `": {"entry": "stale"}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			keychain := &fakeKeychain{held: map[string]credentials.Credential{old: {Username: "asha", Session: session("old")}}}
			if given.held != "" {
				keychain.held[given.held] = credentials.Credential{Username: "asha", Session: session("new")}
			}
			path := writeServers(t, `{"servers": ["`+old+`"], "current": "`+old+`", "notes": {`+given.notes+`}, "tidied": true}`)
			s := start(t, path, keychain)
			done(t, s)
			who := "asha"
			if given.session == "" {
				who = ""
			}
			holdsFor(t, keychain, now, who, given.session)
			holdsFor(t, keychain, old, "", "")
		})
	}
}

/*
The version before this one kept no list of barazas, and had what was ticked in
the keychain alone. They are on the list at the first start, asked for while the
keychain is still being gone through.
*/
func TestTheListIsFilledFromTheKeychainOnce(t *testing.T) {
	keychain := &fakeKeychain{held: map[string]credentials.Credential{
		"https://one.example": {Username: "asha"},
		"http://two.example":  {Username: "in the clear"},
		"something else":      {Username: "not ours"},
	}}
	path := filepath.Join(t.TempDir(), "servers.json")
	locked := make(chan struct{})
	keychain.set(locked, nil)
	s := start(t, path, keychain)
	time.AfterFunc(50*time.Millisecond, func() { close(locked) })
	if got := s.Servers(); !slices.Equal(got, []string{"https://one.example"}) {
		t.Errorf("on the list are %v", got)
	}
	// None is chosen for them: that would ask it something.
	if got := s.CurrentServer(); got != "" {
		t.Errorf("in use is %q", got)
	}
	done(t, s)

	// One they remove does not come back.
	if err := s.ForgetServer("https://one.example"); err != nil {
		t.Fatal(err)
	}
	done(t, s)
	again := start(t, path, keychain)
	done(t, again)
	if got := again.Servers(); len(got) != 0 {
		t.Errorf("after removing it there are %v", got)
	}
}
