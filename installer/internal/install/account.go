package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/matjam/osmium/installer/internal/plan"
)

// AccountResult says what happened to the user's account.
type AccountResult struct {
	// UserName is the account that was created. Empty when none was
	// asked for, or when creating it failed.
	UserName string
	// Error says why creating it failed; the first boot then asks for
	// the account instead. It never contains the password.
	Error string
}

// Live-system paths the account step uses; fields of Installer so tests
// can point them elsewhere.
const (
	liveHome = "/home"
	liveSkel = "/etc/skel"
)

var (
	errNameTaken   = errors.New("the name is already used by the installed system")
	errLiveHome    = errors.New("the live system's /home is not empty")
	errLiveRecord  = errors.New("the live system already has a homed record of that name")
	errHomedRecord = errors.New("homed did not write the user's record")
)

// createAccount creates the user's homed home on the target, using the
// live system's homed. A failure is logged and reported, never fatal: the
// first boot's homed-firstboot then asks for the account.
func (in *Installer) createAccount(ctx context.Context, a plan.Account) AccountResult {
	in.step(ctx, "Creating the account "+a.UserName)
	if err := in.makeHome(ctx, a); err != nil {
		in.log.WarnContext(ctx, "could not create the account during the install; the first boot will ask for it",
			"user", a.UserName, "err", err)
		return AccountResult{Error: err.Error()}
	}
	in.log.InfoContext(ctx, "account created", "user", a.UserName)
	in.seedGreeter(ctx, a.UserName)
	return AccountResult{UserName: a.UserName}
}

// makeHome does the work of createAccount:
//
//  1. bind-mount the target's /home over the live /home (and the
//     target's /etc/skel over the live one, so the home starts with the
//     installed system's skeleton);
//  2. homectl create, with the password in homectl's environment;
//  3. deactivate the home, and copy its signed record and homed's signing
//     key pair into the target's /var/lib/systemd/home;
//  4. undo the bind mounts and forget the user on the live system.
//
// On failure it removes what it made, so the first boot starts clean.
func (in *Installer) makeHome(ctx context.Context, a plan.Account) (err error) {
	user := a.UserName
	if err := in.checkAccountName(user); err != nil {
		return err
	}
	if entries, err := os.ReadDir(in.LiveHome); err != nil {
		return fmt.Errorf("read %s: %w", in.LiveHome, err)
	} else if len(entries) > 0 {
		return errLiveHome
	}
	liveRecord := filepath.Join(in.LiveRecordDir, plan.IdentityFile(user))
	if _, err := os.Stat(liveRecord); err == nil {
		return fmt.Errorf("%w: %s", errLiveRecord, user)
	}
	if err := in.run.Run(ctx, "systemctl", "start", "systemd-homed.service"); err != nil {
		return fmt.Errorf("start systemd-homed: %w", err)
	}

	// Undone in reverse order, on success and failure alike.
	var undo []func()
	defer func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}()

	targetHome := filepath.Join(in.target, "home")
	if err := in.run.Run(ctx, "mount", "--bind", targetHome, in.LiveHome); err != nil {
		return fmt.Errorf("bind-mount the new system's /home: %w", err)
	}
	undo = append(undo, func() {
		in.unmountLive(ctx, in.LiveHome)
		if err != nil {
			// Whatever homed left behind on the new disk.
			_ = os.Remove(filepath.Join(in.target, plan.HomeImagePath(user)))
		}
	})
	targetSkel := filepath.Join(in.target, "etc/skel")
	if isDir(targetSkel) && isDir(in.LiveSkel) {
		if err := in.run.Run(ctx, "mount", "--bind", targetSkel, in.LiveSkel); err != nil {
			return fmt.Errorf("bind-mount the new system's /etc/skel: %w", err)
		}
		undo = append(undo, func() { in.unmountLive(ctx, in.LiveSkel) })
	}

	if err := in.run.RunSecretEnv(ctx, plan.HomedNewPasswordEnv, a.Password, "homectl", plan.HomectlCreateArgs(a)...); err != nil {
		return fmt.Errorf("homectl create: %w", err)
	}
	undo = append(undo, func() {
		if err != nil {
			// Removes the image and the live record (/home is still the
			// new system's here).
			_ = in.run.Run(ctx, "homectl", "remove", user)
		}
	})
	// homectl create leaves the home inactive; make sure of it before
	// its record is copied. Only this home can be active on the live
	// system (its /home was empty), and deactivate-all does not fail
	// when nothing is active.
	if err := in.run.Run(ctx, "homectl", "deactivate-all"); err != nil {
		return fmt.Errorf("deactivate the new home: %w", err)
	}
	if err := in.copyHomedFiles(user); err != nil {
		return err
	}
	// On success the live system forgets the user once /home is the
	// live one again (first in the list, so it runs after the unmounts).
	undo = append([]func(){func() {
		if err == nil {
			if uerr := in.run.Run(ctx, "homectl", "unregister", user); uerr != nil {
				in.log.WarnContext(ctx, "could not unregister the user on the live system", "user", user, "err", uerr)
			}
		}
	}}, undo...)
	return nil
}

