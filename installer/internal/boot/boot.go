package boot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/matjam/osmium/installer/internal/plan"
)

// Runner executes external commands.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) error
	Output(ctx context.Context, name string, args ...string) ([]byte, error)
}

// Paths of the state osmium-boot keeps, relative to the root.
const (
	// ResealMarker holds the LUKS device whose TPM2 slot is provisional
	// (bound to no PCRs) and must be resealed to PCR 7 once the firmware
	// boots with Secure Boot on.
	ResealMarker = "var/lib/osmium/tpm-reseal-pending"
	// motdWarning is shown at login while the reseal is pending.
	motdWarning = "run/motd.d/50-osmium-secureboot"
	lockFile    = "run/osmium-boot.lock"
)

var (
	// ErrNoSecureBoot means the firmware has no Secure Boot support.
	ErrNoSecureBoot = errors.New("this firmware does not support Secure Boot")
	// ErrNotSetupMode means keys cannot be enrolled until the firmware is
	// put in Setup Mode.
	ErrNotSetupMode = errors.New("the firmware is not in Setup Mode")
	// ErrNoBootConfig means there is no limine.conf yet: the package is
	// being installed before the installer has set up the boot loader.
	ErrNoBootConfig = errors.New("no limine.conf on the ESP yet")
)

// CrypttabPath is where the root LUKS volume is listed (with
// x-initrd.attach, so mkinitcpio copies the line into the initramfs).
const CrypttabPath = "etc/crypttab"

// Tool operates on a system whose file system root is Root (normally "/")
// with the ESP mounted at Root/boot.
type Tool struct {
	Root      string
	EFIVars   string
	run       Runner
	log       *slog.Logger
	out       io.Writer
	hashFile  func(string) (string, error)
	sbctlKeys func(context.Context) (bool, error)
	freeSpace func(string) (int64, error)
}

// New returns a Tool for the running system.
func New(run Runner, log *slog.Logger, out io.Writer) *Tool {
	t := &Tool{Root: "/", EFIVars: EFIVarsDir, run: run, log: log, out: out, hashFile: HashFile, freeSpace: statfsFree}
	t.sbctlKeys = t.sbctlInstalled
	return t
}

func (t *Tool) path(rel string) string { return filepath.Join(t.Root, rel) }

func (t *Tool) esp(rel string) string { return filepath.Join(t.Root, "boot", rel) }

func (t *Tool) say(format string, args ...any) {
	fmt.Fprintf(t.out, format+"\n", args...)
}

// lock serialises osmium-boot runs: the pacman hook, the mkinitcpio post
// hook and the limine.conf path unit can all fire in one transaction.
func (t *Tool) lock() (unlock func(), err error) {
	p := t.path(lockFile)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, fmt.Errorf("create lock directory: %w", err)
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", p, err)
	}
	return func() { f.Close() }, nil
}

