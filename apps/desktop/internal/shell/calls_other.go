//go:build !linux

package shell

import "unsafe"

func enableWebRTC(unsafe.Pointer) int { return 0 }
