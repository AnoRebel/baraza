package shell

import (
	"bufio"
	"os/exec"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

// ownBus starts a session bus of the test's own, never the person's.
func ownBus(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("there is no dbus-daemon here")
	}
	daemon := exec.CommandContext(t.Context(), "dbus-daemon", "--session", "--nofork", "--print-address")
	out, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = daemon.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(address)
}

/*
There is a tray while something shows one, and not before or after.
*/
func TestATrayIsThereWhileSomethingShowsIt(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	if TrayShown() {
		t.Error("there is a tray with no session bus")
	}

	t.Setenv("DBUS_SESSION_BUS_ADDRESS", ownBus(t))
	if TrayShown() {
		t.Error("there is a tray on a desktop that shows none")
	}

	panel, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer panel.Close()
	if _, err := panel.RequestName("org.kde.StatusNotifierWatcher", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	if !TrayShown() {
		t.Error("a panel shows the tray and there is said to be none")
	}

	if _, err := panel.ReleaseName("org.kde.StatusNotifierWatcher"); err != nil {
		t.Fatal(err)
	}
	if TrayShown() {
		t.Error("the panel is gone and the tray is said to be there")
	}
}
