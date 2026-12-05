package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/matjam/osmium/installer/internal/plan"
	"github.com/matjam/osmium/installer/internal/secret"
)

const testPassword = "Tr0ub4dor&3-horse"

// liveRecord is what homed writes for a new user on the live system:
// signed, with a binding and status keyed by the live machine ID.
const liveRecord = `{
	"userName": "alice",
	"realName": "Alice Example",
	"storage": "luks",
	"imagePath": "/home/alice.home",
	"lastChangeUSec": 1796420636618157,
	"privileged": {"hashedPassword": ["$y$j9T$salt$hash"]},
	"signature": [{"data": "c2ln", "key": "-----BEGIN PUBLIC KEY-----\nMCow\n-----END PUBLIC KEY-----\n"}],
	"binding": {"1272fe8949cf4464afcd870595c89c1c": {"uid": 60456, "imagePath": "/home/alice.home"}},
	"status": {"1272fe8949cf4464afcd870595c89c1c": {"state": "inactive"}}
}`

// fakeHomed stands in for the live system's homed and homectl.
type fakeHomed struct {
	records string // the live /var/lib/systemd/home
	// password is what homectl create received through NEWPASSWORD.
	password string
	envKey   string
	removed  bool
}

func (h *fakeHomed) run(target string, args []string) error {
	switch args[0] {
	case "create":
		user := args[1]
		os.WriteFile(filepath.Join(h.records, user+".identity"), []byte(liveRecord), 0o600)
		os.WriteFile(filepath.Join(h.records, "local.private"), []byte("PRIVATE"), 0o400)
		os.WriteFile(filepath.Join(h.records, "local.public"), []byte("PUBLIC"), 0o444)
		// The bind mount makes the live /home the target's.
		os.WriteFile(filepath.Join(target, "home", user+".home"), []byte("LUKS"), 0o600)
	case "remove":
		h.removed = true
		os.Remove(filepath.Join(h.records, args[1]+".identity"))
		os.Remove(filepath.Join(target, "home", args[1]+".home"))
	case "unregister":
		os.Remove(filepath.Join(h.records, args[1]+".identity"))
	}
	return nil
}

func (f *fakeRunner) RunSecretEnv(ctx context.Context, key string, value secret.Secret, name string, args ...string) error {
	if f.homed != nil {
		f.homed.envKey, f.homed.password = key, string(value)
	}
	return f.Run(ctx, name, args...)
}

type accountSetup struct {
	target string
	fr     *fakeRunner
	in     *Installer
	log    *bytes.Buffer
	homed  *fakeHomed
	p      plan.Plan
}

func newAccountSetup(t *testing.T) *accountSetup {
	t.Helper()
	target := t.TempDir()
	live := t.TempDir()
	homed := &fakeHomed{records: filepath.Join(live, "var/lib/systemd/home")}
	for _, d := range []string{homed.records, filepath.Join(live, "home"), filepath.Join(live, "etc/skel"), filepath.Join(target, "home")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fr := &fakeRunner{target: target, homed: homed}
	var logBuf bytes.Buffer
	in := New(fr, slog.New(slog.NewTextHandler(&logBuf, nil)), target, t.TempDir())
	in.RepoSource = "/live/repo"
	in.EFIVars = fakeEFIVars(t, false, false)
	in.LiveHome = filepath.Join(live, "home")
	in.LiveSkel = filepath.Join(live, "etc/skel")
	in.LiveRecordDir = homed.records
	p := plan.Plan{Disk: "/dev/vda", Hostname: "box", Timezone: "UTC", Keymap: "us",
		Account: &plan.Account{UserName: "alice", RealName: "Alice Example", Password: secret.Secret(testPassword)}}
	return &accountSetup{target: target, fr: fr, in: in, log: &logBuf, homed: homed, p: p}
}

// noPassword checks the password is nowhere the installer writes to.
func (s *accountSetup) noPassword(t *testing.T, extra ...string) {
	t.Helper()
	for _, where := range append([]string{s.log.String(), strings.Join(s.fr.cmds, "\n")}, extra...) {
		if strings.Contains(where, testPassword) {
			t.Errorf("password leaked into: %s", where)
		}
	}
	filepath.WalkDir(s.target, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(testPassword)) {
				t.Errorf("password written to %s", p)
			}
		}
		return nil
	})
}

