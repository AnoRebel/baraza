package shell

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

/*
How solid the window is.

Some people want an application that shows a little of what is behind it, and
some find that unreadable. Neither is wrong, so it is a setting — off by
default, because a chat window somebody cannot read is worse than a plain one
they can.

# On Linux

A window on Linux is either able to be translucent or it is not, decided when it
is created, and one that is able loses the background GTK paints behind its menu
bar. So a solid window is created solid — see BackgroundType — and the menu bar
is given the theme's own colours either way.
*/

// EventSetTranslucency is the interface asking for a different opacity.
const EventSetTranslucency = "window:translucency"

/*
Opacity is how solid the window should be, from 0 to 100.

A percentage rather than a fraction because it is a thing somebody chooses on a
slider, and 85 reads better than 0.85 in a settings file.
*/
type Opacity int

const (
	// Solid is the default: no translucency at all.
	Solid Opacity = 100
	// leastReadable is as transparent as this will go. Below roughly half,
	// text on any background becomes a struggle whatever the theme.
	leastReadable Opacity = 50
)

// Clamp brings an opacity into the range this will actually apply.
func (o Opacity) Clamp() Opacity {
	switch {
	case o > Solid:
		return Solid
	case o < leastReadable:
		return leastReadable
	default:
		return o
	}
}

/*
SavedOpacity reads what was chosen, for use before the window exists: whether
the window can be translucent at all is settled when it is created.
*/
func SavedOpacity(path string) Opacity {
	opacity, _ := readOpacity(path)
	return opacity
}

/*
Translucency applies and remembers how solid the window is.

The value is kept in a file rather than asked of the interface at startup: the
window is drawn before any JavaScript runs, and a window that flashed solid
before turning translucent would be worse than one that never moved.
*/
type Translucency struct {
	window application.Window
	path   string

	mu      sync.RWMutex
	opacity Opacity
	// The theme's own dark ground, which the alpha is applied to.
	red, green, blue uint8
}

/*
NewTranslucency tracks the choice for a window already created with it.

The window is built with the saved alpha by whoever calls this — see
SavedOpacity. What this adds is remembering a new choice for next time, and
applying what can be applied now.

It is applied again once the page has loaded, because WebKitGTK replaces the
colour a window was created with by its own opaque one while loading: without
this a dark page is tinted over grey rather than over the desktop. Solid first,
because it ignores being given the colour it was last given, replaced or not.
*/
func NewTranslucency(window application.Window, path string, red, green, blue uint8) *Translucency {
	t := &Translucency{
		window: window, path: path, opacity: SavedOpacity(path),
		red: red, green: green, blue: blue,
	}
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		t.paint(Solid)
		t.apply()
		application.InvokeSync(styleWindow)
	})
	return t
}

// Opacity reports how solid the window currently is.
func (t *Translucency) Opacity() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return int(t.opacity)
}

/*
SetOpacity records a new choice.

Applied to the window too, but the value that matters is the one saved: a window
created solid stays solid, and the page keeps the tint it opened with. So the
interface says this takes effect when Baraza is reopened.
*/
func (t *Translucency) SetOpacity(percent int) {
	t.mu.Lock()
	t.opacity = Opacity(percent).Clamp()
	path, opacity := t.path, t.opacity
	t.mu.Unlock()

	t.apply()
	writeOpacity(path, opacity)
}

/*
Alpha is the opacity as a colour channel, for building the window.

255 is fully opaque, so a percentage maps onto it directly.
*/
func (o Opacity) Alpha() uint8 {
	return uint8(int(o.Clamp()) * 255 / 100)
}

/*
BackgroundType is the kind of window to create for this opacity.

On Linux a solid window has to be created solid, or its menu bar shows the
desktop through it. Elsewhere the menu bar is not the window's to draw, and the
window is always able to be translucent.
*/
func (o Opacity) BackgroundType(goos string) application.BackgroundType {
	if goos == "linux" && o.Clamp() == Solid {
		return application.BackgroundTypeSolid
	}
	return application.BackgroundTypeTranslucent
}

// apply paints the window at the current opacity.
func (t *Translucency) apply() {
	t.mu.RLock()
	opacity := t.opacity
	t.mu.RUnlock()

	t.paint(opacity)
}

// paint gives the window the theme's ground at an opacity.
func (t *Translucency) paint(opacity Opacity) {
	t.window.SetBackgroundColour(application.RGBA{
		Red: t.red, Green: t.green, Blue: t.blue,
		Alpha: opacity.Alpha(),
	})
}

// readOpacity returns what was saved, and whether anything was.
func readOpacity(path string) (Opacity, bool) {
	if path == "" {
		return Solid, false
	}

	contents, err := os.ReadFile(path)
	if err != nil {
		return Solid, false
	}

	var saved struct {
		Opacity int `json:"opacity"`
	}
	if err := json.Unmarshal(contents, &saved); err != nil {
		return Solid, false
	}

	return Opacity(saved.Opacity).Clamp(), true
}

/*
writeOpacity saves the choice.

Failures are ignored: a preference that could not be written is a preference
somebody sets again, where an error about it interrupts what they were doing to
report something they cannot act on.
*/
func writeOpacity(path string, opacity Opacity) {
	if path == "" {
		return
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}

	encoded, err := json.Marshal(struct {
		Opacity int `json:"opacity"`
	}{Opacity: int(opacity)})
	if err != nil {
		return
	}

	_ = os.WriteFile(path, encoded, 0o644)
}

// TranslucencyService is what the interface calls.
type TranslucencyService struct{ translucency *Translucency }

// NewTranslucencyService wraps it for binding.
func NewTranslucencyService(t *Translucency) *TranslucencyService {
	return &TranslucencyService{translucency: t}
}

// WindowOpacity reports how solid the window is, as a percentage.
func (s *TranslucencyService) WindowOpacity() int { return s.translucency.Opacity() }

// SetWindowOpacity changes it.
func (s *TranslucencyService) SetWindowOpacity(percent int) { s.translucency.SetOpacity(percent) }
