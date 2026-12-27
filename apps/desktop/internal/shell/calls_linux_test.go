//go:build linux

package shell

import "testing"

// Every Linux machine is told calls do not work in the app yet, whatever
// GStreamer plugins it has.
func TestCallsAreNotOfferedOnLinux(t *testing.T) {
	if got := NewCallSupport().Missing(); got != "linux" {
		t.Errorf("Missing() = %q, want \"linux\"", got)
	}
}
