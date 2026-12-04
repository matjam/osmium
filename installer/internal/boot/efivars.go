package boot

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// EFIVarsDir is where efivarfs is mounted.
const EFIVarsDir = "/sys/firmware/efi/efivars"

const globalVariableGUID = "8be4df61-93ca-11d2-aa0d-00e098032b8c"

// Firmware is the Secure Boot state of the UEFI firmware.
type Firmware struct {
	// UEFI is false when booted without UEFI (no efivarfs).
	UEFI bool
	// SecureBootCapable is false when the firmware has no Secure Boot
	// variables at all (for example OVMF built without it).
	SecureBootCapable bool
	// SecureBoot is true when the firmware enforced Secure Boot for this
	// boot.
	SecureBoot bool
	// SetupMode is true when no platform key is enrolled, so new keys can
	// be enrolled without authentication.
	SetupMode bool
}

// ReadFirmware reads the Secure Boot state from efivarfs at dir.
func ReadFirmware(dir string) (Firmware, error) {
	var fw Firmware
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fw, nil
		}
		return fw, fmt.Errorf("read EFI variables: %w", err)
	}
	fw.UEFI = true
	sb, okSB, err := readBoolVar(dir, "SecureBoot")
	if err != nil {
		return fw, err
	}
	sm, okSM, err := readBoolVar(dir, "SetupMode")
	if err != nil {
		return fw, err
	}
	fw.SecureBootCapable = okSB || okSM
	fw.SecureBoot, fw.SetupMode = sb, sm
	return fw, nil
}

// readBoolVar reads a one-byte global EFI variable. efivarfs prefixes the
// value with four bytes of attributes.
func readBoolVar(dir, name string) (value, present bool, err error) {
	b, err := os.ReadFile(filepath.Join(dir, name+"-"+globalVariableGUID))
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("read EFI variable %s: %w", name, err)
	}
	if len(b) < 5 {
		return false, true, fmt.Errorf("read EFI variable %s: %d bytes", name, len(b))
	}
	return b[4] == 1, true, nil
}

// LUKSDeviceFromCrypttab returns the source device of the "root" volume in
// a crypttab (as /dev/disk/by-uuid/... for a UUID= source), or "" if
// there is none.
func LUKSDeviceFromCrypttab(path, name string) (string, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") || fields[0] != name {
			continue
		}
		src := fields[1]
		if u, ok := strings.CutPrefix(src, "UUID="); ok {
			return "/dev/disk/by-uuid/" + u, nil
		}
		return src, nil
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return "", nil
}
