// Package answers holds the few things the installer asks the user, and
// reads them from a JSON file for unattended (test) installs.
package answers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/matjam/osmium/installer/internal/secret"
)

// Answers is everything the installer needs from the user. Everything else
// is decided by Osmium.
type Answers struct {
	// Disk is the whole-disk device to erase, e.g. /dev/nvme0n1.
	Disk string `json:"disk"`
	// Hostname is a single DNS label.
	Hostname string `json:"hostname"`
	// Timezone is an IANA zone name such as Europe/London.
	Timezone string `json:"timezone"`
	// Keymap is a console keymap name such as us or de-latin1.
	Keymap string `json:"keymap"`
	// ConfirmErase must repeat Disk exactly. In interactive mode the TUI
	// fills it in after the user confirms; in a file it is the written
	// equivalent of saying "yes, erase this disk".
	ConfirmErase string `json:"confirm_erase"`

	// RecoveryKeyFile, if set, is where the LUKS recovery key is written
	// in addition to being reported. Used by unattended installs.
	RecoveryKeyFile string `json:"recovery_key_file,omitempty"`
	// KernelCmdlineExtra is appended to the installed kernel command line
	// (the VM test uses it for a serial console).
	KernelCmdlineExtra string `json:"kernel_cmdline_extra,omitempty"`
	// SkipSecureBootEnroll leaves the firmware's keys alone even when it
	// is in Setup Mode: the system is still installed signed, and
	// osmium-secureboot-enroll enrols the keys later. For machines where
	// another OS seals its own disk key to PCR 7 (BitLocker), and for the
	// VM test of the later-enrolment path. Not asked by the TUI.
	SkipSecureBootEnroll bool `json:"skip_secure_boot_enroll,omitempty"`

	// UserName, RealName and Password describe the user's account, which
	// the installer creates as a systemd-homed home. All optional: with
	// no UserName and Password, the first boot asks for the account.
	// RealName may be empty. Password never prints (see package secret).
	UserName string        `json:"user_name,omitempty"`
	RealName string        `json:"real_name,omitempty"`
	Password secret.Secret `json:"password,omitempty"`
}

// Validation errors. Callers can match them with errors.Is.
var (
	ErrMissing      = errors.New("missing answer")
	ErrHostname     = errors.New("invalid hostname")
	ErrTimezone     = errors.New("unknown timezone")
	ErrKeymap       = errors.New("unknown keymap")
	ErrDisk         = errors.New("invalid disk")
	ErrNotConfirmed = errors.New("erase not confirmed")
	ErrCmdline      = errors.New("invalid kernel command line")
)

// Catalog reports which timezones and keymaps exist on this system.
type Catalog interface {
	HasTimezone(name string) bool
	HasKeymap(name string) bool
}

// Parse reads answers from JSON. Unknown fields are rejected so a typo in
// a test answers file fails loudly instead of being ignored.
func Parse(r io.Reader) (Answers, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var a Answers
	if err := dec.Decode(&a); err != nil {
		return Answers{}, fmt.Errorf("parse answers: %w", err)
	}
	if dec.More() {
		return Answers{}, errors.New("parse answers: trailing data after JSON object")
	}
	return a, nil
}

var hostnameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidHostname reports whether h is a lowercase RFC 1123 label.
func ValidHostname(h string) bool { return hostnameRE.MatchString(h) }

// Validate checks every answer. It returns all problems joined, so a bad
// answers file is fixed in one pass.
func (a Answers) Validate(c Catalog) error {
	var errs []error
	if a.Disk == "" {
		errs = append(errs, fmt.Errorf("%w: disk", ErrMissing))
	} else if !strings.HasPrefix(a.Disk, "/dev/") || strings.ContainsAny(a.Disk, " \t\n") {
		errs = append(errs, fmt.Errorf("%w: %q must be a /dev path", ErrDisk, a.Disk))
	}
	switch {
	case a.Hostname == "":
		errs = append(errs, fmt.Errorf("%w: hostname", ErrMissing))
	case !ValidHostname(a.Hostname):
		errs = append(errs, fmt.Errorf("%w: %q (use lowercase letters, digits and hyphens, at most 63)", ErrHostname, a.Hostname))
	}
	switch {
	case a.Timezone == "":
		errs = append(errs, fmt.Errorf("%w: timezone", ErrMissing))
	case !c.HasTimezone(a.Timezone):
		errs = append(errs, fmt.Errorf("%w: %q", ErrTimezone, a.Timezone))
	}
	switch {
	case a.Keymap == "":
		errs = append(errs, fmt.Errorf("%w: keymap", ErrMissing))
	case !c.HasKeymap(a.Keymap):
		errs = append(errs, fmt.Errorf("%w: %q", ErrKeymap, a.Keymap))
	}
	if a.Disk != "" && a.ConfirmErase != a.Disk {
		errs = append(errs, fmt.Errorf("%w: confirm_erase must equal disk %q", ErrNotConfirmed, a.Disk))
	}
	if strings.ContainsAny(a.KernelCmdlineExtra, "\n\r") {
		errs = append(errs, fmt.Errorf("%w: kernel_cmdline_extra contains a newline", ErrCmdline))
	}
	errs = append(errs, a.validateAccount()...)
	return errors.Join(errs...)
}
