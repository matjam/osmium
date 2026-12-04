package sysexec

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/matjam/osmium/installer/internal/secret"
)

func TestRunSecretEnv(t *testing.T) {
	const pw = "s3cret-Value"
	var logBuf, outBuf bytes.Buffer
	r := New(slog.New(slog.NewTextHandler(&logBuf, nil)), &outBuf)
	ctx := context.Background()

	// The child sees the variable; the log sees only the command line.
	t.Setenv("OSMIUM_TEST_WANT", pw)
	if err := r.RunSecretEnv(ctx, "OSMIUM_TEST_PW", secret.Secret(pw), "sh", "-c", `test "$OSMIUM_TEST_PW" = "$OSMIUM_TEST_WANT" && echo seen`); err != nil {
		t.Fatalf("RunSecretEnv: %v", err)
	}
	if !strings.Contains(outBuf.String(), "seen") {
		t.Errorf("child did not get the variable: %q", outBuf.String())
	}
	// A failing command's error carries its stderr, not the environment.
	err := r.RunSecretEnv(ctx, "OSMIUM_TEST_PW", secret.Secret(pw), "sh", "-c", `echo no >&2; exit 3`)
	if err == nil {
		t.Fatal("failing command reported success")
	}
	for _, s := range []string{logBuf.String(), outBuf.String(), err.Error()} {
		if strings.Contains(s, pw) || strings.Contains(s, "OSMIUM_TEST_PW=") {
			t.Errorf("secret leaked: %q", s)
		}
	}
	// Other commands do not inherit it.
	outBuf.Reset()
	if err := r.Run(ctx, "sh", "-c", `echo "[${OSMIUM_TEST_PW-unset}]"`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(outBuf.String(), "[unset]") {
		t.Errorf("variable leaked into a later command: %q", outBuf.String())
	}
}
