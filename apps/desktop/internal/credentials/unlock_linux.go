package credentials

import (
	"errors"
	"fmt"

	"github.com/godbus/dbus/v5"
	ss "github.com/zalando/go-keyring/secret_service"
)

const (
	secretsName     = "org.freedesktop.secrets"
	secretsPath     = "/org/freedesktop/secrets"
	secretService   = "org.freedesktop.Secret.Service"
	secretPrompt    = "org.freedesktop.Secret.Prompt"
	noPrompt        = dbus.ObjectPath("/")
	promptCompleted = secretPrompt + ".Completed"
)

var errNotUnlocked = errors.New("the keychain was not unlocked")

/*
unlock asks the person to unlock their keychain, if it is locked, and waits for
as long as they take.

go-keyring does this too, on the connection to the session bus that the whole
application shares, and takes the first signal that arrives there for the
answer. Others do arrive: the tray's, and the bus's own when a name is taken. It
would then say that the keychain cannot be opened while the question is still on
the screen. So this has a connection of its own and waits for the answer to this
question. go-keyring then finds the keychain unlocked, and asks nothing.

The connection stays until the keychain has been used, as a service may lock
again when whoever unlocked it has gone.
*/
func unlock() (func(), error) {
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	if err := unlockOn(bus); err != nil {
		_ = bus.Close()
		return nil, err
	}
	return func() { _ = bus.Close() }, nil
}

func unlockOn(bus *dbus.Conn) error {
	// The same collection go-keyring is about to use, found in its way.
	shared, err := ss.NewSecretService()
	if err != nil {
		return err
	}
	collection := shared.GetLoginCollection().Path()

	var unlocked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	err = bus.Object(secretsName, secretsPath).
		Call(secretService+".Unlock", 0, []dbus.ObjectPath{collection}).Store(&unlocked, &prompt)
	if err != nil || prompt == noPrompt {
		return err
	}

	// Before it is asked, so that the answer is not missed.
	signals := make(chan *dbus.Signal, 16)
	bus.Signal(signals)
	// If the service goes away, no answer is coming.
	if err := errors.Join(
		bus.AddMatchSignal(dbus.WithMatchObjectPath(prompt), dbus.WithMatchInterface(secretPrompt)),
		bus.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"),
			dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, secretsName)),
	); err != nil {
		return err
	}
	if err := bus.Object(secretsName, prompt).Call(secretPrompt+".Prompt", 0, "").Err; err != nil {
		return err
	}

	for signal := range signals {
		if signal.Name == "org.freedesktop.DBus.NameOwnerChanged" {
			return fmt.Errorf("%w: its service has gone", errNotUnlocked)
		}
		if signal.Path != prompt || signal.Name != promptCompleted {
			continue
		}
		if len(signal.Body) == 0 || signal.Body[0] != false {
			return errNotUnlocked
		}
		return nil
	}
	return fmt.Errorf("%w: the session bus has gone", errNotUnlocked)
}
