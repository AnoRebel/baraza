/*
Package credentials keeps what lets somebody stay signed in: for each server,
the session it gave them, and who they are there.

Never a password. A session is one application's, ends by itself, and can be
ended from another device; a password is the account itself.

A session is still enough to act as somebody, so it goes in the operating
system's keychain, which is encrypted at rest and unlocked with the person's own
login. Where there is no keychain, nothing is written unless somebody has
explicitly chosen an encrypted file and set a passphrase for it. What never
happens is a quiet fall back to something weaker: the whole point of a keychain
is that its absence is visible.
*/
package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zalando/go-keyring"
)

/*
service is the name these entries appear under.

The product's name, so somebody looking through their keychain sees which
application asked for it. The reverse-domain identifier the application is
packaged with is not used: go-keyring takes a plain service string.
*/
const service = "baraza"

// ErrNoStore is returned when nothing on this machine can hold a credential.
var ErrNoStore = errors.New("no credential store")

// ErrUnreadable is returned for an entry that is there and makes no sense.
var ErrUnreadable = errors.New("the stored credential could not be read")

/*
Credential is what is kept for one server.

Versions before this one kept the password as well. It is not read, and is gone
as soon as the entry is written again.
*/
type Credential struct {
	// Username is what they sign in with, for the form.
	Username string `json:"username"`
	// Address is who the server said they are. Entries from before have none.
	Address string `json:"address,omitempty"`
	// Session is absent once it is over, and in entries from before.
	Session *Session `json:"kept,omitempty"`
}

// Session is the cookie a server gave.
type Session struct {
	Value string `json:"value"`
	// Secure is whether it may only be sent encrypted.
	Secure bool `json:"secure,omitempty"`
	// Ends is when the server said it does, or zero where it did not.
	Ends time.Time `json:"ends,omitzero"`
}

/*
Store holds credentials, or explains why it cannot.

Kind says which backend is in use, so the interface can tell somebody what is
happening rather than leaving them to discover that nothing was remembered.
*/
type Store struct {
	backend secrets
	kind    Kind
}

/*
secrets is what a Store keeps its entries in: the operating system's keychain,
or the encrypted file.

The backend is fixed when the Store is opened, and it is never swapped for
another afterwards. A keychain that stops answering is an error from the next
call, not a reason to look somewhere else or to read the entry as absent.
*/
type secrets interface {
	get(key string) (string, error)
	set(key, value string) error
	remove(key string) error
	keys() ([]string, error)
}

// errNotFound is what a backend says for an entry that is not there.
var errNotFound = errors.New("not found")

/*
keyringBackend is the operating system's keychain, through go-keyring.

It is unlocked first, by us where that is needed: see unlock. What that returns
is called when the keychain has been used.
*/
type keyringBackend struct {
	unlock func() (func(), error)
}

func (k keyringBackend) get(key string) (string, error) {
	lock, err := k.unlock()
	if err != nil {
		return "", err
	}
	defer lock()
	value, err := keyring.Get(service, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", errNotFound
	}
	return value, err
}

func (k keyringBackend) set(key, value string) error {
	lock, err := k.unlock()
	if err != nil {
		return err
	}
	defer lock()
	return keyring.Set(service, key, value)
}

func (k keyringBackend) remove(key string) error {
	lock, err := k.unlock()
	if err != nil {
		return err
	}
	defer lock()
	err = keyring.Delete(service, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return errNotFound
	}
	return err
}

func (k keyringBackend) keys() ([]string, error) {
	lock, err := k.unlock()
	if err != nil {
		return nil, err
	}
	defer lock()
	return keyring.ListUsers(service)
}

// Kind is where credentials are being kept.
type Kind string

const (
	// KindKeychain is the operating system's own store, which is what this
	// wants: encrypted at rest and unlocked by the person's login.
	KindKeychain Kind = "keychain"
	/*
		KindEncryptedFile is a file encrypted with a passphrase somebody chose.

		Only ever used when it has been asked for. It is weaker than a keychain
		in one specific way — the passphrase is typed into this application
		rather than held by the operating system — and stronger than the
		alternative of not remembering anything, which is a judgement only the
		person using it can make.
	*/
	KindEncryptedFile Kind = "encrypted-file"
	// KindNone means nothing is stored and signing in happens every launch.
	KindNone Kind = "none"
)

/*
Open finds the operating system's keychain.

Returns ErrNoStore where there is none — a headless Linux machine with no
secret service running, most often. That is not a failure to hide: the caller
says so and offers the alternatives, because somebody who thinks they are being
remembered and is not will assume the application is broken.
*/
func Open() (*Store, error) { return open(unlock) }

