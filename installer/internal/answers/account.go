package answers

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/matjam/osmium/installer/internal/secret"
)

// Account validation errors.
var (
	ErrUserName = errors.New("invalid user name")
	ErrReserved = errors.New("reserved user name")
	ErrRealName = errors.New("invalid real name")
	ErrPassword = errors.New("invalid password")
)

// MaxUserNameLen is useradd's limit (and utmp's).
const MaxUserNameLen = 32

// maxRealNameLen keeps the GECOS field to something a login screen shows.
const maxRealNameLen = 128

// userNameRE is the portable subset homed and useradd both accept:
// lowercase, starting with a letter or underscore.
var userNameRE = regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`)

// reservedUserNames are system users and groups on an Osmium system (from
// Arch's filesystem and systemd packages and the packages Osmium
// installs), plus names that mean something to tools. homed creates a
// group named after the user, so group names count too. The installer
// also checks the installed system's own passwd and group files before
// creating the account.
var reservedUserNames = []string{
	"root", "bin", "daemon", "mail", "ftp", "http", "nobody", "dbus", "polkitd", "uuidd", "git",
	"avahi", "colord", "cups", "rtkit", "usbmux", "geoclue", "greeter", "nm-openconnect", "nm-openvpn",
	"alpm", "tss", "brltty", "dnsmasq", "flatpak", "gdm", "sddm", "pipewire", "saned", "named",
	"adm", "wheel", "users", "sys", "log", "kmem", "tty", "utmp", "audio", "video", "input", "kvm",
	"disk", "lp", "optical", "render", "sgx", "storage", "uucp", "floppy", "tape", "network",
	"power", "scanner", "rfkill", "games", "lock", "mem", "smmsp", "proc", "nogroup",
	"sudo", "systemd",
}

// reservedPrefixes are name prefixes systemd and others use for their own
// accounts.
var reservedPrefixes = []string{"systemd-", "vm-", "container-", "dynamic"}

// ValidUserName returns nil if name can be the user's login name, or an
// error that says what is wrong, written for the person typing it.
func ValidUserName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%w: empty", ErrUserName)
	case len(name) > MaxUserNameLen:
		return fmt.Errorf("%w: at most %d characters", ErrUserName, MaxUserNameLen)
	case !userNameRE.MatchString(name):
		return fmt.Errorf("%w: %q (use lowercase letters, digits, - and _, starting with a letter)", ErrUserName, name)
	case slices.Contains(reservedUserNames, name):
		return fmt.Errorf("%w: %q belongs to the system", ErrReserved, name)
	}
	for _, p := range reservedPrefixes {
		if strings.HasPrefix(name, p) {
			return fmt.Errorf("%w: names starting %q belong to the system", ErrReserved, p)
		}
	}
	return nil
}

// ValidRealName returns nil if the optional real (display) name can go in
// a user record: printable text without colons, at most 128 characters.
func ValidRealName(name string) error {
	if !utf8.ValidString(name) {
		return fmt.Errorf("%w: not valid UTF-8", ErrRealName)
	}
	if utf8.RuneCountInString(name) > maxRealNameLen {
		return fmt.Errorf("%w: at most %d characters", ErrRealName, maxRealNameLen)
	}
	if strings.ContainsRune(name, ':') {
		return fmt.Errorf("%w: no colons", ErrRealName)
	}
	if strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return fmt.Errorf("%w: only printable characters", ErrRealName)
	}
	if name != strings.TrimSpace(name) {
		return fmt.Errorf("%w: no spaces at either end", ErrRealName)
	}
	return nil
}

// ValidPassword returns nil if pw can be the login password. The value is
// never part of the error.
func ValidPassword(pw secret.Secret) error {
	if pw.Empty() {
		return fmt.Errorf("%w: empty", ErrPassword)
	}
	if !utf8.Valid(pw) {
		return fmt.Errorf("%w: not valid UTF-8", ErrPassword)
	}
	for _, c := range pw {
		if c < 0x20 || c == 0x7f {
			return fmt.Errorf("%w: contains a control character", ErrPassword)
		}
	}
	return nil
}

// HasAccount reports whether the answers ask for the account to be
// created at install time. Without one, first boot asks for it.
func (a Answers) HasAccount() bool { return a.UserName != "" || !a.Password.Empty() }

func (a Answers) validateAccount() []error {
	if !a.HasAccount() {
		if a.RealName != "" {
			return []error{fmt.Errorf("%w: user_name", ErrMissing)}
		}
		return nil
	}
	var errs []error
	if a.UserName == "" {
		errs = append(errs, fmt.Errorf("%w: user_name", ErrMissing))
	} else if err := ValidUserName(a.UserName); err != nil {
		errs = append(errs, err)
	}
	if err := ValidRealName(a.RealName); err != nil {
		errs = append(errs, err)
	}
	if err := ValidPassword(a.Password); err != nil {
		errs = append(errs, err)
	}
	return errs
}
