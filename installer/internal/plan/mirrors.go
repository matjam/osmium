package plan

import "strings"

// Mirrors are the official Arch mirrors the live ISO, the ISO build and the
// installed system use, in order. pacman tries the next server when one
// fails or answers 404 (a mirror caught mid-sync), so one mirror out of
// step cannot fail an install. Chosen from archlinux.org/mirrors/status
// for score and sync delay: Arch's own mirrors first (geo-routed, the
// Fastly CDN, then regional ones), two independent tier-1-fed mirrors
// last.
var Mirrors = []string{
	"https://geo.mirror.pkgbuild.com/$repo/os/$arch",
	"https://fastly.mirror.pkgbuild.com/$repo/os/$arch",
	"https://losangeles.mirror.pkgbuild.com/$repo/os/$arch",
	"https://frankfurt.mirror.pkgbuild.com/$repo/os/$arch",
	"https://london.mirror.pkgbuild.com/$repo/os/$arch",
	"https://arch.mirror.constant.com/$repo/os/$arch",
	"https://mirror.rackspace.com/archlinux/$repo/os/$arch",
}

// Mirrorlist renders /etc/pacman.d/mirrorlist.
func Mirrorlist() string {
	var b strings.Builder
	b.WriteString("# Osmium mirror list: official Arch mirrors, tried in order.\n")
	b.WriteString("# pacman moves on to the next server when one fails, so keep several.\n")
	for _, m := range Mirrors {
		b.WriteString("Server = " + m + "\n")
	}
	return b.String()
}