func open(unlock func() (func(), error)) (*Store, error) {
	/*
		go-keyring has no open step, so ask it something. An absent entry is
		the healthy answer; anything else means there is no usable keychain,
		and there is no quiet fall back to a file here — that is
		OpenEncryptedFile, which somebody has to ask for.
	*/
	backend := keyringBackend{unlock}
	if _, err := backend.get("keychain-probe"); err != nil && !errors.Is(err, errNotFound) {
		return nil, fmt.Errorf("%w: %v", ErrNoStore, err)
	}

	return &Store{backend: backend, kind: KindKeychain}, nil
}

/*
OpenEncryptedFile opens a file encrypted with a passphrase.

Only for somebody who has been told there is no keychain and has chosen this
rather than signing in each time. The passphrase is not stored anywhere: losing
it means the file cannot be read, which is what makes it worth having.
*/
func OpenEncryptedFile(directory string, passphrase func() (string, error)) (*Store, error) {
	if directory == "" {
		return nil, errors.New("no directory was given for the encrypted file")
	}

	secret, err := passphrase()
	if err != nil {
		return nil, fmt.Errorf("the encrypted file could not be opened: %w", err)
	}
	backend, err := openFileBackend(directory, secret)
	if err != nil {
		return nil, fmt.Errorf("the encrypted file could not be opened: %w", err)
	}

	return &Store{backend: backend, kind: KindEncryptedFile}, nil
}

// Kind reports where this store keeps things.
func (s *Store) Kind() Kind {
	if s == nil {
		return KindNone
	}
	return s.kind
}

/*
Save records the credential for one server.

Keyed by the server's checked origin, so two servers never share an entry and
removing one leaves the others alone.
*/
func (s *Store) Save(server string, credential Credential) error {
	if s == nil {
		return ErrNoStore
	}

	encoded, err := json.Marshal(credential)
	if err != nil {
		return fmt.Errorf("encoding the credential: %w", err)
	}

	return s.backend.set(server, string(encoded))
}

/*
Load returns what is held for one server.

A missing entry is not an error: somebody who has not signed in to this server
has no credential, which is the ordinary case on a first launch.
*/
func (s *Store) Load(server string) (Credential, bool, error) {
	if s == nil {
		return Credential{}, false, ErrNoStore
	}

	value, err := s.backend.get(server)
	if errors.Is(err, errNotFound) {
		return Credential{}, false, nil
	}
	if err != nil {
		return Credential{}, false, fmt.Errorf("reading the credential: %w", err)
	}

	var credential Credential
	if err := json.Unmarshal([]byte(value), &credential); err != nil {
		/*
			Unreadable rather than absent: reported, because the difference
			matters when somebody is wondering why they keep being asked. Not
			with the parser's words, which quote what they are about.
		*/
		return Credential{}, false, ErrUnreadable
	}

	return credential, true, nil
}

// Servers lists those something is held for.
func (s *Store) Servers() ([]string, error) {
	if s == nil {
		return nil, ErrNoStore
	}
	servers, err := s.backend.keys()
	if err != nil {
		return nil, fmt.Errorf("listing the credentials: %w", err)
	}
	return servers, nil
}

/*
Forget removes what is held for one server.

Called when somebody signs out or removes a server. A missing entry is success:
the intent is that nothing be held, and it is not.
*/
func (s *Store) Forget(server string) error {
	if s == nil {
		return ErrNoStore
	}

	err := s.backend.remove(server)

	// Absent is success: signing out twice must not look like a failure.
	if err == nil || errors.Is(err, errNotFound) {
		return nil
	}
	return fmt.Errorf("removing the credential: %w", err)
}

/*
Advice explains what to do about a machine with no keychain.

Kept next to the code that discovers the problem, so the words somebody reads
and the condition that produced them cannot drift apart.
*/
func Advice() string {
	var advice strings.Builder

	advice.WriteString("Baraza could not reach a keychain on this machine, so it cannot ")
	advice.WriteString("remember you between launches.\n\n")
	/*
		Not running is the common case rather than not installed — a desktop
		session normally starts one at login, and a machine reached over SSH
		or running a bare window manager often has none. Saying "install"
		alone sends somebody to install what they already have.
	*/
	advice.WriteString("On Linux this usually means the keyring service is not running. ")
	advice.WriteString("gnome-keyring or KDE Wallet provides one; starting it, or ")
	advice.WriteString("signing out and in again, is normally enough. Installing it is ")
	advice.WriteString("only needed if neither is present.\n\n")
	advice.WriteString("You can carry on without it — you will just have to sign in ")
	advice.WriteString("each time — or store your session in a file encrypted with a ")
	advice.WriteString("passphrase you choose.")

	return advice.String()
}
