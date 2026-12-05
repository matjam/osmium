package plan

import (
	"bufio"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/matjam/osmium/installer/internal/secret"
)

// Account is the user's systemd-homed account, created during the install
// so the first boot goes straight to a login prompt.
type Account struct {
	UserName string
	RealName string // optional
	// Password never prints; it goes to homectl through its environment.
	Password secret.Secret
}

// homed's places, the same on the live system and the installed one.
const (
	// HomedRecordDir holds each user's signed record (<user>.identity)
	// and homed's signing key pair.
	HomedRecordDir = "/var/lib/systemd/home"
	// HomedPrivateKey signs records; HomedPublicKey verifies them. A
	// record signed by a key homed does not know is refused.
	HomedPrivateKey = "local.private"
	HomedPublicKey  = "local.public"
	// HomedNewPasswordEnv is how homectl takes a new password without a
	// prompt (systemd's ENVIRONMENT.md); homectl unsets it after reading.
	HomedNewPasswordEnv = "NEWPASSWORD"
)

// UserShell is the login shell of the accounts Osmium creates (osmium-base
// depends on fish). root keeps bash.
const UserShell = "/usr/bin/fish"

// HomeImagePath is where the LUKS image of user's home lives: homed's
// default for LUKS storage, pinned in the record.
func HomeImagePath(user string) string { return "/home/" + user + ".home" }

// IdentityFile is the name of user's record in HomedRecordDir.
func IdentityFile(user string) string { return user + ".identity" }

// HomedFile is a file the installer copies from the live system's homed
// into the installed system, with homed's own modes.
type HomedFile struct {
	Name string
	Mode uint32
}

// HomedFiles lists what the installed system's homed needs to accept the
// home created on the live system: the record and the key pair that
// signed it (so the installed system can also re-sign it, as homectl
// passwd does). Modes are the ones homed itself uses.
func HomedFiles(user string) []HomedFile {
	return []HomedFile{
		{IdentityFile(user), 0o600},
		{HomedPrivateKey, 0o400},
		{HomedPublicKey, 0o444},
	}
}

// HomectlCreateArgs is the homectl command line that creates a's home on
// the live system. The password is not in it.
//
// --match=any (-A) puts storage, file system and image path in the
// record's regular section. Without it homectl files them under
// perMachine, matched to the live ISO's machine ID, and the installed
// system (another machine ID) would not apply them. The skeleton
// directory is not named: the installer bind-mounts the target's
// /etc/skel over the live one instead, so no live path enters the record.
// The rest matches what homed-firstboot does on the installed system
// (osmium-base's drop-in and homed.conf: LUKS, btrfs, online discard,
// wheel, fish).
func HomectlCreateArgs(a Account) []string {
	args := []string{
		"create", a.UserName,
		"--match=any",
		"--storage=luks",
		"--fs-type=btrfs",
		"--luks-discard=yes",
		"--image-path=" + HomeImagePath(a.UserName),
		"--member-of=wheel",
		"--shell=" + UserShell,
	}
	if a.RealName != "" {
		args = append(args, "--real-name="+a.RealName)
	}
	return args
}

// IdentityForTarget prepares the live system's record of user for the
// installed system. It checks the record is user's, and drops the parts
// that belong to the live system: "binding" (where the home was found on
// that machine, keyed by the live ISO's machine ID) and "status" (runtime
// state). Neither is covered by the record's signature; homed on the
// installed system writes its own binding at first activation.
func IdentityForTarget(record []byte, user string) ([]byte, error) {
	dec := json.NewDecoder(strings.NewReader(string(record)))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("parse homed record: %w", err)
	}
	if name, _ := m["userName"].(string); name != user {
		return nil, fmt.Errorf("homed record is for %q, want %q", name, user)
	}
	if _, ok := m["signature"]; !ok {
		return nil, fmt.Errorf("homed record for %q is not signed", user)
	}
	if _, ok := m["secret"]; ok {
		return nil, fmt.Errorf("homed record for %q carries secrets", user)
	}
	delete(m, "binding")
	delete(m, "status")
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "\t")
	if err := enc.Encode(m); err != nil {
		return nil, fmt.Errorf("write homed record: %w", err)
	}
	return []byte(b.String()), nil
}

// NameTaken reports whether name is a user or group in the given
// passwd(5) or group(5) contents.
func NameTaken(name string, files ...string) bool {
	for _, f := range files {
		sc := bufio.NewScanner(strings.NewReader(f))
		for sc.Scan() {
			if field, _, ok := strings.Cut(sc.Text(), ":"); ok && field == name {
				return true
			}
		}
	}
	return false
}
