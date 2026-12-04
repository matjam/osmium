package plan

import (
	"errors"
	"fmt"
	"strings"
)

// Osmium's package repository.
//
// The installed system's pacman.conf lists [osmium] above [core], with its
// servers in OsmiumMirrorlist (owned by osmium-base), so moving the
// repository to a web host is a one-line change in that package. Until
// then the server is a local copy of the ISO's repository at RepoDir,
// which the installer copies in. Arch's own repositories use
// ArchMirrorlist, also owned by osmium-base, so Osmium's choice of mirrors
// is updated like any other package file.
const (
	RepoName         = "osmium"
	RepoDir          = "/var/lib/osmium/repo"
	OsmiumMirrorlist = "/etc/pacman.d/osmium-mirrorlist"
	ArchMirrorlist   = "/etc/pacman.d/osmium-arch-mirrorlist"
	stockMirrorlist  = "/etc/pacman.d/mirrorlist"
)

var errNoCore = errors.New("pacman.conf has no [core] section")

// PacmanConf rewrites pacman's stock pacman.conf for Osmium: [osmium] goes
// above [core], and the Arch repositories include Osmium's mirror list
// instead of the stock one. Everything else is left as pacman ships it.
// It is idempotent.
func PacmanConf(stock string) (string, error) {
	lines := strings.SplitAfter(stock, "\n")
	var out []string
	inserted := strings.Contains(stock, "\n["+RepoName+"]")
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == "[core]" && !inserted {
			out = append(out, fmt.Sprintf("[%s]\nInclude = %s\n\n", RepoName, OsmiumMirrorlist))
			inserted = true
		}
		if k, v, ok := strings.Cut(t, "="); ok && strings.TrimSpace(k) == "Include" && strings.TrimSpace(v) == stockMirrorlist {
			line = "Include = " + ArchMirrorlist + "\n"
		}
		out = append(out, line)
	}
	if !inserted {
		return "", errNoCore
	}
	return strings.Join(out, ""), nil
}

// LiveRepoServer is the [osmium] server on the live ISO and, for now, on
// the installed system: the repository copy at RepoDir.
func LiveRepoServer() string { return "file://" + RepoDir }
