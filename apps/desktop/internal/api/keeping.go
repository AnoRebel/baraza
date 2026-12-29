package api

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AnoRebel/baraza/apps/desktop/internal/credentials"
	"github.com/AnoRebel/baraza/apps/desktop/internal/guard"
)

/*
Staying signed in from one start to the next, for somebody who ticked "Keep me
signed in on this machine".

The keychain holds the session, and the list of barazas on disk holds only
whether there is one that may be used: see note. The keychain can take as long
as somebody needs to unlock it, so it is never waited for with anything held
that the window needs, and what has to be true at once is written on the list
first.
*/

// keeper is where sessions are kept: a *credentials.Store.
type keeper interface {
	Kind() credentials.Kind
	Save(server string, credential credentials.Credential) error
	Load(server string) (credentials.Credential, bool, error)
	Forget(server string) error
	Servers() ([]string, error)
}

/*
note is what the list of barazas says about keeping somebody signed in at one.
Neither who nor with what.
*/
type note struct {
	// Keep is whether that was last asked for there.
	Keep  bool  `json:"keep,omitempty"`
	Entry entry `json:"entry,omitempty"`
}

// entry is what is known of what the keychain holds for a server.
type entry string

const (
	// There is nothing.
	entryNone entry = ""
	// What is there may be used.
	entryKept entry = "kept"
	// What may be there is not to be used: it is to go, or to be written over.
	entryStale entry = "stale"
)

type keeping struct {
	/*
		chain is held while the keychain is used, one thing at a time: it may be
		asking somebody to unlock it. Never taken with the service's own lock
		held.
	*/
	chain sync.Mutex
	open  func() (keeper, error)
	store keeper
	// Closed when what was last given to the keychain to do is over, which is
	// when the next begins.
	turns sync.Mutex
	last  chan struct{}

	// The rest is guarded by the service's lock.

	notes map[string]note
	// Whether what earlier versions kept has been gone through.
	tidied bool
	// What the keychain is to hold, and holds as soon as its note says so.
	wanted map[string]credentials.Credential
	// Closed once the keychain has been asked about a server in this run.
	looked map[string]chan struct{}
}

// startsWithin is how long the application waits for the keychain before it
// opens as if nothing were kept.
const startsWithin = 3 * time.Second

/*
KeepSessionsIn says where sessions are kept, and begins with what is there. A
function rather than a method, so that it is not bound, and called once this is
known to be the only copy of the application running.
*/
func KeepSessionsIn(s *Service, open func() (*credentials.Store, error)) {
	keepSessionsIn(s, func() (keeper, error) { return open() })
}

func keepSessionsIn(s *Service, open func() (keeper, error)) {
	s.mu.Lock()
	s.keeping.open = open
	current, tidied := s.current, s.keeping.tidied
	stale := []string{}
	for server, note := range s.keeping.notes {
		if note.Entry == entryStale {
			stale = append(stale, server)
		}
	}
	if !tidied {
		// Also where none is in use, for whoever asks what is on the list.
		s.keeping.looked[current] = make(chan struct{})
	}
	s.mu.Unlock()

	if !tidied {
		s.inKeychain(func(store keeper) {
			// However the tidying went, or whoever waits would do so in vain.
			defer func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				if waited := s.keeping.looked[current]; waited != nil {
					// Whoever waits goes on waiting if there is one to ask for.
					delete(s.keeping.looked, current)
					s.look(current)
					close(waited)
				}
			}()
			s.tidy(store)
		})
	}
	s.mu.Lock()
	s.look(current)
	s.mu.Unlock()
	for _, server := range stale {
		s.settle(server)
	}
}

/*
inKeychain does something with the keychain in its own time, one after another
and in the order asked for.
There is no store where there is no keychain, or somebody did not unlock it: that
is asked once, so that nobody is asked for the same password again and again.
*/
func (s *Service) inKeychain(do func(store keeper)) {
	// Given a moment to finish when the application closes, and no more: what is
	// left undone is done at the next start.
	s.downloads.Add(1)
	over := make(chan struct{})
	s.keeping.turns.Lock()
	before := s.keeping.last
	s.keeping.last = over
	s.keeping.turns.Unlock()
	go func() {
		defer s.downloads.Done()
		defer close(over)
		if before != nil {
			<-before
		}
		s.keeping.chain.Lock()
		defer s.keeping.chain.Unlock()
		guard.Run("using the keychain", func() { do(s.opened()) })
	}()
}

