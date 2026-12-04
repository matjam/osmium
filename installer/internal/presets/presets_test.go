package presets

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseRules(t *testing.T) {
	in := `# comment
; also a comment
enable greetd.service
disable systemd-networkd.service
enable greetd.service
enable getty@.service tty2
enable *.socket
mask foo.service

enable bluetooth.service
`
	got, err := ParseRules(System, strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []Rule{
		{System, Enable, "greetd.service"},
		{System, Disable, "systemd-networkd.service"},
		{System, Enable, "bluetooth.service"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestTouchedUnits(t *testing.T) {
	got := TouchedUnits([]string{
		"usr/lib/systemd/system/greetd.service",
		"usr/lib/systemd/user/dms.service\n",
		"/usr/lib/systemd/system/cups.socket",
		"usr/lib/systemd/system/greetd.service.d/osmium.conf",
		"usr/lib/systemd/system/greetd.service.d/",
		"usr/lib/systemd/system/",
		"usr/lib/systemd/system/sockets.target.wants/",
		"usr/lib/systemd/system-preset/80-osmium.preset",
		"usr/bin/greetd",
	})
	want := map[Rule]bool{
		{Scope: System, Unit: "greetd.service"}: true,
		{Scope: User, Unit: "dms.service"}:      true,
		{Scope: System, Unit: "cups.socket"}:    true,
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k := range want {
		if !got[k] {
			t.Errorf("missing %v in %v", k, got)
		}
	}
}

func TestPlan(t *testing.T) {
	rules := []Rule{
		{System, Enable, "greetd.service"},
		{System, Enable, "bluetooth.service"},
		{System, Disable, "systemd-networkd.service"},
		{User, Enable, "dms.service"},
		{System, Enable, "cups.socket"},
		{System, Disable, "greetd.service"}, // a later rule for the same unit loses
	}
	all := func(Rule) bool { return true }
	cases := []struct {
		name    string
		applied []string
		touched []Rule
		exists  func(Rule) bool
		want    []string
	}{
		{
			name:   "fresh machine applies every rule",
			exists: all,
			want: []string{"system enable greetd.service", "system enable bluetooth.service",
				"system disable systemd-networkd.service", "user enable dms.service", "system enable cups.socket"},
		},
		{
			name: "applied rules are not applied again on upgrade",
			applied: []string{"system enable greetd.service", "system enable bluetooth.service",
				"system disable systemd-networkd.service", "user enable dms.service", "system enable cups.socket"},
			exists: all,
		},
		{
			name: "a new rule is applied once",
			applied: []string{"system enable greetd.service", "system disable systemd-networkd.service",
				"user enable dms.service", "system enable cups.socket"},
			exists: all,
			want:   []string{"system enable bluetooth.service"},
		},
		{
			name: "a unit installed by this transaction is preset again",
			applied: []string{"system enable greetd.service", "system enable bluetooth.service",
				"system disable systemd-networkd.service", "user enable dms.service", "system enable cups.socket"},
			touched: []Rule{{Scope: System, Unit: "cups.socket"}, {Scope: System, Unit: "unrelated.service"}},
			exists:  all,
			want:    []string{"system enable cups.socket"},
		},
		{
			name:   "rules for units not installed wait",
			exists: func(r Rule) bool { return r.Unit != "cups.socket" && r.Unit != "dms.service" },
			want:   []string{"system enable greetd.service", "system enable bluetooth.service", "system disable systemd-networkd.service"},
		},
		{
			name:    "the scope matters",
			applied: []string{"system enable greetd.service", "system enable bluetooth.service", "system disable systemd-networkd.service", "system enable cups.socket"},
			touched: []Rule{{Scope: System, Unit: "dms.service"}},
			exists:  all,
			want:    []string{"user enable dms.service"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			applied := map[string]bool{}
			for _, k := range tc.applied {
				applied[k] = true
			}
			touched := map[Rule]bool{}
			for _, r := range tc.touched {
				touched[r] = true
			}
			var got []string
			for _, r := range Plan(rules, applied, touched, tc.exists) {
				got = append(got, r.Key())
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestApplyGroupsByScope(t *testing.T) {
	var calls []string
	run := func(_ context.Context, args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	plan := []Rule{{System, Enable, "a.service"}, {User, Enable, "u.service"}, {System, Disable, "b.service"}}
	if err := Apply(context.Background(), "/", plan, run); err != nil {
		t.Fatal(err)
	}
	if err := Apply(context.Background(), "/mnt", plan[:1], run); err != nil {
		t.Fatal(err)
	}
	want := []string{"preset a.service b.service", "--global preset u.service", "--root=/mnt preset a.service"}
	if !slices.Equal(calls, want) {
		t.Fatalf("got %q, want %q", calls, want)
	}
}

func TestRun(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("usr/lib/systemd/system-preset/80-osmium.preset", "enable NetworkManager.service\n")
	write("usr/lib/systemd/system-preset/80-osmium-desktop.preset", "enable greetd.service\nenable cups.socket\n")
	write("usr/lib/systemd/system-preset/90-systemd.preset", "enable systemd-networkd.service\n")
	write("usr/lib/systemd/user-preset/80-osmium-desktop.preset", "enable dms.service\n")
	write("usr/lib/systemd/system/NetworkManager.service", "")
	write("usr/lib/systemd/system/greetd.service", "")
	write("usr/lib/systemd/system/systemd-networkd.service", "")
	write("usr/lib/systemd/user/dms.service", "")

	var calls []string
	run := func(_ context.Context, args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	ctx := context.Background()
	if _, err := Run(ctx, root, nil, run); err != nil {
		t.Fatal(err)
	}
	want := []string{"--root=" + root + " preset greetd.service NetworkManager.service", "--root=" + root + " --global preset dms.service"}
	if !slices.Equal(calls, want) {
		t.Fatalf("first run: got %q, want %q", calls, want)
	}

	// Nothing new: nothing runs, even though the administrator may since
	// have disabled a unit.
	calls = nil
	if _, err := Run(ctx, root, []string{"usr/lib/systemd/system/systemd-networkd.service"}, run); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("second run: got %q, want nothing", calls)
	}

	// cups arrives later: its socket is preset.
	write("usr/lib/systemd/system/cups.socket", "")
	calls = nil
	if _, err := Run(ctx, root, []string{"usr/lib/systemd/system/cups.socket"}, run); err != nil {
		t.Fatal(err)
	}
	if want := []string{"--root=" + root + " preset cups.socket"}; !slices.Equal(calls, want) {
		t.Fatalf("third run: got %q, want %q", calls, want)
	}
	state, err := os.ReadFile(filepath.Join(root, StateFile))
	if err != nil {
		t.Fatal(err)
	}
	wantState := "system enable NetworkManager.service\nsystem enable cups.socket\nsystem enable greetd.service\nuser enable dms.service\n"
	if string(state) != wantState {
		t.Fatalf("state %q, want %q", state, wantState)
	}
}
