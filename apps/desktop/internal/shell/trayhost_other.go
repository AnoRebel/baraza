//go:build !linux

package shell

// TrayShown reports whether tray icons are shown, which here they always are.
func TrayShown() bool { return true }