// opened is the store, opened the first time it is needed. Called with the chain
// held.
func (s *Service) opened() keeper {
	s.mu.Lock()
	open := s.keeping.open
	s.keeping.open = nil
	s.mu.Unlock()
	if open != nil {
		// One that cannot even be asked is no store, or whoever waits for its
		// answer would do so in vain.
		var store keeper
		err := errors.New("it could not be opened")
		guard.Run("opening the keychain", func() { store, err = open() })
		if err != nil {
			log.Printf("baraza: nobody can be kept signed in on this machine: %v", err)
		} else {
			s.keeping.store = store
		}
	}
	if s.keeping.store == nil {
		return (*credentials.Store)(nil)
	}
	return s.keeping.store
}

/*
tidy goes through what earlier versions left: a password for every baraza, which
goes, and a username, which stays. A session no note speaks for goes too. What
is under another spelling of an address is moved to the one there is. The first
versions kept no list of barazas, so one that is only here is put on it.

Every entry is written again until all have been, whatever has happened there
since: somebody may have made a choice while the keychain was locked. Only what
is to go anyway is left to settle, which has its turn after this.
*/
func (s *Service) tidy(store keeper) {
	servers, err := store.Servers()
	if err != nil {
		if !errors.Is(err, credentials.ErrNoStore) {
			log.Printf("baraza: what is in the keychain could not be gone through: %v", err)
		}
		return
	}
	done := true
	for _, from := range servers {
		checked, err := ParseAddress(from)
		if err != nil {
			continue
		}
		server := checked.URL
		s.mu.RLock()
		entry := s.keeping.notes[server].Entry
		s.mu.RUnlock()
		if from != server && (entry == entryStale || slices.Contains(servers, server)) {
			// The same one in an earlier spelling, and of no more use.
			if err := store.Forget(from); err != nil {
				log.Printf("baraza: what was kept for %s could not be taken away: %v", server, err)
				done = false
			}
			continue
		}
		if entry == entryStale {
			continue
		}
		held, _, err := store.Load(from)
		if errors.Is(err, credentials.ErrUnreadable) {
			err = store.Forget(from)
		} else if err == nil {
			if entry != entryKept {
				held.Session = nil
			}
			err = store.Save(server, held)
			if err == nil && from != server {
				servers = append(servers, server)
				err = store.Forget(from)
			}
		}
		if err != nil {
			log.Printf("baraza: what is kept for %s could not be written again: %v", server, err)
			done = false
			continue
		}
		s.mu.Lock()
		// Unless somebody has signed in there, or taken the tick away, which
		// says what is to become of the entry. Otherwise it is there because the
		// box was ticked, if only in a version that did not note it.
		if s.keeping.notes[server].Entry == entryNone && held.Username != "" {
			s.keeping.notes[server] = note{Keep: true, Entry: entryKept}
			s.keeping.wanted[server] = held
			if !s.removed[server] && !slices.Contains(s.order, server) {
				s.order = append(s.order, server)
			}
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	s.keeping.tidied = done
	s.keepServers()
	s.mu.Unlock()
}

/*
look asks the keychain, once in a run, for the session kept for a server, and
uses it unless somebody has signed in there meanwhile. Called with the lock held.
*/
func (s *Service) look(server string) {
	if s.keeping.notes[server].Entry != entryKept || s.keeping.looked[server] != nil {
		return
	}
	looked := make(chan struct{})
	s.keeping.looked[server] = looked
	s.inKeychain(func(store keeper) {
		defer close(looked)
		held, found, err := store.Load(server)

		s.mu.Lock()
		defer s.mu.Unlock()
		if s.keeping.notes[server].Entry != entryKept {
			return
		}
		switch {
		case err != nil:
			// Locked, or refusing. It is still there the next time.
			log.Printf("baraza: what is kept for %s could not be read: %v", server, err)
		case !found:
			// Somebody took it out themselves.
			s.keeping.notes[server] = note{Keep: true}
			s.keepServers()
		default:
			s.keeping.wanted[server] = held
			if jar := s.jarOf(server); jar != nil && held.Session != nil {
				jar.put("", *held.Session, held.Address)
			}
		}
	})
}

/*
settle makes the keychain hold what it is to hold. As it is when its turn comes:
what was asked for last is what happens, however long the keychain took.
*/
func (s *Service) settle(server string) {
	s.inKeychain(func(store keeper) {
		s.mu.RLock()
		stale := s.keeping.notes[server].Entry == entryStale
		want, keep := s.keeping.wanted[server]
		s.mu.RUnlock()
		if !stale {
			return
		}

		var err error
		if keep {
			err = store.Save(server, want)
		} else {
			err = store.Forget(server)
		}
		if err != nil {
			// Not used the next time either, and tried again then.
			log.Printf("baraza: what is kept for %s could not be changed: %v", server, err)
			return
		}

		s.mu.Lock()
		defer s.mu.Unlock()
		now := s.keeping.notes[server]
		if after, still := s.keeping.wanted[server]; still != keep || after != want || now.Entry != entryStale {
			// Changed meanwhile, and whoever changed it is waiting for a turn.
			return
		}
		now.Entry = entryNone
		if keep {
			now.Entry = entryKept
		}
		s.note(server, now)
	})
}

// note writes down what is known of a server. Called with the lock held.
func (s *Service) note(server string, now note) {
	if now == s.keeping.notes[server] {
		return
	}
	if now == (note{}) {
		delete(s.keeping.notes, server)
	} else {
		s.keeping.notes[server] = now
	}
	s.keepServers()
}

// want says what the keychain is to hold for a server. Called with the lock held.
func (s *Service) want(server, address string, session *credentials.Session) {
	username, _, _ := strings.Cut(address, "@")
	credential := credentials.Credential{Username: username, Address: address, Session: session}
	s.keeping.wanted[server] = credential
	s.note(server, note{Keep: true, Entry: entryStale})
	s.settle(server)
}

/*
letGo takes what is kept for a server away. It is not used from this moment, even
if the keychain cannot be asked before the application ends. Called with the lock
held.
*/
func (s *Service) letGo(server string, keep bool) {
	delete(s.keeping.wanted, server)
	now := s.keeping.notes[server]
	now.Keep = keep
	// Until what earlier versions left has been gone through, there may be an
	// entry nothing is known of.
	if now.Entry != entryNone || !s.keeping.tidied {
		now.Entry = entryStale
		s.settle(server)
	}
	s.note(server, now)
}

// jarOf holds a server's session, or nil where it was not used in this run.
// Called with the lock held.
func (s *Service) jarOf(server string) *sessionJar {
	client := s.clients[server]
	if client == nil {
		return nil
	}
	jar, _ := client.Jar.(*sessionJar)
	return jar
}

/*
keepSignedIn keeps the session somebody has, if that was asked for, and
otherwise takes away what was kept for whoever was there. Heard each time the
window learns who is signed in, which may be from the session that was kept.
*/
func (s *Service) keepSignedIn(server, address string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	jar := s.jarOf(server)
	if jar == nil {
		return
	}
	session := jar.toKeep(address)
	if session.Value == "" {
		return
	}
	if !s.keeping.notes[server].Keep {
		s.letGo(server, false)
		return
	}
	held := s.keeping.wanted[server]
	if held.Session == nil || held.Session.Value != session.Value || held.Address != address {
		s.want(server, address, &session)
	}
}

// sessionOver takes a session away that the server says is over, and leaves who
// had it.
func (s *Service) sessionOver(server, value string) {
	defer s.hangUp()
	s.mu.Lock()
	defer s.mu.Unlock()
	if jar := s.jarOf(server); jar != nil {
		jar.drop(value)
	}
	held := s.keeping.wanted[server]
	if value != "" && held.Session != nil && held.Session.Value == value {
		s.want(server, held.Address, nil)
	}
}

/*
CredentialStorage reports where sessions are kept, so the interface can say so.
It waits for the keychain, which may be asking somebody to unlock it.

"none" is the answer that needs explaining, and CredentialAdvice is what to
say about it.
*/
func (s *Service) CredentialStorage() string {
	s.keeping.chain.Lock()
	defer s.keeping.chain.Unlock()
	return string(s.opened().Kind())
}

// CredentialAdvice explains a machine with nowhere to keep a session.
func (s *Service) CredentialAdvice() string {
	return credentials.Advice()
}

/*
UseEncryptedFile switches to a file encrypted with a passphrase.

Only reached when somebody has been told there is no keychain and has chosen
this rather than signing in each time. The passphrase is not kept: losing it
means the file cannot be read, which is what makes it worth having.
*/
func (s *Service) UseEncryptedFile(directory, passphrase string) error {
	store, err := credentials.OpenEncryptedFile(directory, func() (string, error) {
		return passphrase, nil
	})
	if err != nil {
		return err
	}

	s.keeping.chain.Lock()
	defer s.keeping.chain.Unlock()
	s.opened()
	s.keeping.store = store
	return nil
}

/*
KeepSignedIn is somebody ticking "Keep me signed in on this machine" for the
current server, or no longer. It holds for every way of signing in there, and
for the next time. What is kept goes as soon as it is unticked.
*/
func (s *Service) KeepSignedIn(keep bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == "" {
		return
	}
	if !keep {
		s.letGo(s.current, false)
		return
	}
	now := s.keeping.notes[s.current]
	now.Keep = true
	s.note(s.current, now)
}

// Recalled is what the sign-in form starts with.
type Recalled struct {
	// Username is empty where nobody is known, or the keychain has not said.
	Username string `json:"username"`
	Keep     bool   `json:"keep"`
}

/*
Recall returns what is known of who was last kept signed in at the current
server: their username, and nothing that would let anybody act as them.
*/
func (s *Service) Recall(ctx context.Context) Recalled {
	server := s.CurrentServer()
	s.waitForKeychain(ctx, server, startsWithin)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Recalled{Username: s.keeping.wanted[server].Username, Keep: s.keeping.notes[server].Keep}
}

// waitForKeychain waits until the keychain has been asked about a server, for so
// long at most, or as long as it takes where that is zero.
func (s *Service) waitForKeychain(ctx context.Context, server string, most time.Duration) {
	if most > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, most)
		defer cancel()
	}
	for {
		s.mu.RLock()
		looked := s.keeping.looked[server]
		s.mu.RUnlock()
		if looked == nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-looked:
		}
		s.mu.RLock()
		same := s.keeping.looked[server] == looked
		s.mu.RUnlock()
		if same {
			return
		}
	}
}

