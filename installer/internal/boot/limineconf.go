// Package boot keeps an installed Osmium system's Secure Boot chain
// consistent: limine.conf carries a BLAKE2B hash of every file Limine
// loads, the config's own hash is enrolled into each Limine EFI binary,
// and the binaries are signed with the machine's sbctl keys. It also
// enrols those keys into firmware and reseals the root disk's TPM2 key
// slot once the firmware measures Secure Boot as on.
//
// The installer and the osmium-boot command (run by pacman and mkinitcpio
// hooks on the installed system) share this code.
package boot

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/crypto/blake2b"
)

// hashedKeys are the limine.conf options whose value is a file Limine
// loads and can check against a #hash suffix.
var hashedKeys = map[string]bool{
	"path":        true,
	"kernel_path": true,
	"module_path": true,
	"dtb_path":    true,
	"image_path":  true,
	"wallpaper":   true,
	"term_font":   true,
}

// ErrUnsupportedPath is returned for a hashed option whose resource is not
// a plain boot():/ path, which is the only kind osmium-boot can resolve to
// a file on the ESP.
var ErrUnsupportedPath = errors.New("only boot():/ paths can be hashed")

// HashFunc returns the BLAKE2B-512 hex digest of the file at path, which is
// relative to the ESP root (no leading slash).
type HashFunc func(path string) (string, error)

// Rehash returns conf with every file path given a #hash suffix that
// matches the file's current contents, replacing any stale hash. Lines that
// are not file options, and comments, are left as they are.
func Rehash(conf string, hash HashFunc) (string, error) {
	lines := strings.SplitAfter(conf, "\n")
	for i, line := range lines {
		body, nl := strings.CutSuffix(line, "\n")
		trimmed := strings.TrimLeft(body, " \t")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, value, ok := strings.Cut(trimmed, ":")
		if !ok || !hashedKeys[strings.ToLower(strings.TrimSpace(key))] {
			continue
		}
		indent := body[:len(body)-len(trimmed)]
		res, err := rehashResource(strings.TrimSpace(value), hash)
		if err != nil {
			return "", fmt.Errorf("line %d (%s): %w", i+1, strings.TrimSpace(key), err)
		}
		lines[i] = indent + strings.TrimSpace(key) + ": " + res
		if nl {
			lines[i] += "\n"
		}
	}
	return strings.Join(lines, ""), nil
}

// rehashResource rewrites one resource string such as
// "$boot():/initramfs-linux.img#abc...".
func rehashResource(res string, hash HashFunc) (string, error) {
	compressed := strings.HasPrefix(res, "$")
	rest := strings.TrimPrefix(res, "$")
	pathPart, ok := strings.CutPrefix(rest, "boot():/")
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedPath, res)
	}
	pathPart, _, _ = strings.Cut(pathPart, "#")
	if pathPart == "" || strings.Contains(pathPart, "${") {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedPath, res)
	}
	sum, err := hash(pathPart)
	if err != nil {
		return "", err
	}
	out := "boot():/" + pathPart + "#" + sum
	if compressed {
		out = "$" + out
	}
	return out, nil
}

// HashBytes returns the BLAKE2B-512 hex digest Limine uses.
func HashBytes(b []byte) string {
	sum := blake2b.Sum512(b)
	return hex.EncodeToString(sum[:])
}

// HashFile returns the BLAKE2B-512 hex digest of a file.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	defer f.Close()
	h, err := blake2b.New512(nil)
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
