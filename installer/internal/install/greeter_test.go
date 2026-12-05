package install

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/matjam/osmium/installer/internal/plan"
)

func greeterTarget(t *testing.T, passwd string) (*Installer, string) {
	t.Helper()
	target := t.TempDir()
	if err := os.MkdirAll(filepath.Join(target, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "etc/passwd"), []byte(passwd), 0o644); err != nil {
		t.Fatal(err)
	}
	in := New(&fakeRunner{target: target}, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), target, t.TempDir())
	return in, target
}

func TestWriteGreeterMemory(t *testing.T) {
	uid, gid := os.Getuid(), os.Getgid()
	in, target := greeterTarget(t, fmt.Sprintf("root:x:0:0::/root:/bin/bash\ngreeter:x:%d:%d::/var/cache/dms-greeter:/usr/bin/nologin\n", uid, gid))
	// pacstrap's tmpfiles run may already have made the cache directory
	// and a memory without a user.
	cache := filepath.Join(target, plan.GreeterCacheDir)
	if err := os.MkdirAll(cache, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := in.writeGreeterMemory("alice"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(target, plan.GreeterMemoryFile)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, plan.GreeterMemory("alice")) {
		t.Errorf("memory.json = %s", b)
	}
	check := func(path string, mode os.FileMode) {
		t.Helper()
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != mode {
			t.Errorf("%s mode = %o, want %o", path, st.Mode().Perm(), mode)
		}
		sys := st.Sys().(*syscall.Stat_t)
		if int(sys.Uid) != uid || int(sys.Gid) != gid {
			t.Errorf("%s owned by %d:%d, want the greeter's %d:%d", path, sys.Uid, sys.Gid, uid, gid)
		}
	}
	check(p, plan.GreeterMemoryMode)
	check(filepath.Join(target, plan.GreeterStateDir), plan.GreeterDirMode)
	check(filepath.Join(target, plan.GreeterCacheDir, ".local"), plan.GreeterDirMode)

	// Again: replaced, not appended to.
	if err := in.writeGreeterMemory("bob"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !bytes.Equal(b, plan.GreeterMemory("bob")) {
		t.Errorf("memory.json after a second write = %s", b)
	}
	if _, err := os.Stat(p + ".osmium-new"); !os.IsNotExist(err) {
		t.Error("temporary file left behind")
	}
}

func TestWriteGreeterMemoryWithoutGreeter(t *testing.T) {
	in, target := greeterTarget(t, "root:x:0:0::/root:/bin/bash\n")
	if err := in.writeGreeterMemory("alice"); !errors.Is(err, errNoGreeter) {
		t.Fatalf("err = %v, want errNoGreeter", err)
	}
	if _, err := os.Stat(filepath.Join(target, plan.GreeterCacheDir)); !os.IsNotExist(err) {
		t.Error("wrote greeter state on a system without a greeter")
	}
}
