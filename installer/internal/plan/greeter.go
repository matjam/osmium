package plan

import (
	"encoding/json"
	"strings"
)

// The login screen (dux-greeter, from osmium-desktop) remembers the last
// user in a small JSON file it owns. The installer writes it for the
// account it creates, so the first boot's greeter asks for that account's
// password straight away, as every later boot does. Without it a single
// homed account shows the greeter's user picker, which only a mouse can
// work.
const (
	// GreeterUser owns the greeter's state (dux-greeter's sysusers.d).
	GreeterUser = "greeter"
	// GreeterStateDir is the greeter's XDG state directory; the
	// directories from /var/cache/dms-greeter down are the greeter's,
	// mode GreeterDirMode (osmium-desktop's tmpfiles.d).
	GreeterCacheDir = "/var/cache/dms-greeter"
	GreeterStateDir = GreeterCacheDir + "/.local/state"
	// GreeterMemoryFile is the greeter's memory, mode GreeterMemoryMode.
	GreeterMemoryFile = GreeterStateDir + "/memory.json"
	GreeterDirMode    = 0o750
	GreeterMemoryMode = 0o640
	// GreeterSession is the session the greeter starts: plain Hyprland,
	// not Hyprland's uwsm session.
	GreeterSession = "/usr/share/wayland-sessions/hyprland.desktop"
)

// GreeterMemory is the greeter's memory.json naming user as the last
// user, with plain Hyprland as the session (the same session
// osmium-desktop's tmpfiles.d seeds when there is no account yet).
func GreeterMemory(user string) []byte {
	desktopID := GreeterSession[strings.LastIndex(GreeterSession, "/")+1:]
	session := map[string]string{"sessionId": GreeterSession, "desktopId": desktopID}
	m := map[string]any{
		"lastSessionId":        GreeterSession,
		"lastSessionDesktopId": desktopID,
		"lastSuccessfulUser":   user,
		"userSessions":         map[string]any{user: session},
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		panic(err) // only strings: cannot fail
	}
	return append(b, '\n')
}
