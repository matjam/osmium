// Osmium (osmium-apps): Firefox defaults. Each is a default, so
// about:config can still change it.
//
// The file chooser and "open with" go through xdg-desktop-portal, so
// Firefox shows the same GTK file chooser as every other app.
pref("widget.use-xdg-desktop-portal.file-picker", 1);
pref("widget.use-xdg-desktop-portal.mime-handler", 1);
// Firefox's built-in "System theme - auto" follows the portal's dark
// mode; with native-theme on (off by default since Firefox 127 or so) it
// also draws its toolbars in the GTK theme's colours: the adw-gtk3 copy
// DMS colours from the wallpaper. No add-on, nothing downloaded.
pref("extensions.activeThemeID", "default-theme@mozilla.org");
pref("browser.theme.native-theme", true);
pref("browser.theme.toolbar-theme", 2);
pref("browser.theme.content-theme", 2);