// checkAccountName refuses a name the installed system already uses for
// a user or group (homed would make a clashing group).
func (in *Installer) checkAccountName(user string) error {
	var files []string
	for _, f := range []string{"etc/passwd", "etc/group"} {
		b, err := os.ReadFile(filepath.Join(in.target, f))
		if err != nil {
			return fmt.Errorf("read the new system's %s: %w", f, err)
		}
		files = append(files, string(b))
	}
	if plan.NameTaken(user, files...) {
		return fmt.Errorf("%w: %s", errNameTaken, user)
	}
	return nil
}

// copyHomedFiles copies the user's record and homed's key pair from the
// live system into the target, with homed's modes. On failure it removes
// what it wrote.
func (in *Installer) copyHomedFiles(user string) (err error) {
	dst := filepath.Join(in.target, plan.HomedRecordDir)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}
	var written []string
	defer func() {
		if err != nil {
			for _, p := range written {
				_ = os.Remove(p)
			}
		}
	}()
	for _, f := range plan.HomedFiles(user) {
		b, err := os.ReadFile(filepath.Join(in.LiveRecordDir, f.Name))
		if err != nil {
			return fmt.Errorf("%w: %w", errHomedRecord, err)
		}
		if f.Name == plan.IdentityFile(user) {
			if b, err = plan.IdentityForTarget(b, user); err != nil {
				return err
			}
		}
		p := filepath.Join(dst, f.Name)
		_ = os.Remove(p) // the key files are read-only
		if err := os.WriteFile(p, b, os.FileMode(f.Mode)); err != nil {
			return fmt.Errorf("write %s: %w", p, err)
		}
		written = append(written, p)
		if err := os.Chmod(p, os.FileMode(f.Mode)); err != nil {
			return fmt.Errorf("chmod %s: %w", p, err)
		}
	}
	return nil
}

// unmountLive undoes a bind mount over a live-system directory. If the
// mount is busy it is detached lazily: leaving the new system's /home
// mounted on the live /home would keep its file system busy.
func (in *Installer) unmountLive(ctx context.Context, dir string) {
	if err := in.run.Run(ctx, "umount", dir); err != nil {
		in.log.WarnContext(ctx, "unmount failed, detaching lazily", "dir", dir, "err", err)
		_ = in.run.Run(ctx, "umount", "--lazy", dir)
	}
}

// AccountSummary tells the user how they will log in.
func AccountSummary(r AccountResult) string {
	switch {
	case r.UserName != "":
		return "Log in as " + r.UserName + " with the password you chose. Your home\n" +
			"directory is encrypted with it."
	case r.Error != "":
		return "Creating your account failed (" + r.Error + ").\n" +
			"At first boot you will be asked to create it instead; your home\n" +
			"directory is encrypted with the password you give then."
	default:
		return "At first boot you will be asked to create your user; your home\n" +
			"directory is encrypted with that password."
	}
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
