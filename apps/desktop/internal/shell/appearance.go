package shell

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
bar. So a solid window is created solid — see Look.Apply — and the menu bar is
given the theme's own colours either way.
*/

/*
Opacity is how solid the window should be, from 0 to 100.

A percentage rather than a fraction because it is a thing somebody chooses on a
slider, and 85 reads better than 0.85 in a settings file.
*/
type Opacity int

const (
	// Solid is the default: no translucency at all.
	Solid Opacity = 100
	// leastReadable is as transparent as this will go: below it the main text
	// falls under 4.5:1 against a black or a white desktop in some theme.
	leastReadable Opacity = 65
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
Look is how the window lets through what is behind it.

There is no strength of blur to choose: every desktop decides that itself, and
tells an application at most which of its own styles it may ask for.
*/
type Look struct {
	// Opacity is how solid the window is, as a percentage.
	Opacity Opacity `json:"opacity"`
	// Blur softens what shows through.
	Blur bool `json:"blur"`
	// Style is one of BlurStyles, or empty where there is nothing to choose.
	Style string `json:"style"`
}

// The kinds of blur macOS and Windows offer. The first of each is the default.
var (
	macStyles = []string{"window", "sidebar"}
	winStyles = []string{"acrylic", "mica", "tabbed"}

	macMaterials = map[string]application.NSVisualEffectMaterial{
		"window":  application.NSVisualEffectMaterialUnderWindowBackground,
		"sidebar": application.NSVisualEffectMaterialSidebar,
	}
	winBackdrops = map[string]application.BackdropType{
		"acrylic": application.Acrylic,
		"mica":    application.Mica,
		"tabbed":  application.Tabbed,
	}
)

// stylesFor lists the blur styles a platform has, default first. Linux has
// none: a desktop there blurs in its own way or not at all.
func stylesFor(goos string) []string {
	switch goos {
	case "darwin":
		return macStyles
	case "windows":
		return winStyles
	default:
		return []string{}
	}
}

// normal brings a look within what this platform will apply.
func (l Look) normal(goos string) Look {
	l.Opacity = l.Opacity.Clamp()
	if styles := stylesFor(goos); !slices.Contains(styles, l.Style) {
		l.Style = ""
		if len(styles) > 0 {
			l.Style = styles[0]
		}
	}
	return l
}

/*
Apply sets the window options this look needs.

All of it is settled when the window is created. A solid window is created
solid, or on Linux its menu bar would show the desktop through it. Any other is
left entirely clear, and the page tints it: tinting both would make the window
more solid than the number somebody chose.
*/
func (l Look) Apply(options *application.WebviewWindowOptions) {
	options.BackgroundColour.Alpha = 255
	if l.Opacity < Solid {
		options.BackgroundColour.Alpha = 0
	}

	switch {
	case l.Opacity == Solid:
		options.BackgroundType = application.BackgroundTypeSolid
	case l.Blur:
		options.BackgroundType = application.BackgroundTypeTranslucent
		options.Windows.BackdropType = winBackdrops[l.Style]
		options.Mac.Backdrop = application.MacBackdropTranslucent
		options.Mac.TranslucentMaterial = macMaterials[l.Style]
	default:
		options.BackgroundType = application.BackgroundTypeTransparent
		options.Mac.Backdrop = application.MacBackdropTransparent
	}
}

/*
SavedLook reads what was chosen, for use before the window exists. Nothing
saved, or nothing readable, is a solid window.
*/
func SavedLook(path string) Look {
	look := Look{Opacity: Solid}
	if contents, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(contents, &look); err != nil {
			look = Look{Opacity: Solid}
		}
	}
	return look.normal(runtime.GOOS)
}

/*
Translucency remembers how the window should look.

The value is kept in a file rather than asked of the interface at startup: the
window is drawn before any JavaScript runs, and a window that flashed solid
before turning translucent would be worse than one that never moved.
*/
type Translucency struct {
	path   string
	opened Look

	mu     sync.RWMutex
	chosen Look
	// Whether this desktop can blur, known once the application has started.
	canBlur bool
}

/*
NewTranslucency tracks the choice for a window opened with a look.

On Linux the window's colour is applied again once the page has loaded, because
WebKitGTK replaces it with its own opaque one while loading: without this a dark
page is tinted over grey rather than over the desktop. Solid first, because it
ignores being given the colour it was last given, replaced or not.
*/
func NewTranslucency(app *application.App, window application.Window, path string, opened Look, ground application.RGBA) *Translucency {
	t := &Translucency{path: path, opened: opened, chosen: opened, canBlur: runtime.GOOS != "linux"}
	if runtime.GOOS != "linux" {
		return t
	}

	// Before the first frame: a window a themed desktop has painted solid once
	// tells the compositor so, and one on a hidden workspace never corrects it.
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		canBlur := application.InvokeSyncWithResult(func() bool { return styleWindow(opened.Blur) })
		t.mu.Lock()
		t.canBlur = canBlur
		t.mu.Unlock()
	})

	if opened.Opacity < Solid {
		window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
			for _, alpha := range []uint8{255, 0} {
				ground.Alpha = alpha
				window.SetBackgroundColour(ground)
			}
		})
	}
	return t
}

/*
writeLook saves the choice.

Failures are ignored: a preference that could not be written is a preference
somebody sets again, where an error about it interrupts what they were doing to
report something they cannot act on.
*/
func writeLook(path string, look Look) {
	if path == "" {
		return
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}

	encoded, err := json.Marshal(look)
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

// Opened is the look this window was created with, which it keeps.
func (s *TranslucencyService) Opened() Look { return s.translucency.opened }

// Chosen is the look the next window will have.
func (s *TranslucencyService) Chosen() Look {
	s.translucency.mu.RLock()
	defer s.translucency.mu.RUnlock()
	return s.translucency.chosen
}

// Choose records the look for the next time Baraza opens, and reports what was
// recorded.
func (s *TranslucencyService) Choose(look Look) Look {
	look = look.normal(runtime.GOOS)

	s.translucency.mu.Lock()
	defer s.translucency.mu.Unlock()
	s.translucency.chosen = look
	writeLook(s.translucency.path, look)
	return look
}

// CanBlur reports whether this desktop blurs behind a window that asks.
func (s *TranslucencyService) CanBlur() bool {
	s.translucency.mu.RLock()
	defer s.translucency.mu.RUnlock()
	return s.translucency.canBlur
}

// BlurStyles lists the kinds of blur there are to choose from here.
func (s *TranslucencyService) BlurStyles() []string { return stylesFor(runtime.GOOS) }
