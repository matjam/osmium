-- Osmium's keybindings. Super+K shows them all (DMS's cheat sheet reads
-- this file through ~/.config/hypr/osmium); they are also listed in
-- ~/.config/osmium/README and Osmium's README.
--
-- Package-owned (osmium-desktop) and replaced on every update: do not
-- edit. To change a binding, use DMS's keybind editor (Settings ->
-- Keybinds, which writes ~/.config/hypr/dms/binds-user.lua) or add
-- hl.unbind("SUPER + X") and your own hl.bind(...) at the end of
-- ~/.config/hypr/hyprland.lua.

local terminal = "ghostty"
local files = "nautilus --new-window"
local browser = "firefox"

local function dms(call) return hl.dsp.exec_cmd("dms ipc call " .. call) end
-- Apps start as units of the user's service manager, with the session
-- environment it holds (the one "systemctl --user set-environment" and
-- the portals see), not Hyprland's own, and each in its own cgroup.
local function app(cmd) return hl.dsp.exec_cmd("systemd-run --user --collect --quiet -- " .. cmd) end

-- Apps
hl.bind("SUPER + Return", app(terminal), { description = "Terminal" })
hl.bind("SUPER + Space", dms("spotlight toggle"), { description = "Launcher" })
hl.bind("SUPER + E", app(files), { description = "Files" })
hl.bind("SUPER + B", app(browser), { description = "Browser" })
hl.bind("SUPER + SHIFT + B", app(browser .. " --private-window"), { description = "Private browser window" })

-- Shell (DankMaterialShell)
hl.bind("SUPER + K", dms("keybinds toggle hyprland"), { description = "Show keybindings" })
hl.bind("SUPER + SHIFT + Slash", dms("keybinds toggle hyprland"), { description = "Show keybindings" })
hl.bind("SUPER + V", dms("clipboard toggle"), { description = "Clipboard history" })
hl.bind("SUPER + N", dms("notifications toggle"), { description = "Notifications" })
hl.bind("SUPER + A", dms("control-center toggle"), { description = "Control centre (network, Bluetooth, audio)" })
hl.bind("SUPER + D", dms([[dash toggle ""]]), { description = "Dashboard" })
hl.bind("SUPER + comma", dms("settings focusOrToggle"), { description = "Settings" })
hl.bind("SUPER + Tab", dms("hypr toggleOverview"), { description = "Workspace overview" })
hl.bind("SUPER + CTRL + L", dms("lock lock"), { description = "Lock the screen" })
hl.bind("SUPER + Escape", dms("powermenu toggle"), { description = "Power menu (log out, suspend, restart, shut down)" })
hl.bind("CTRL + ALT + Delete", dms("processlist focusOrToggle"), { description = "Process list" })
hl.bind("SUPER + CTRL + Space", dms("dash toggle wallpaper"), { description = "Wallpaper" })
hl.bind("SUPER + SHIFT + N", dms("night toggle"), { description = "Night light" })

-- Windows
hl.bind("SUPER + Q", hl.dsp.window.close(), { description = "Close window" })
hl.bind("SUPER + T", hl.dsp.window.float({ action = "toggle" }), { description = "Float / tile window" })
hl.bind("SUPER + F", hl.dsp.window.fullscreen({ mode = "fullscreen", action = "toggle" }), { description = "Fullscreen" })
hl.bind("SUPER + SHIFT + F", hl.dsp.window.fullscreen({ mode = "maximized", action = "toggle" }), { description = "Maximise (keep bar and gaps)" })
hl.bind("SUPER + P", hl.dsp.window.pin({ action = "toggle" }), { description = "Pin floating window to every workspace" })
hl.bind("SUPER + C", hl.dsp.window.center(), { description = "Centre floating window" })
hl.bind("SUPER + G", hl.dsp.group.toggle(), { description = "Group / ungroup windows (tabs)" })
hl.bind("SUPER + ALT + Tab", hl.dsp.group.next(), { description = "Next window in group" })

