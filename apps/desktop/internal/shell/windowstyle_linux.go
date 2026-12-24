//go:build linux && cgo

package shell

/*
#cgo linux,!gtk3 pkg-config: gtk4 gtk4-wayland
#cgo linux,gtk3 pkg-config: gtk+-3.0
#include <gtk/gtk.h>
#if GTK_MAJOR_VERSION >= 4
#include <gdk/wayland/gdkwayland.h>

static void barazaCssRefused(GtkCssProvider *provider, GtkCssSection *section, GError *error, gpointer refused) {
	*(int *)refused = 1;
}
#endif

// Returns whether the desktop blurs behind a window that asks it to.
static int barazaStyleWindow(int blur) {
	int can = 0;
	const char *css = "window menubar { background: @theme_bg_color; color: @theme_fg_color; }";
	GtkCssProvider *provider = gtk_css_provider_new();
#if GTK_MAJOR_VERSION >= 4
	GdkDisplay *display = gdk_display_get_default();
	gtk_css_provider_load_from_string(provider, css);
	if (display != NULL) gtk_style_context_add_provider_for_display(display, GTK_STYLE_PROVIDER(provider), GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
	// Above a person's own gtk.css, which otherwise paints the window solid.
	GtkCssProvider *clear = gtk_css_provider_new();
	gtk_css_provider_load_from_string(clear, "window.wails-transparent { background: transparent; }");
	if (display != NULL) gtk_style_context_add_provider_for_display(display, GTK_STYLE_PROVIDER(clear), GTK_STYLE_PROVIDER_PRIORITY_USER + 1);
	g_object_unref(clear);
	// GTK passes the request on, from the version that knows the property and to
	// a desktop that offers the effect. Neither reads the radius.
	int refused = 0;
	GtkCssProvider *soften = gtk_css_provider_new();
	g_signal_connect(soften, "parsing-error", G_CALLBACK(barazaCssRefused), &refused);
	gtk_css_provider_load_from_string(soften, "window.wails-transparent { backdrop-filter: blur(20px); }");
	can = !refused && display != NULL && GDK_IS_WAYLAND_DISPLAY(display) &&
		gdk_wayland_display_query_registry(display, "ext_background_effect_manager_v1");
	if (can && blur) gtk_style_context_add_provider_for_display(display, GTK_STYLE_PROVIDER(soften), GTK_STYLE_PROVIDER_PRIORITY_USER + 1);
	g_object_unref(soften);
#else
	GdkScreen *screen = gdk_screen_get_default();
	gtk_css_provider_load_from_data(provider, css, -1, NULL);
	if (screen != NULL) gtk_style_context_add_provider_for_screen(screen, GTK_STYLE_PROVIDER(provider), GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
#endif
	g_object_unref(provider);
	return can;
}
*/
import "C"

import "sync"

var (
	windowStyled sync.Once
	canBlur      bool
)

// styleWindow gives the menu bar the theme's own colours, so its labels are read
// against those rather than the desktop or the page's dark ground, keeps a
// translucent window clear under a themed desktop, and blurs what is behind it
// if asked. It reports whether this desktop can blur.
func styleWindow(blur bool) bool {
	windowStyled.Do(func() {
		wanted := C.int(0)
		if blur {
			wanted = 1
		}
		canBlur = C.barazaStyleWindow(wanted) != 0
	})
	return canBlur
}
