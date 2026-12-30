package shell

import (
	"slices"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

type leftWindow struct {
	application.Window
	heard map[events.WindowEventType]func(*application.WindowEvent)
}

func (w leftWindow) OnWindowEvent(event events.WindowEventType, do func(*application.WindowEvent)) func() {
	w.heard[event] = do
	return func() {}
}

// However somebody leaves the window, it is said, and not when they come back.
func TestLeavingTheWindowIsHeard(t *testing.T) {
	window := leftWindow{heard: map[events.WindowEventType]func(*application.WindowEvent){}}
	left := 0
	OnLeaving(window, func() { left++ })
	want := []events.WindowEventType{
		events.Common.WindowLostFocus, events.Common.WindowHide,
		events.Common.WindowMinimise, events.Common.WindowClosing,
	}
	for _, event := range want {
		if do := window.heard[event]; do != nil {
			do(nil)
		}
	}
	if left != len(want) || slices.ContainsFunc([]events.WindowEventType{
		events.Common.WindowFocus, events.Common.WindowShow,
	}, func(event events.WindowEventType) bool { return window.heard[event] != nil }) {
		t.Errorf("it was said %d times, and heard for %d events", left, len(window.heard))
	}
}