-- Layout: dwindle (default) or master/stack
hl.bind("SUPER + J", hl.dsp.layout("togglesplit"), { description = "Split vertically / horizontally (dwindle)" })
hl.bind("SUPER + ALT + Space", function()
	local current = hl.get_config("general.layout")
	hl.config({ general = { layout = current == "master" and "dwindle" or "master" } })
end, { description = "Switch layout: dwindle / master" })
hl.bind("SUPER + ALT + Return", hl.dsp.layout("swapwithmaster"), { description = "Swap with master (master layout)" })

-- Focus and move with the arrow keys
for _, d in ipairs({ { "left", "l" }, { "right", "r" }, { "up", "u" }, { "down", "d" } }) do
	hl.bind("SUPER + " .. d[1], hl.dsp.focus({ direction = d[2] }), { description = "Focus " .. d[1] })
	hl.bind("SUPER + SHIFT + " .. d[1], hl.dsp.window.swap({ direction = d[2] }), { description = "Swap window " .. d[1] })
	hl.bind("SUPER + CTRL + " .. d[1], hl.dsp.focus({ monitor = d[2] }), { description = "Focus monitor " .. d[1] })
	hl.bind("SUPER + SHIFT + CTRL + " .. d[1], hl.dsp.window.move({ monitor = d[2] }), { description = "Move window to monitor " .. d[1] })
end

-- Resize
hl.bind("SUPER + minus", hl.dsp.window.resize({ x = -100, y = 0, relative = true }), { repeating = true, description = "Narrower" })
hl.bind("SUPER + equal", hl.dsp.window.resize({ x = 100, y = 0, relative = true }), { repeating = true, description = "Wider" })
hl.bind("SUPER + SHIFT + minus", hl.dsp.window.resize({ x = 0, y = -100, relative = true }), { repeating = true, description = "Shorter" })
hl.bind("SUPER + SHIFT + equal", hl.dsp.window.resize({ x = 0, y = 100, relative = true }), { repeating = true, description = "Taller" })

-- Mouse: Super+left drag moves, Super+right drag resizes
hl.bind("SUPER + mouse:272", hl.dsp.window.drag(), { mouse = true, description = "Move window" })
hl.bind("SUPER + mouse:273", hl.dsp.window.resize(), { mouse = true, description = "Resize window" })

