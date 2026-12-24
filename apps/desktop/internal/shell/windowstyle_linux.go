//go:build linux && cgo

package shell

/*
#cgo linux,!gtk3 pkg-config: gtk4
#cgo linux,gtk3 pkg-config: gtk+-3.0
#include <gtk/gtk.h>

static void barazaStyleWindow(void) {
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
#else
	GdkScreen *screen = gdk_screen_get_default();
	gtk_css_provider_load_from_data(provider, css, -1, NULL);
	if (screen != NULL) gtk_style_context_add_provider_for_screen(screen, GTK_STYLE_PROVIDER(provider), GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
#endif
	g_object_unref(provider);
}
*/
import "C"

import "sync"

var windowStyled sync.Once

// styleWindow gives the menu bar the theme's own colours, so its labels are read
// against those rather than the desktop or the page's dark ground, and keeps a
// translucent window clear under a themed desktop.
func styleWindow() { windowStyled.Do(func() { C.barazaStyleWindow() }) }
