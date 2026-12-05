package plan

import (
	"slices"
	"strings"
	"testing"

	"github.com/matjam/osmium/installer/internal/secret"
)

func TestHomectlCreateArgs(t *testing.T) {
	tests := []struct {
		name string
		a    Account
		want string
	}{
		{"with real name", Account{UserName: "alice", RealName: "Alice Example", Password: secret.Secret("pw-not-here")},
			"create alice --match=any --storage=luks --fs-type=btrfs --luks-discard=yes --image-path=/home/alice.home --member-of=wheel --shell=/usr/bin/fish --real-name=Alice Example"},
		{"without real name", Account{UserName: "bob", Password: secret.Secret("pw-not-here")},
			"create bob --match=any --storage=luks --fs-type=btrfs --luks-discard=yes --image-path=/home/bob.home --member-of=wheel --shell=/usr/bin/fish"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := HomectlCreateArgs(tt.a)
			if got := strings.Join(args, " "); got != tt.want {
				t.Errorf("args = %s\nwant   %s", got, tt.want)
			}
			if slices.ContainsFunc(args, func(s string) bool { return strings.Contains(s, "pw-not-here") }) {
				t.Error("password on the command line")
			}
			// The match must come before every per-machine setting.
			if slices.Index(args, "--match=any") > slices.IndexFunc(args, func(s string) bool { return strings.HasPrefix(s, "--storage") }) {
				t.Error("--match=any after --storage")
			}
		})
	}
}

func TestNameTaken(t *testing.T) {
	passwd := "root:x:0:0::/root:/usr/bin/bash\nhttp:x:33:33::/srv/http:/usr/bin/nologin\n"
	group := "root:x:0:root\nwheel:x:998:alice\nvideo:x:985:\n"
	tests := []struct {
		name string
		want bool
	}{
		{"root", true}, {"http", true}, {"wheel", true}, {"video", true},
		{"alice", false}, // a member of a group is not a group
		{"ro", false}, {"", false},
	}
	for _, tt := range tests {
		if got := NameTaken(tt.name, passwd, group); got != tt.want {
			t.Errorf("NameTaken(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}
