package install

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/matjam/osmium/installer/internal/plan"
)

var errNoGreeter = errors.New("the new system has no greeter user")

// seedGreeter makes the login screen remember user, so the first boot asks
// for that account's password instead of showing the greeter's user
// picker. A failure only costs that convenience: it is logged, never
// fatal.
func (in *Installer) seedGreeter(ctx context.Context, user string) {
	err := in.writeGreeterMemory(user)
	switch {
	case errors.Is(err, errNoGreeter):
		in.log.InfoContext(ctx, "no greeter on the new system; nothing to remember")
	case err != nil:
		in.log.WarnContext(ctx, "could not make the login screen remember the user", "user", user, "err", err)
	default:
		in.log.InfoContext(ctx, "login screen remembers the user", "user", user)
	}
}

// writeGreeterMemory writes plan.GreeterMemory(user) into the target,
// owned by the greeter user with the modes osmium-desktop's tmpfiles.d
// uses, creating the greeter's state directories it finds missing.
func (in *Installer) writeGreeterMemory(user string) error {
	uid, gid, err := passwdIDs(filepath.Join(in.target, "etc/passwd"), plan.GreeterUser)
	if err != nil {
		return err
	}
	for _, d := range []string{plan.GreeterCacheDir, plan.GreeterCacheDir + "/.local", plan.GreeterStateDir} {
		p := filepath.Join(in.target, d)
		if isDir(p) {
			continue
		}
		if err := os.Mkdir(p, plan.GreeterDirMode); err != nil {
			return fmt.Errorf("create %s: %w", p, err)
		}
		if err := chownMode(p, uid, gid, plan.GreeterDirMode); err != nil {
			return err
		}
	}
	p := filepath.Join(in.target, plan.GreeterMemoryFile)
	tmp := p + ".osmium-new"
	if err := os.WriteFile(tmp, plan.GreeterMemory(user), plan.GreeterMemoryMode); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := chownMode(tmp, uid, gid, plan.GreeterMemoryMode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace %s: %w", p, err)
	}
	return nil
}

func chownMode(p string, uid, gid int, mode os.FileMode) error {
	if err := os.Chown(p, uid, gid); err != nil {
		return fmt.Errorf("chown %s: %w", p, err)
	}
	if err := os.Chmod(p, mode); err != nil {
		return fmt.Errorf("chmod %s: %w", p, err)
	}
	return nil
}

// passwdIDs finds name's UID and primary GID in a passwd(5) file.
func passwdIDs(passwd, name string) (uid, gid int, err error) {
	f, err := os.Open(passwd)
	if err != nil {
		return 0, 0, fmt.Errorf("read %s: %w", passwd, err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Split(sc.Text(), ":")
		if len(fields) < 4 || fields[0] != name {
			continue
		}
		uid, uerr := strconv.Atoi(fields[2])
		gid, gerr := strconv.Atoi(fields[3])
		if uerr != nil || gerr != nil {
			return 0, 0, fmt.Errorf("%s: bad entry for %s", passwd, name)
		}
		return uid, gid, nil
	}
	if err := sc.Err(); err != nil {
		return 0, 0, fmt.Errorf("read %s: %w", passwd, err)
	}
	return 0, 0, errNoGreeter
}