-- Workspaces. Written out, not in a loop: DMS's cheat sheet reads this
-- file's text, so a description must be a plain string.
hl.bind("SUPER + 1", hl.dsp.focus({ workspace = "1" }), { description = "Workspace 1" })
hl.bind("SUPER + 2", hl.dsp.focus({ workspace = "2" }), { description = "Workspace 2" })
hl.bind("SUPER + 3", hl.dsp.focus({ workspace = "3" }), { description = "Workspace 3" })
hl.bind("SUPER + 4", hl.dsp.focus({ workspace = "4" }), { description = "Workspace 4" })
hl.bind("SUPER + 5", hl.dsp.focus({ workspace = "5" }), { description = "Workspace 5" })
hl.bind("SUPER + 6", hl.dsp.focus({ workspace = "6" }), { description = "Workspace 6" })
hl.bind("SUPER + 7", hl.dsp.focus({ workspace = "7" }), { description = "Workspace 7" })
hl.bind("SUPER + 8", hl.dsp.focus({ workspace = "8" }), { description = "Workspace 8" })
hl.bind("SUPER + 9", hl.dsp.focus({ workspace = "9" }), { description = "Workspace 9" })
hl.bind("SUPER + 0", hl.dsp.focus({ workspace = "10" }), { description = "Workspace 10" })
hl.bind("SUPER + SHIFT + 1", hl.dsp.window.move({ workspace = "1" }), { description = "Move window to workspace 1" })
hl.bind("SUPER + SHIFT + 2", hl.dsp.window.move({ workspace = "2" }), { description = "Move window to workspace 2" })
hl.bind("SUPER + SHIFT + 3", hl.dsp.window.move({ workspace = "3" }), { description = "Move window to workspace 3" })
hl.bind("SUPER + SHIFT + 4", hl.dsp.window.move({ workspace = "4" }), { description = "Move window to workspace 4" })
hl.bind("SUPER + SHIFT + 5", hl.dsp.window.move({ workspace = "5" }), { description = "Move window to workspace 5" })
hl.bind("SUPER + SHIFT + 6", hl.dsp.window.move({ workspace = "6" }), { description = "Move window to workspace 6" })
hl.bind("SUPER + SHIFT + 7", hl.dsp.window.move({ workspace = "7" }), { description = "Move window to workspace 7" })
hl.bind("SUPER + SHIFT + 8", hl.dsp.window.move({ workspace = "8" }), { description = "Move window to workspace 8" })
hl.bind("SUPER + SHIFT + 9", hl.dsp.window.move({ workspace = "9" }), { description = "Move window to workspace 9" })
hl.bind("SUPER + SHIFT + 0", hl.dsp.window.move({ workspace = "10" }), { description = "Move window to workspace 10" })
hl.bind("SUPER + bracketright", hl.dsp.focus({ workspace = "e+1" }), { description = "Next workspace" })
hl.bind("SUPER + bracketleft", hl.dsp.focus({ workspace = "e-1" }), { description = "Previous workspace" })
hl.bind("SUPER + mouse_down", hl.dsp.focus({ workspace = "e+1" }), { description = "Next workspace" })
hl.bind("SUPER + mouse_up", hl.dsp.focus({ workspace = "e-1" }), { description = "Previous workspace" })
hl.bind("SUPER + S", hl.dsp.workspace.toggle_special("scratch"), { description = "Scratchpad" })
hl.bind("SUPER + SHIFT + S", hl.dsp.window.move({ workspace = "special:scratch" }), { description = "Move window to scratchpad" })

-- Screenshots (DMS: region, screen, window; saved to ~/Pictures/Screenshots and copied)
hl.bind("Print", hl.dsp.exec_cmd("dms screenshot"), { description = "Screenshot of a region" })
hl.bind("SHIFT + Print", hl.dsp.exec_cmd("dms screenshot full"), { description = "Screenshot of the screen" })
hl.bind("ALT + Print", hl.dsp.exec_cmd("dms screenshot window"), { description = "Screenshot of a window" })
hl.bind("SUPER + SHIFT + R", hl.dsp.exec_cmd("dms screenshot"), { description = "Screenshot of a region" })

-- Media and brightness keys (work on the lock screen too)
hl.bind("XF86AudioRaiseVolume", dms("audio increment 5"), { locked = true, repeating = true, description = "Volume up" })
hl.bind("XF86AudioLowerVolume", dms("audio decrement 5"), { locked = true, repeating = true, description = "Volume down" })
hl.bind("XF86AudioMute", dms("audio mute"), { locked = true, description = "Mute" })
hl.bind("XF86AudioMicMute", dms("audio micmute"), { locked = true, description = "Mute microphone" })
hl.bind("XF86AudioPlay", dms("mpris playPause"), { locked = true, description = "Play / pause" })
hl.bind("XF86AudioPause", dms("mpris playPause"), { locked = true, description = "Play / pause" })
hl.bind("XF86AudioNext", dms("mpris next"), { locked = true, description = "Next track" })
hl.bind("XF86AudioPrev", dms("mpris previous"), { locked = true, description = "Previous track" })
hl.bind("XF86MonBrightnessUp", dms([[brightness increment 5 ""]]), { locked = true, repeating = true, description = "Brightness up" })
hl.bind("XF86MonBrightnessDown", dms([[brightness decrement 5 ""]]), { locked = true, repeating = true, description = "Brightness down" })