func TestInstallCreatesAccount(t *testing.T) {
	s := newAccountSetup(t)
	pw := s.p.Account.Password
	res, err := s.in.Install(context.Background(), s.p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Account != (AccountResult{UserName: "alice"}) {
		t.Errorf("account result = %+v", res.Account)
	}

	// The password reached homectl through its environment, and only there.
	if s.homed.envKey != "NEWPASSWORD" || s.homed.password != testPassword {
		t.Errorf("homectl got %s=%q", s.homed.envKey, s.homed.password)
	}
	if !bytes.Equal(pw, make([]byte, len(testPassword))) {
		t.Error("password not wiped after the install")
	}
	s.noPassword(t, res.Account.Error)

	// The commands, in order.
	liveHome, liveSkel := s.in.LiveHome, s.in.LiveSkel
	want := []string{
		"systemctl start systemd-homed.service",
		"mount --bind " + filepath.Join(s.target, "home") + " " + liveHome,
		"mount --bind " + filepath.Join(s.target, "etc/skel") + " " + liveSkel,
		"homectl create alice --match=any --storage=luks --fs-type=btrfs --luks-discard=yes " +
			"--image-path=/home/alice.home --member-of=wheel --shell=/usr/bin/fish --real-name=Alice Example",
		"homectl deactivate-all",
		"umount " + liveSkel,
		"umount " + liveHome,
		"homectl unregister alice",
	}
	last := -1
	for _, c := range want {
		i := slices.Index(s.fr.cmds, c)
		if i < 0 {
			t.Fatalf("missing %q in:\n%s", c, strings.Join(s.fr.cmds, "\n"))
		}
		if i < last {
			t.Errorf("%q out of order", c)
		}
		last = i
	}
	if snap := s.fr.index("arch-chroot " + s.target + " snapper"); snap < last {
		t.Error("account created after the first snapshot")
	}
	if s.fr.index("pacstrap") > s.fr.index("homectl create") {
		t.Error("account created before pacstrap")
	}

	// The record and key pair, with homed's modes, and the record without
	// the live system's binding and status.
	dir := filepath.Join(s.target, plan.HomedRecordDir)
	for name, mode := range map[string]os.FileMode{"alice.identity": 0o600, "local.private": 0o400, "local.public": 0o444} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil || st.Mode().Perm() != mode {
			t.Errorf("%s: %v, %v (want mode %v)", name, st, err, mode)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "alice.identity"))
	var rec map[string]any
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	if _, ok := rec["binding"]; ok {
		t.Error("live binding copied to the new system")
	}
	if _, ok := rec["status"]; ok {
		t.Error("live status copied to the new system")
	}
	if rec["userName"] != "alice" || rec["signature"] == nil || !strings.Contains(string(b), "1796420636618157") {
		t.Errorf("record changed: %s", b)
	}
	// The live system forgot the user.
	if _, err := os.Stat(filepath.Join(s.homed.records, "alice.identity")); !os.IsNotExist(err) {
		t.Error("live record left behind")
	}
}

func TestAccountFailureFallsBackToFirstBoot(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(s *accountSetup)
		created bool // homectl create ran (and the home must be removed)
	}{
		{
			name: "homectl create fails",
			setup: func(s *accountSetup) {
				s.fr.fail = func(c string) error {
					if strings.HasPrefix(c, "homectl create") {
						return errors.New("homectl create: exit status 1: Failed to create user home: Operation not permitted")
					}
					return nil
				}
			},
		},
		{
			name: "record missing after create",
			setup: func(s *accountSetup) {
				s.fr.fail = func(c string) error {
					if strings.HasPrefix(c, "homectl deactivate-all") {
						os.Remove(filepath.Join(s.homed.records, "local.public"))
					}
					return nil
				}
			},
			created: true,
		},
		{
			name: "name taken on the new system",
			setup: func(s *accountSetup) {
				s.p.Account.UserName = "video"
			},
		},
		{
			name: "live home in use",
			setup: func(s *accountSetup) {
				os.WriteFile(filepath.Join(s.in.LiveHome, "bob.home"), nil, 0o600)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newAccountSetup(t)
			tt.setup(s)
			res, err := s.in.Install(context.Background(), s.p)
			if err != nil {
				t.Fatalf("install failed with the account: %v", err)
			}
			if res.Account.UserName != "" || res.Account.Error == "" {
				t.Errorf("account result = %+v", res.Account)
			}
			s.noPassword(t, res.Account.Error)
			if !strings.Contains(s.log.String(), "first boot will ask") {
				t.Errorf("failure not logged:\n%s", s.log.String())
			}
			// Nothing of the account is left on the new system, and the
			// live /home is the live one again.
			if left, _ := os.ReadDir(filepath.Join(s.target, plan.HomedRecordDir)); len(left) != 0 {
				t.Errorf("left in the new system's homed directory: %v", left)
			}
			if _, err := os.Stat(filepath.Join(s.target, "home", s.p.Account.UserName+".home")); !os.IsNotExist(err) {
				t.Error("home image left on the new system")
			}
			if s.fr.has("mount --bind") != s.fr.has("umount "+s.in.LiveHome) {
				t.Error("bind mount not undone")
			}
			if s.homed.removed != tt.created {
				t.Errorf("homectl remove ran = %v, want %v", s.homed.removed, tt.created)
			}
			if !s.fr.has("arch-chroot " + s.target + " snapper") {
				t.Error("install did not carry on to the snapshot")
			}
		})
	}
}

func TestInstallWithoutAccount(t *testing.T) {
	s := newAccountSetup(t)
	s.p.Account = nil
	res, err := s.in.Install(context.Background(), s.p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Account != (AccountResult{}) || s.fr.has("homectl") || s.fr.has("mount --bind") {
		t.Errorf("account step ran without an account: %+v", res.Account)
	}
}

func TestIdentityForTarget(t *testing.T) {
	out, err := plan.IdentityForTarget([]byte(liveRecord), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "1272fe8949cf4464afcd870595c89c1c") {
		t.Errorf("live machine ID kept: %s", out)
	}
	if _, err := plan.IdentityForTarget([]byte(liveRecord), "bob"); err == nil {
		t.Error("record for another user accepted")
	}
	unsigned := strings.Replace(liveRecord, `"signature"`, `"sig"`, 1)
	if _, err := plan.IdentityForTarget([]byte(unsigned), "alice"); err == nil {
		t.Error("unsigned record accepted")
	}
}
