package plan

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestPacmanConf(t *testing.T) {
	stock, err := os.ReadFile("testdata/pacman.conf") // from the pacman package
	if err != nil {
		t.Fatal(err)
	}
	got, err := PacmanConf(string(stock))
	if err != nil {
		t.Fatal(err)
	}
	osmium := strings.Index(got, "[osmium]\nInclude = /etc/pacman.d/osmium-mirrorlist\n")
	core := strings.Index(got, "\n[core]\nInclude = /etc/pacman.d/osmium-arch-mirrorlist\n")
	extra := strings.Index(got, "\n[extra]\nInclude = /etc/pacman.d/osmium-arch-mirrorlist\n")
	chaotic := strings.Index(got, "\n[chaotic-aur]\nInclude = /etc/pacman.d/chaotic-mirrorlist\n")
	if osmium < 0 || core < osmium || extra < core || chaotic < extra {
		t.Errorf("pacman.conf:\n%s", got)
	}
	// Chaotic-AUR is the last repository, so Arch and Osmium win.
	if strings.Contains(got[chaotic+1:], "\n[") {
		t.Errorf("[chaotic-aur] is not last:\n%s", got)
	}
	// Commented-out stock lines and the options are untouched.
	if !strings.Contains(got, "#Include = /etc/pacman.d/mirrorlist\n") || !strings.Contains(got, "SigLevel    = Required DatabaseOptional\n") {
		t.Errorf("stock settings changed:\n%s", got)
	}
	for _, line := range strings.Split(got, "\n") {
		if !strings.HasPrefix(line, "#") && (strings.Contains(line, "TrustAll") || strings.Contains(line, "Never")) {
			t.Errorf("signature checking weakened: %q", line)
		}
	}
	if strings.Count(got, "\nSigLevel") != strings.Count(string(stock), "\nSigLevel") {
		t.Error("SigLevel lines changed")
	}
	again, err := PacmanConf(got)
	if err != nil || again != got {
		t.Errorf("not idempotent: %v\n%s", err, again)
	}
	if _, err := PacmanConf("[options]\n"); !errors.Is(err, errNoCore) {
		t.Errorf("no [core]: %v", err)
	}
}

// TestShippedMirrorlists checks osmium-base's mirror lists: several Arch
// mirrors over https so one out of sync cannot fail an install, and the
// [osmium] server is the local repository copy.
func TestShippedMirrorlists(t *testing.T) {
	read := func(name string) []string {
		b, err := os.ReadFile("../../../packages/osmium-base/root/etc/pacman.d/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var servers []string
		for _, line := range strings.Split(string(b), "\n") {
			if s, ok := strings.CutPrefix(line, "Server = "); ok {
				servers = append(servers, s)
			} else if line != "" && !strings.HasPrefix(line, "#") {
				t.Errorf("%s: unexpected line %q", name, line)
			}
		}
		return servers
	}
	arch := read("osmium-arch-mirrorlist")
	if len(arch) < 4 || arch[0] != "https://geo.mirror.pkgbuild.com/$repo/os/$arch" {
		t.Errorf("arch mirrors = %v", arch)
	}
	independent := 0
	for _, s := range arch {
		if !strings.HasPrefix(s, "https://") || !strings.HasSuffix(s, "/$repo/os/$arch") {
			t.Errorf("bad server %q", s)
		}
		if !strings.Contains(s, ".pkgbuild.com/") {
			independent++
		}
	}
	if independent < 2 {
		t.Errorf("want two mirrors not run by Arch, have %d", independent)
	}
	if osm := read("osmium-mirrorlist"); len(osm) != 1 || osm[0] != LiveRepoServer() {
		t.Errorf("osmium servers = %v, want %s", osm, LiveRepoServer())
	}
}
