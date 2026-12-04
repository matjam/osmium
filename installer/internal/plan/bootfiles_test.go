package plan

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestMirrorlist(t *testing.T) {
	got := Mirrorlist()
	var servers []string
	for _, line := range strings.Split(got, "\n") {
		if s, ok := strings.CutPrefix(line, "Server = "); ok {
			servers = append(servers, s)
		} else if line != "" && !strings.HasPrefix(line, "#") {
			t.Errorf("unexpected line %q", line)
		}
	}
	if len(servers) < 4 {
		t.Fatalf("only %d servers; one stale mirror must not fail an install", len(servers))
	}
	if servers[0] != "https://geo.mirror.pkgbuild.com/$repo/os/$arch" {
		t.Errorf("first server = %q", servers[0])
	}
	hosts := map[string]bool{}
	for _, s := range servers {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Path, "/$repo/os/$arch") {
			t.Errorf("bad server %q", s)
			continue
		}
		if hosts[u.Host] {
			t.Errorf("duplicate host %s", u.Host)
		}
		hosts[u.Host] = true
	}
	var independent int
	for h := range hosts {
		if !strings.HasSuffix(h, ".pkgbuild.com") {
			independent++
		}
	}
	if independent < 2 {
		t.Errorf("want at least two mirrors not run by Arch, have %d", independent)
	}
}

func TestBootChainFiles(t *testing.T) {
	files := map[string]SystemFile{}
	for _, f := range BootChainFiles() {
		if _, dup := files[f.Path]; dup {
			t.Errorf("duplicate %s", f.Path)
		}
		if !strings.HasPrefix(f.Path, "/") {
			t.Errorf("%s is not absolute", f.Path)
		}
		files[f.Path] = f
	}

	// sbctl's post hook signs the kernel after ours would hash it; it is
	// shadowed by a same-named, non-executable entry in /etc.
	if f := files["/etc/initcpio/post/sbctl"]; f.Symlink != "/dev/null" {
		t.Errorf("sbctl post hook not masked: %+v", f)
	}
	post := files["/etc/initcpio/post/osmium-boot"]
	if post.Mode != 0o755 || !strings.HasPrefix(post.Content, "#!/bin/sh\n") || !strings.Contains(post.Content, "exec "+BootTool+" update\n") {
		t.Errorf("mkinitcpio post hook = %+v", post)
	}

	hook := files["/etc/pacman.d/hooks/zzz-osmium-boot.hook"]
	if !strings.Contains(hook.Content, "Target = usr/share/limine/BOOTX64.EFI\n") ||
		!strings.Contains(hook.Content, "When = PostTransaction\n") ||
		!strings.Contains(hook.Content, "Exec = "+BootTool+" update\n") {
		t.Errorf("pacman hook:\n%s", hook.Content)
	}
	// alpm runs hooks in file name order: after sbctl's zz-sbctl.hook.
	if name := "zzz-osmium-boot.hook"; name < "zz-sbctl.hook" {
		t.Error("pacman hook sorts before sbctl's")
	}

	path := files["/etc/systemd/system/osmium-boot-update.path"]
	if !strings.Contains(path.Content, "PathChanged=/boot/"+LimineConfName+"\n") {
		t.Errorf("path unit:\n%s", path.Content)
	}
	reseal := files["/etc/systemd/system/osmium-tpm-reseal.service"]
	for _, want := range []string{
		"ConditionPathExists=/var/lib/osmium/tpm-reseal-pending\n",
		"ExecStart=" + BootTool + " reseal-tpm\n",
		"WantedBy=multi-user.target\n",
	} {
		if !strings.Contains(reseal.Content, want) {
			t.Errorf("reseal unit lacks %q:\n%s", want, reseal.Content)
		}
	}
	enroll := files["/usr/local/bin/osmium-secureboot-enroll"]
	if enroll.Mode != 0o755 || !strings.Contains(enroll.Content, "exec "+BootTool+" enroll-keys \"$@\"\n") {
		t.Errorf("enroll script = %+v", enroll)
	}

	for _, u := range BootChainUnits {
		if _, ok := files["/etc/systemd/system/"+u]; !ok {
			t.Errorf("enabled unit %s is not written", u)
		}
	}
}

func TestSnapper(t *testing.T) {
	conf := SnapperRootConfig()
	vals := map[string]string{}
	for _, line := range strings.Split(conf, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
			t.Errorf("bad line %q", line)
			continue
		}
		vals[k] = v[1 : len(v)-1]
	}
	for k, want := range map[string]string{
		"SUBVOLUME": "/", "FSTYPE": "btrfs", "TIMELINE_CREATE": "no",
		"NUMBER_CLEANUP": "yes", "ALLOW_GROUPS": "wheel",
	} {
		if vals[k] != want {
			t.Errorf("%s = %q, want %q", k, vals[k], want)
		}
	}
	if SnapperConfD() != "# Written by the Osmium installer.\nSNAPPER_CONFIGS=\"root\"\n" {
		t.Errorf("conf.d = %q", SnapperConfD())
	}
	// Snapshots live in the top-level @snapshots subvolume.
	if !slices.Contains(Subvolumes, Subvolume{Name: "@snapshots", Mount: "/.snapshots"}) {
		t.Error("no @snapshots subvolume at /.snapshots")
	}
	for _, p := range []string{"snapper", "snap-pac", "sbctl"} {
		if !slices.Contains(Packages, p) {
			t.Errorf("package %s not installed", p)
		}
	}
	if !slices.Contains(EnabledUnits, "snapper-cleanup.timer") {
		t.Error("snapper cleanup not enabled")
	}
}
