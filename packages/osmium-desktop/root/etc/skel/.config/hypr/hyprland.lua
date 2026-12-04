-- Your Hyprland configuration (Lua; https://wiki.hypr.land/configuring/).
--
-- Osmium created this file once, when your account was made; it is yours
-- and updates never change it. It loads, in order:
--
--   osmium.*   Osmium's defaults, in /usr/share/osmium/hypr (the "osmium"
--              entry here links there). They change with osmium-desktop
--              updates. Don't edit them; override them further down.
--   dms.*      written by DankMaterialShell: colours from the wallpaper,
--              gaps, cursor, input, window rules, displays and the keybind
--              editor's changes.
--   monitors   this machine's monitors (monitors.lua). Empty means
--              Hyprland detects every display and places it itself.
--
-- Anything set below the require() lines wins over all of them, e.g.
--   hl.config({ general = { gaps_out = 16 } })
--   hl.unbind("SUPER + B")
--   hl.bind("SUPER + B", hl.dsp.exec_cmd("chromium"))
--
-- Super+K lists every keybinding.

require("osmium.defaults")
require("osmium.rules")
require("osmium.binds")

require("dms.colors")
require("dms.layout")
require("dms.cursor")
require("dms.input")
require("dms.windowrules")
require("dms.outputs")
require("dms.binds-user")

require("monitors")

-- Your own settings go here.
