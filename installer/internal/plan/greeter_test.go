package plan

import (
	"encoding/json"
	"testing"
)

func TestGreeterMemory(t *testing.T) {
	var m struct {
		LastSessionID        string `json:"lastSessionId"`
		LastSessionDesktopID string `json:"lastSessionDesktopId"`
		LastSuccessfulUser   string `json:"lastSuccessfulUser"`
		UserSessions         map[string]struct {
			SessionID string `json:"sessionId"`
			DesktopID string `json:"desktopId"`
		} `json:"userSessions"`
	}
	b := GreeterMemory(`o"dd`)
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	if m.LastSuccessfulUser != `o"dd` {
		t.Errorf("lastSuccessfulUser = %q", m.LastSuccessfulUser)
	}
	if m.LastSessionID != "/usr/share/wayland-sessions/hyprland.desktop" || m.LastSessionDesktopID != "hyprland.desktop" {
		t.Errorf("session = %q, %q; want plain Hyprland", m.LastSessionID, m.LastSessionDesktopID)
	}
	s, ok := m.UserSessions[`o"dd`]
	if !ok || s.SessionID != m.LastSessionID || s.DesktopID != "hyprland.desktop" {
		t.Errorf("userSessions = %+v", m.UserSessions)
	}
	if b[len(b)-1] != '\n' {
		t.Error("no final newline")
	}
}
