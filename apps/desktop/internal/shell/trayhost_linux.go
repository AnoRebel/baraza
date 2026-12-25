//go:build linux

package shell

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
)

/*
TrayShown reports whether this desktop is showing tray icons right now.

On Linux that is somebody else's job: a panel, or an extension, which announces
itself on the session bus. Plenty of desktops have none, and one that has can
lose it, so it is asked each time rather than remembered. Not being able to ask
is a no: the icon goes over the same bus.
*/
func TrayShown() bool {
	ctx, done := context.WithTimeout(context.Background(), 2*time.Second)
	defer done()

	bus, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return false
	}
	defer bus.Close()

	var shown bool
	err = bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0,
		"org.kde.StatusNotifierWatcher").Store(&shown)
	return err == nil && shown
}