// Here is whether there is a session at the current server, and whose, as far as
// is known without asking it.
type Here struct {
	Held bool   `json:"held"`
	Who  string `json:"who"`
}

/*
SessionHere says it once the keychain has been asked for one, or after a few
seconds without an answer. Patiently, it waits for as long as somebody takes to
unlock the keychain.
*/
func (s *Service) SessionHere(ctx context.Context, patiently bool) Here {
	server := s.CurrentServer()
	most := startsWithin
	if patiently {
		most = 0
	}
	s.waitForKeychain(ctx, server, most)
	_, session := s.frozen(server)
	if session == "" {
		return Here{}
	}
	who := s.signedInTo(server)
	if who == "" {
		s.mu.RLock()
		who = s.keeping.wanted[server].Address
		s.mu.RUnlock()
	}
	return Here{Held: true, Who: who}
}

// notesOf are those of a list read from disk that make sense, by the one form
// an address has.
func notesOf(kept map[string]note) map[string]note {
	notes := map[string]note{}
	for server, note := range kept {
		checked, err := ParseAddress(server)
		if err != nil || !slices.Contains([]entry{entryNone, entryKept, entryStale}, note.Entry) {
			continue
		}
		if _, there := kept[checked.URL]; there && checked.URL != server {
			continue
		}
		notes[checked.URL] = note
	}
	return notes
}
