package credentials

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	ss "github.com/zalando/go-keyring/secret_service"
)

// Nothing here may reach the keychain of whoever runs it, unless asked to.
func TestMain(m *testing.M) {
	if os.Getenv("BARAZA_TEST_KEYCHAIN") == "" {
		_ = os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	}
	os.Exit(m.Run())
}

/*
ownBus starts a session bus of the test's own, and points this process at it. It
starts nothing by itself, least of all the keychain of this machine.
*/
func ownBus(t *testing.T) (stop func()) {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("there is no dbus-daemon here")
	}
	folder := t.TempDir()
	config := filepath.Join(folder, "bus.conf")
	if err := os.WriteFile(config, []byte(`<busconfig><type>session</type><listen>unix:dir=`+folder+`</listen>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600); err != nil {
		t.Fatal(err)
	}
	daemon := exec.CommandContext(t.Context(), "dbus-daemon", "--config-file="+config, "--nofork", "--print-address")
	out, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	stop = sync.OnceFunc(func() { _ = daemon.Process.Kill(); _ = daemon.Wait() })
	t.Cleanup(stop)
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	return stop
}

const (
	itsCollection = dbus.ObjectPath("/org/freedesktop/secrets/collection/login")
	itsItem       = itsCollection + "/1"
	itsPrompt     = dbus.ObjectPath("/org/freedesktop/secrets/prompt/1")
)

// lockedKeychain is a Secret Service with one entry, locked until its question
// is answered.
type lockedKeychain struct {
	bus    *dbus.Conn
	mu     sync.Mutex
	locked bool
	// How often it asked, and each time it does.
	times int
	asked chan struct{}
}

func (k *lockedKeychain) Unlock(what []dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.locked {
		return []dbus.ObjectPath{}, itsPrompt, nil
	}
	return what, noPrompt, nil
}

func (k *lockedKeychain) Prompt(string) *dbus.Error {
	k.mu.Lock()
	k.times++
	k.mu.Unlock()
	k.asked <- struct{}{}
	return nil
}

func (k *lockedKeychain) answer(dismissed bool) {
	k.mu.Lock()
	k.locked = dismissed
	k.mu.Unlock()
	_ = k.bus.Emit(itsPrompt, promptCompleted, dismissed, dbus.MakeVariant([]dbus.ObjectPath{itsCollection}))
}

func (*lockedKeychain) OpenSession(string, dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
	return dbus.MakeVariant(""), "/org/freedesktop/secrets/session/1", nil
}

func (*lockedKeychain) Close() *dbus.Error { return nil }

func (*lockedKeychain) SearchItems(map[string]string) ([]dbus.ObjectPath, *dbus.Error) {
	return []dbus.ObjectPath{itsItem}, nil
}

func (*lockedKeychain) GetSecret(session dbus.ObjectPath) (ss.Secret, *dbus.Error) {
	return ss.NewSecret(session, `{"username":"asha"}`), nil
}

func (*lockedKeychain) Get(string, string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant([]dbus.ObjectPath{itsCollection}), nil
}

func newLockedKeychain(t *testing.T) *lockedKeychain {
	t.Helper()
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bus.Close() })
	k := &lockedKeychain{bus: bus, locked: true, asked: make(chan struct{}, 9)}
	for face, path := range map[string]dbus.ObjectPath{
		secretService:                       secretsPath,
		"org.freedesktop.DBus.Properties":   secretsPath,
		"org.freedesktop.Secret.Collection": itsCollection,
		"org.freedesktop.Secret.Item":       itsItem,
		secretPrompt:                        itsPrompt,
		"org.freedesktop.Secret.Session":    "/org/freedesktop/secrets/session/1",
	} {
		if err := bus.Export(k, path, face); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := bus.RequestName(secretsName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return k
}

type loaded struct {
	held  Credential
	found bool
	err   error
}

func load(store *Store) <-chan loaded {
	got := make(chan loaded, 1)
	go func() {
		held, found, err := store.Load("https://one.example")
		got <- loaded{held, found, err}
	}()
	return got
}

func soon[T any](t *testing.T, what string, from <-chan T) (got T) {
	t.Helper()
	select {
	case got = <-from:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: nothing happened", what)
	}
	return got
}

/*
The person takes a while, and other things happen on the bus meanwhile: the
application takes a name for its tray, which it is told of on the connection it
shares.
*/
func TestTheKeychainIsWaitedForWhateverElseHappens(t *testing.T) {
	ownBus(t)
	keychain := newLockedKeychain(t)
	got := load(&Store{backend: keyringBackend{unlock}, kind: KindKeychain})
	soon(t, "asking", keychain.asked)

	shared, err := dbus.SessionBus()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shared.RequestName("org.kde.StatusNotifierItem-1-1", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	// Another question of the same service, answered.
	_ = keychain.bus.Emit("/org/freedesktop/secrets/prompt/2", promptCompleted, false, dbus.MakeVariant(""))
	select {
	case early := <-got:
		t.Fatalf("it did not wait for the answer: %+v", early)
	case <-time.After(200 * time.Millisecond):
	}

	keychain.answer(false)
	if now := soon(t, "unlocking", got); now.err != nil || now.held.Username != "asha" {
		t.Errorf("once unlocked: %+v", now)
	}
	if keychain.times != 1 {
		t.Errorf("the person was asked %d times", keychain.times)
	}
}

func TestAKeychainThatIsNotUnlocked(t *testing.T) {
	for name, ends := range map[string]func(k *lockedKeychain, stopBus func()){
		"the person says no":   func(k *lockedKeychain, _ func()) { k.answer(true) },
		"its service goes":     func(k *lockedKeychain, _ func()) { _ = k.bus.Close() },
		"the session bus goes": func(_ *lockedKeychain, stopBus func()) { stopBus() },
	} {
		t.Run(name, func(t *testing.T) {
			stopBus := ownBus(t)
			keychain := newLockedKeychain(t)
			got := load(&Store{backend: keyringBackend{unlock}, kind: KindKeychain})
			soon(t, "asking", keychain.asked)
			ends(keychain, stopBus)
			// Not that there is nothing: what is there stays there.
			if now := soon(t, "giving up", got); now.err == nil || now.found {
				t.Errorf("it says %+v", now)
			}
		})
	}
}
