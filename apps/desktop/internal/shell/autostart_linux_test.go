package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// inAnAppImage has the test itself run from an AppImage at image, with a
// settings folder of its own.
func inAnAppImage(t *testing.T, image string) (service *StartupService, entry string) {
	t.Helper()
	config := t.TempDir()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPIMAGE", image)
	t.Setenv("APPDIR", filepath.Dir(program))
	// Without an application: an AppImage must not reach what Wails does.
	return NewStartupService(nil, filepath.Join(config, "startup.json")),
		filepath.Join(config, "autostart", "net.anorebel.baraza.desktop")
}

/*
What is registered is the AppImage, not the file inside it that is running,
which is somewhere else at the next login.
*/
func TestAnAppImageOpensAtLogin(t *testing.T) {
	service, entry := inAnAppImage(t, "/home/amina/My apps/Baraza 100%.AppImage")

	if service.OpensAtLogin() {
		t.Error("it opens at login without having been asked")
	}
	if err := service.SetOpensAtLogin(true); err != nil {
		t.Fatalf("turning it on: %v", err)
	}
	written, err := os.ReadFile(entry)
	if err != nil {
		t.Fatalf("nothing was registered: %v", err)
	}
	if want := "\nExec=\"/home/amina/My apps/Baraza 100%%.AppImage\"\n"; !strings.Contains(string(written), want) {
		t.Errorf("what was registered is\n%s", written)
	}
	if !service.OpensAtLogin() {
		t.Error("it is registered and says it is not")
	}

	if err := service.SetOpensAtLogin(false); err != nil {
		t.Fatalf("turning it off: %v", err)
	}
	if _, err := os.Stat(entry); !os.IsNotExist(err) {
		t.Error("it is still registered after being turned off")
	}
	if err := service.SetOpensAtLogin(false); err != nil {
		t.Errorf("turning off what is off: %v", err)
	}
}

func TestSwitchedOffInTheDesktopsOwnSettings(t *testing.T) {
	service, entry := inAnAppImage(t, "/home/amina/Baraza.AppImage")
	if err := service.SetOpensAtLogin(true); err != nil {
		t.Fatal(err)
	}
	written, _ := os.ReadFile(entry)
	if err := os.WriteFile(entry, append(written, "Hidden=true\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if service.OpensAtLogin() {
		t.Error("the desktop will not open it, and it says it opens")
	}
}

// Started from another application's AppImage, this is not that application.
func TestAnotherApplicationsAppImageIsNotThisOne(t *testing.T) {
	t.Setenv("APPIMAGE", "/home/amina/Terminal.AppImage")
	t.Setenv("APPDIR", t.TempDir())
	if image := runningAppImage(); image != "" {
		t.Errorf("it takes itself for %s", image)
	}
}

func TestACommandIsQuotedAsTheSpecificationAsks(t *testing.T) {
	if got, want := loginCommand("/a$b\\c\"d"), `Exec="/a\\$b\\\\c\\"d"`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}