// Update brings the boot chain in line with the files on the ESP: it
// regenerates the snapshot entries (see snapshots.go), rehashes every path
// in limine.conf, installs a fresh copy of Limine at each location with
// the config's hash enrolled, and signs the copies when sbctl keys exist.
// It is idempotent; limine.conf is rewritten only when it changed.
func (t *Tool) Update(ctx context.Context) error {
	unlock, err := t.lock()
	if err != nil {
		return err
	}
	defer unlock()

	confPath := t.esp(plan.LimineConfName)
	old, err := os.ReadFile(confPath)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNoBootConfig
	}
	if err != nil {
		return fmt.Errorf("read limine.conf: %w", err)
	}
	conf := string(old)

	// A failure here costs the snapshot entries, never the main entry:
	// the old block stays and nothing is pruned.
	var keep map[string]bool
	if cfg, err := LoadBootConfig(t.Root); err != nil {
		t.log.WarnContext(ctx, "snapshot entries left as they were", "err", err)
	} else if entries, k, err := t.syncSnapshots(cfg); err != nil {
		t.log.WarnContext(ctx, "snapshot entries left as they were", "err", err)
	} else if main, ok := MainCmdline(conf); !ok && len(entries) > 0 {
		t.log.WarnContext(ctx, "no main entry with a cmdline in limine.conf; snapshot entries left as they were")
	} else {
		conf, keep = ReplaceSnapshotBlock(conf, SnapshotBlock(entries, main)), k
	}

	conf, err = Rehash(conf, func(rel string) (string, error) { return t.hashFile(t.esp(rel)) })
	if err != nil {
		return fmt.Errorf("hash boot files in %s: %w", confPath, err)
	}
	if conf != string(old) {
		if err := writeAtomic(confPath, []byte(conf)); err != nil {
			return err
		}
		t.say("osmium-boot: updated %s", confPath)
	}
	confHash := HashBytes([]byte(conf))

	sign, err := t.sbctlKeys(ctx)
	if err != nil {
		return err
	}
	src, err := os.ReadFile(t.path(plan.LimineEFISource))
	if err != nil {
		return fmt.Errorf("read Limine EFI binary: %w", err)
	}
	for _, rel := range plan.LimineEFIPaths {
		dst := t.esp(rel)
		tmp := dst + ".new"
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Dir(dst), err)
		}
		if err := os.WriteFile(tmp, src, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", tmp, err)
		}
		if err := t.run.Run(ctx, "limine", "enroll-config", "--quiet", tmp, confHash); err != nil {
			os.Remove(tmp)
			return fmt.Errorf("enroll config hash into %s: %w", rel, err)
		}
		if sign {
			if err := t.run.Run(ctx, "sbctl", "sign", tmp); err != nil {
				os.Remove(tmp)
				return fmt.Errorf("sign %s: %w", rel, err)
			}
		}
		if err := os.Rename(tmp, dst); err != nil {
			return fmt.Errorf("install %s: %w", dst, err)
		}
	}
	syscall.Sync()
	if keep != nil {
		// limine.conf and the enrolled hash no longer name these files.
		if err := t.prunePool(keep); err != nil {
			t.log.WarnContext(ctx, "cannot delete unused snapshot boot files", "err", err)
		}
	}
	if n := countEntries(conf); n > 0 {
		t.say("osmium-boot: %d snapshot boot entries", n)
	}
	if sign {
		t.say("osmium-boot: Limine installed with the config hash enrolled and signed for Secure Boot")
	} else {
		t.say("osmium-boot: Limine installed with the config hash enrolled (no Secure Boot keys, not signed)")
	}
	return nil
}

// sbctlKeyFiles are where sbctl keeps its db signing key: its current
// default and the location older versions used. Checking the files, not
// "sbctl status", keeps this working on firmware without Secure Boot
// variables, where "sbctl status" fails.
var sbctlKeyFiles = []string{
	"var/lib/sbctl/keys/db/db.key",
	"usr/share/secureboot/keys/db/db.key",
}

// sbctlInstalled reports whether sbctl has created its keys.
func (t *Tool) sbctlInstalled(context.Context) (bool, error) {
	for _, f := range sbctlKeyFiles {
		_, err := os.Stat(t.path(f))
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("look for sbctl keys: %w", err)
		}
	}
	return false, nil
}

// Setup creates the machine's Secure Boot keys (once) and installs the
// hashed, enrolled and signed boot chain.
func (t *Tool) Setup(ctx context.Context) error {
	have, err := t.sbctlKeys(ctx)
	if err != nil {
		return err
	}
	if !have {
		if err := t.run.Run(ctx, "sbctl", "create-keys"); err != nil {
			return fmt.Errorf("create Secure Boot keys: %w", err)
		}
	}
	return t.Update(ctx)
}

// EnrollKeys enrols the machine's keys, plus Microsoft's so option ROMs
// such as GPU firmware still load, into firmware in Setup Mode. Secure
// Boot takes effect from the next boot, which changes PCR 7. With
// reseal set and a TPM2-unlocked root, the TPM2 slot is replaced by one
// bound to no PCRs so that next boot still unlocks, and the reseal marker
// is written so osmium-tpm-reseal.service binds it to PCR 7 again once
// Secure Boot is on. It reports whether a reseal is pending.
func (t *Tool) EnrollKeys(ctx context.Context, reseal bool) (bool, error) {
	fw, err := ReadFirmware(t.EFIVars)
	if err != nil {
		return false, err
	}
	if !fw.UEFI || !fw.SecureBootCapable {
		return false, ErrNoSecureBoot
	}
	if !fw.SetupMode {
		return false, ErrNotSetupMode
	}
	// The TPM2 slot is made provisional before the firmware changes, so a
	// failure here leaves the machine exactly as it was.
	var dev string
	if reseal {
		if dev, err = t.tpmRootDevice(ctx); err != nil {
			return false, err
		}
	}
	if dev != "" {
		if err := t.sealTPM(ctx, dev, ""); err != nil {
			return false, err
		}
		if err := t.WriteResealMarker(dev); err != nil {
			return false, err
		}
	}
	if err := t.run.Run(ctx, "sbctl", "enroll-keys", "--microsoft"); err != nil {
		err = fmt.Errorf("enroll Secure Boot keys: %w", err)
		if dev != "" {
			// Nothing changed in firmware: bind the slot to this boot's
			// PCR 7 again.
			if rerr := t.sealTPM(ctx, dev, "7"); rerr != nil {
				return false, errors.Join(err, rerr)
			}
			_ = os.Remove(t.path(ResealMarker))
		}
		return false, err
	}
	t.say("osmium-boot: Secure Boot keys enrolled (with Microsoft's); Secure Boot is on from the next boot")
	if dev != "" {
		t.say("osmium-boot: the disk key is sealed to the TPM without PCRs until the first boot with Secure Boot on reseals it to PCR 7")
	}
	return dev != "", nil
}

