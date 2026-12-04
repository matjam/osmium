-- Osmium's window rules: windows tile, except dialogs, settings panels,
-- file pickers and small utilities, which float centred. Any window can be
-- floated or tiled again with Super+T (see binds.lua).
--
-- Package-owned (osmium-desktop) and replaced on every update: do not
-- edit. Add your own rules in ~/.config/hypr/hyprland.lua, or in DMS's
-- window rules page (~/.config/hypr/dms/windowrules.lua).
--
-- Hyprland already floats modal dialogs and windows with a fixed size.

local function float(name, match, size)
	hl.window_rule({ name = "osmium-float-" .. name, match = match, float = true, center = true, size = size })
end

-- File pickers: the GTK portal's (all GTK and Flatpak apps, Firefox) and
-- the usual titles of in-app ones.
float("portal-gtk", { class = "^(xdg-desktop-portal-gtk)$" }, "monitor_w*0.6 monitor_h*0.65")
float("file-chooser", { title = "^(Open|Open File|Open Files|Open Folder|Save|Save As|Save File|Select a File|Choose Files?|File Upload|Select Folder)( .*)?$" }, "monitor_w*0.6 monitor_h*0.65")

-- Settings panels and small utilities.
float("calculator", { class = "^(org\\.gnome\\.Calculator)$" })
float("network", { class = "^(nm-connection-editor)$" })
float("printers", { class = "^(system-config-printer)$" })
float("bluetooth", { class = "^(blueman-manager|\\.?blueberry.*)$" })
float("audio", { class = "^(org\\.pulseaudio\\.pavucontrol|pavucontrol|com\\.saivert\\.pwvucontrol)$" })
float("qt-settings", { class = "^(qt5ct|qt6ct)$" })
float("archive-progress", { class = "^(org\\.gnome\\.FileRoller)$", title = "^(Extracting|Compressing|Adding).*" })
float("nautilus-dialogs", { class = "^(org\\.gnome\\.Nautilus)$", title = "^(Properties|.* Properties|File Operations|Connect to Server)$" })
float("firefox-dialogs", { class = "^(firefox)$", title = "^(Library|About Mozilla Firefox|Page Info.*)$" })
float("disk-dialogs", { class = "^(gnome-disk-image-mounter|gnome-disk-image-writer)$" })
float("flatpak-portal", { class = "^(xdg-desktop-portal|xdg-desktop-portal-hyprland|hyprland-share-picker)$" })

-- Picture-in-picture video stays on top of every workspace.
hl.window_rule({
	name = "osmium-pip",
	match = { title = "^(Picture-in-Picture|Picture in picture)$" },
	float = true,
	pin = true,
	size = "monitor_w*0.3 monitor_h*0.3",
	move = "monitor_w*0.69 monitor_h*0.69",
	keep_aspect_ratio = true,
})

-- Ignore apps asking to maximise themselves; tiling decides their size.
hl.window_rule({ name = "osmium-no-maximize", match = { class = ".*" }, suppress_event = "maximize" })

-- XWayland drag-and-drop helper windows must not take focus.
hl.window_rule({
	name = "osmium-xwayland-drag",
	match = { class = "^$", title = "^$", xwayland = true, float = true, fullscreen = false, pin = false },
	no_focus = true,
})
