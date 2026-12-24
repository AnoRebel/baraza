package shell

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

/*
How solid the window is allowed to be.

Translucency is a taste; unreadability is not. The floor exists so a slider
dragged to its end still leaves an application somebody can use.
*/
func TestOpacityStaysReadable(t *testing.T) {
	for _, test := range []struct {
		given Opacity
		want  Opacity
		why   string
	}{
		{100, 100, "fully solid"},
		{85, 85, "a little translucent"},
		{65, 65, "as translucent as this goes"},

		// Below the floor, and above the ceiling.
		{0, 65, "invisible is not a choice this offers"},
		{20, 65, "too faint to read"},
		{-30, 65, "a negative from a slider at its end"},
		{140, 100, "more solid than solid"},
	} {
		if got := test.given.Clamp(); got != test.want {
			t.Errorf("%s: Opacity(%d).Clamp() = %d, want %d",
				test.why, test.given, got, test.want)
		}
	}
}

/*
A solid window is created solid.

One created able to be translucent has no background behind its menu bar on
Linux, so somebody who chose nothing would read File and Edit against their
wallpaper.
*/
func TestTheLookDecidesTheWindow(t *testing.T) {
	for _, test := range []struct {
		look Look
		kind application.BackgroundType
		mac  application.MacBackdrop
	}{
		{Look{Opacity: Solid}, application.BackgroundTypeSolid, application.MacBackdropNormal},
		{Look{Opacity: Solid, Blur: true}, application.BackgroundTypeSolid, application.MacBackdropNormal},
		{Look{Opacity: 80}, application.BackgroundTypeTransparent, application.MacBackdropTransparent},
		{Look{Opacity: 80, Blur: true}, application.BackgroundTypeTranslucent, application.MacBackdropTranslucent},
	} {
		var options application.WebviewWindowOptions
		test.look.Apply(&options)
		if options.BackgroundType != test.kind || options.Mac.Backdrop != test.mac {
			t.Errorf("%+v: background type %v and mac backdrop %v, want %v and %v",
				test.look, options.BackgroundType, options.Mac.Backdrop, test.kind, test.mac)
		}
		// The page tints a see-through window, so the window itself must not.
		if clear := options.BackgroundColour.Alpha == 0; clear != (test.look.Opacity < Solid) {
			t.Errorf("%+v: window alpha %d", test.look, options.BackgroundColour.Alpha)
		}
	}
}

// Every style offered is one the window can be given.
func TestEveryBlurStyleIsKnown(t *testing.T) {
	for _, style := range stylesFor("darwin") {
		if _, known := macMaterials[style]; !known {
			t.Errorf("macOS offers %q and has no material for it", style)
		}
	}
	for _, style := range stylesFor("windows") {
		if _, known := winBackdrops[style]; !known {
			t.Errorf("Windows offers %q and has no backdrop for it", style)
		}
	}
}

// A style from another platform, or an older version, becomes the default.
func TestAnUnknownBlurStyleBecomesTheDefault(t *testing.T) {
	for goos, want := range map[string]string{"windows": "acrylic", "darwin": "window", "linux": ""} {
		if got := (Look{Opacity: 80, Style: "frosted"}).normal(goos).Style; got != want {
			t.Errorf("on %s the style became %q, want %q", goos, got, want)
		}
	}
	if got := (Look{Opacity: 80, Style: "mica"}).normal("windows").Style; got != "mica" {
		t.Errorf("a style Windows has became %q", got)
	}
}

func saved(t *testing.T, contents string) Look {
	t.Helper()
	path := filepath.Join(t.TempDir(), "window.json")
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("writing: %v", err)
	}
	return SavedLook(path)
}

// Somebody who has chosen nothing gets a window they can certainly read.
func TestTheDefaultIsSolid(t *testing.T) {
	look := SavedLook(filepath.Join(t.TempDir(), "window.json"))
	if look.Opacity != Solid || look.Blur {
		t.Errorf("with nothing saved, the look is %+v", look)
	}
	if look := saved(t, "not json"); look.Opacity != Solid {
		t.Errorf("a broken file gave %+v", look)
	}
}

func TestAChosenLookSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window.json")
	service := NewTranslucencyService(&Translucency{path: path})

	service.Choose(Look{Opacity: 80, Blur: true})

	if look := SavedLook(path); look.Opacity != 80 || !look.Blur {
		t.Errorf("what came back is %+v", look)
	}
}

// Saved before there was blur to choose.
func TestAnOlderFileKeepsItsOpacity(t *testing.T) {
	if look := saved(t, `{"opacity":70}`); look.Opacity != 70 || look.Blur {
		t.Errorf("an older file gave %+v", look)
	}
}

/*
A file holding something unreadable is clamped, not obeyed.

Written by an older version, or edited by hand. A window at 5% opacity because
of a stray digit is one somebody cannot use to fix the setting.
*/
func TestAnUnreasonableSavedOpacityIsClamped(t *testing.T) {
	if look := saved(t, `{"opacity":3}`); look.Opacity < leastReadable {
		t.Errorf("a saved opacity of 3 was applied as %d", look.Opacity)
	}
}