// tpmRootDevice returns the root LUKS device if it has a TPM2 slot, or "".
func (t *Tool) tpmRootDevice(ctx context.Context) (string, error) {
	dev, err := LUKSDeviceFromCrypttab(t.path(CrypttabPath), plan.MapperName)
	if err != nil || dev == "" {
		return "", err
	}
	slots, err := t.run.Output(ctx, "systemd-cryptenroll", dev)
	if err != nil {
		return "", fmt.Errorf("list key slots of %s: %w", dev, err)
	}
	if !HasTPM2Slot(slots) {
		return "", nil
	}
	return dev, nil
}

// sealTPM replaces dev's TPM2 slot with one bound to pcrs ("" for none),
// unlocking with the current TPM2 slot. The recovery slot is untouched.
func (t *Tool) sealTPM(ctx context.Context, dev, pcrs string) error {
	if err := t.run.Run(ctx, "systemd-cryptenroll", "--unlock-tpm2-device=auto",
		"--wipe-slot=tpm2", "--tpm2-device=auto", "--tpm2-pcrs="+pcrs, dev); err != nil {
		return fmt.Errorf("seal TPM2 slot on %s to PCRs %q: %w", dev, pcrs, err)
	}
	return nil
}

// HasTPM2Slot reports whether systemd-cryptenroll's slot listing shows a
// TPM2 slot.
func HasTPM2Slot(listing []byte) bool {
	for _, line := range strings.Split(string(listing), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == "tpm2" {
			return true
		}
	}
	return false
}

// WriteResealMarker records that dev's TPM2 slot is provisional.
func (t *Tool) WriteResealMarker(dev string) error {
	p := t.path(ResealMarker)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, []byte(dev+"\n"), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", p, err)
	}
	return nil
}

// ResealTPM runs at boot while a reseal is pending. Once the firmware
// has booted with Secure Boot on, PCR 7 has the value it will keep, so the
// provisional TPM2 slot is replaced by one sealed to PCR 7 and the marker
// removed. While Secure Boot is still off it leaves everything as it is and
// puts a warning in the login message.
func (t *Tool) ResealTPM(ctx context.Context) error {
	b, err := os.ReadFile(t.path(ResealMarker))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read reseal marker: %w", err)
	}
	dev := string(bytes.TrimSpace(b))
	if dev == "" {
		return fmt.Errorf("reseal marker %s is empty", t.path(ResealMarker))
	}
	fw, err := ReadFirmware(t.EFIVars)
	if err != nil {
		return err
	}
	if !fw.SecureBoot {
		t.log.WarnContext(ctx, "Secure Boot keys are enrolled but Secure Boot is off; the disk key stays sealed without PCRs", "device", dev)
		msg := "Osmium: Secure Boot keys are enrolled, but Secure Boot is off.\n" +
			"Turn Secure Boot on in the firmware settings. Until then the disk key is\n" +
			"not bound to the boot chain (it is resealed to it automatically once\n" +
			"Secure Boot is on).\n"
		p := t.path(motdWarning)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
			_ = os.WriteFile(p, []byte(msg), 0o644)
		}
		return nil
	}
	if err := t.sealTPM(ctx, dev, "7"); err != nil {
		return err
	}
	if err := os.Remove(t.path(ResealMarker)); err != nil {
		return fmt.Errorf("remove reseal marker: %w", err)
	}
	_ = os.Remove(t.path(motdWarning))
	t.log.InfoContext(ctx, "disk key resealed to PCR 7 under Secure Boot", "device", dev)
	t.say("osmium-boot: the disk key is now sealed to the TPM with Secure Boot on (PCR 7)")
	return nil
}

// writeAtomic replaces path's contents through a temporary file and a
// rename, so a crash never leaves a half-written limine.conf.
func writeAtomic(path string, data []byte) error {
	tmp := path + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
