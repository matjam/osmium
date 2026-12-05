-- Osmium's Hyprland defaults: look, input, layouts and environment.
--
-- Package-owned (osmium-desktop) and replaced on every update: do not
-- edit. ~/.config/hypr/hyprland.lua loads this through the link
-- ~/.config/hypr/osmium; anything set after the require() there wins.
-- Colours come from DankMaterialShell (dms/colors.lua, generated from the
-- wallpaper), so none are set here.

-- DankMaterialShell writes ~/.config/hypr/dms/*.lua when it first runs,
-- which is after Hyprland has read its config on an account's first
-- login. Until then hyprland.lua's require("dms.*") lines would fail and
-- stop the rest of the config loading (monitors.lua, the user's own
-- settings). This searcher, tried after Lua's own, stands in an empty
-- module for a dms.* file that doesn't exist yet. DMS writing the file
-- makes Hyprland reload, which then reads it. A dms file that exists but
-- has an error is still reported.
table.insert(package.searchers, function(name)
	if name:match("^dms%.") then
		return function()
			return true
		end, name
	end
	return "\n\tno empty stand-in for " .. name .. " (only dms.* files have one)"
end)

-- Monitors: Hyprland picks each display's preferred mode and places it
-- automatically. A machine's own layout goes in ~/.config/hypr/monitors.lua
-- (or DMS's Displays page, which writes ~/.config/hypr/dms/outputs.lua).
hl.monitor({ output = "", mode = "preferred", position = "auto", scale = "auto" })

-- Environment for the whole session. The third argument exports each to
-- the systemd user manager and D-Bus activation: DMS runs from the user
-- manager and the apps its launcher starts take their environment from
-- it, so without it they would miss these.
hl.env("XCURSOR_THEME", "Adwaita", true)
hl.env("XCURSOR_SIZE", "24", true)
hl.env("HYPRCURSOR_SIZE", "24", true)
-- Qt follows the DMS colours through qt6ct (~/.config/qt6ct).
hl.env("QT_QPA_PLATFORMTHEME", "qt6ct", true)
hl.env("QT_QPA_PLATFORMTHEME_QT6", "qt6ct", true)
hl.env("QT_QPA_PLATFORM", "wayland;xcb", true)
hl.env("QT_WAYLAND_DISABLE_WINDOWDECORATION", "1", true)
hl.env("ELECTRON_OZONE_PLATFORM_HINT", "auto", true)
hl.env("SDL_VIDEODRIVER", "wayland,x11", true)
-- Programs that open a terminal (DMS, desktop files with Terminal=true).
hl.env("TERMINAL", "ghostty", true)
-- The session type, which pam_systemd gives Hyprland but not the user
-- manager. Chrome picks Wayland over XWayland by it.
hl.env("XDG_SESSION_TYPE", "wayland", true)

-- Gaps, border, rounding and resize_on_border match what DMS writes to
-- ~/.config/hypr/dms/layout.lua from its own settings (its corner
-- radius; Osmium starts DMS on a fixed 5), which loads after this file
-- and wins; these hold until DMS first runs.
hl.config({
	general = {
		gaps_in = 4,
		gaps_out = 4,
		border_size = 2,
		-- Tiling by default; Super+Alt+Space switches to master/stack.
		layout = "dwindle",
		-- Floating windows resize from their borders and gaps.
		resize_on_border = true,
		extend_border_grab_area = 12,
		hover_icon_on_border = true,
		allow_tearing = false,
	},

	decoration = {
		rounding = 5,
		active_opacity = 1.0,
		inactive_opacity = 1.0,
		shadow = {
			enabled = true,
			range = 12,
			render_power = 3,
			color = "rgba(00000055)",
		},
		blur = {
			enabled = true,
			size = 4,
			passes = 2,
		},
	},

	animations = {
		enabled = true,
	},

	dwindle = {
		preserve_split = true,
	},

	master = {
		new_status = "slave",
		mfact = 0.55,
	},

	input = {
		kb_layout = "us",
		follow_mouse = 1,
		sensitivity = 0,
		numlock_by_default = true,
		touchpad = {
			natural_scroll = true,
			tap_to_click = true,
			disable_while_typing = true,
		},
	},

	misc = {
		-- DMS draws the wallpaper; no Hyprland logo or splash underneath.
		disable_hyprland_logo = true,
		disable_splash_rendering = true,
		force_default_wallpaper = 0,
		focus_on_activate = true,
	},

	ecosystem = {
		no_update_news = true,
		no_donation_nag = true,
	},
})

-- Quick, unobtrusive animations.
hl.curve("osmiumOut", { type = "bezier", points = { { 0.23, 1 }, { 0.32, 1 } } })
hl.animation({ leaf = "windows", enabled = true, speed = 4, bezier = "osmiumOut" })
hl.animation({ leaf = "windowsIn", enabled = true, speed = 4, bezier = "osmiumOut", style = "popin 90%" })
hl.animation({ leaf = "windowsOut", enabled = true, speed = 2, bezier = "osmiumOut", style = "popin 90%" })
hl.animation({ leaf = "border", enabled = true, speed = 5, bezier = "osmiumOut" })
hl.animation({ leaf = "fade", enabled = true, speed = 3, bezier = "osmiumOut" })
hl.animation({ leaf = "workspaces", enabled = true, speed = 3, bezier = "osmiumOut", style = "slide" })
hl.animation({ leaf = "layers", enabled = true, speed = 3, bezier = "osmiumOut", style = "fade" })

-- Three-finger swipe switches workspaces.
hl.gesture({ fingers = 3, direction = "horizontal", action = "workspace" })
