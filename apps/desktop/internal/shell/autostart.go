package shell

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

/*
Opening at login, for an AppImage.

Registering is left to Wails everywhere else. It registers the program that is
running, and inside an AppImage that is a file in a folder mounted for this run
only: gone at the next login, and different each time it is compared. What has
to be registered is the AppImage itself.
*/

/*
runningAppImage is the AppImage this is running from, or "".

Being told of one is not enough: a program started from another application's
AppImage inherits its name. It counts only where this program is inside it.
*/
func runningAppImage() string {
	image, folder := os.Getenv("APPIMAGE"), os.Getenv("APPDIR")
	if runtime.GOOS != "linux" || image == "" || folder == "" {
		return ""
	}
	program, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(folder); err == nil {
		folder = real
	}
	if inside, err := filepath.Rel(folder, program); err != nil || strings.HasPrefix(inside, "..") {
		return ""
	}
	return image
}

// loginEntryPath is where a desktop looks for what to open at login.
func loginEntryPath() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(config, "autostart", loginEntryName+".desktop"), nil
}

/*
loginCommand is the line that opens an AppImage, quoted as the Desktop Entry
Specification asks: once for the command, then again for the file it is in.
*/
func loginCommand(image string) string {
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, `%`, `%%`).Replace(image)
	return `Exec="` + strings.ReplaceAll(quoted, `\`, `\\`) + `"`
}

func registerAppImage(image string) error {
	if strings.ContainsFunc(image, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return errors.New("the name of the AppImage cannot be written in a login entry")
	}
	path, err := loginEntryPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte("[Desktop Entry]\nType=Application\nName=Baraza\n"+
		loginCommand(image)+"\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"), 0o644)
}

// appImageRegistered reports whether this AppImage opens at login. An entry
// for another copy, or one a desktop's own settings switched off, does not.
func appImageRegistered(image string) bool {
	path, err := loginEntryPath()
	if err != nil {
		return false
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	opens := false
	for line := range strings.Lines(string(contents)) {
		switch strings.TrimSpace(line) {
		case loginCommand(image):
			opens = true
		case "Hidden=true", "X-GNOME-Autostart-enabled=false":
			return false
		}
	}
	return opens
}

func unregisterAppImage() error {
	path, err := loginEntryPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
