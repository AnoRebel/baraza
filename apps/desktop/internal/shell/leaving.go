package shell

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

/*
OnLeaving says when the window is not the one in use any more.

Losing the focus is told on every system, and comes with being hidden or
minimised if the window had it. The others are listened for as well, as not every
system tells all of them, and hearing it twice costs nothing. Coming back is not
told here: Wails says nothing of it with GTK 3, and the interface does.
*/
func OnLeaving(window application.Window, left func()) {
	for _, event := range []events.WindowEventType{
		events.Common.WindowLostFocus,
		events.Common.WindowHide,
		events.Common.WindowMinimise,
		events.Common.WindowClosing,
	} {
		window.OnWindowEvent(event, func(*application.WindowEvent) { left() })
	}
}
