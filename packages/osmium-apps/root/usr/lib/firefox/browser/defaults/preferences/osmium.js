// Osmium (osmium-apps): Firefox defaults. Each is a default, so
// about:config can still change it.
//
// The file chooser and "open with" go through xdg-desktop-portal, so
// Firefox shows the same GTK file chooser as every other app.
pref("widget.use-xdg-desktop-portal.file-picker", 1);
pref("widget.use-xdg-desktop-portal.mime-handler", 1);
// Firefox's built-in "System theme - auto" follows the portal's dark
// mode. Its tab strip takes the GTK theme's header bar colour (the adw-gtk3
// copy DMS colours from the wallpaper) once Firefox reads the theme
// instead of its built-in libadwaita colours. No add-on, nothing
// downloaded; the toolbar and Firefox's own accent stay Firefox's.
pref("extensions.activeThemeID", "default-theme@mozilla.org");
pref("browser.theme.native-theme", true);
pref("widget.gtk.libadwaita-colors.enabled", false);
pref("browser.theme.toolbar-theme", 2);
pref("browser.theme.content-theme", 2);
