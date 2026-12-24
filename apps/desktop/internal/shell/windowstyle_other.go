//go:build !linux || !cgo

package shell

// styleWindow does nothing where the window's frame is not GTK's to draw.
func styleWindow(bool) bool { return false }
