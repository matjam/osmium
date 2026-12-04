package install

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/matjam/osmium/installer/internal/plan"
)

// A systemd-cryptenroll recovery key: 8 groups of 8 "modhex" characters.
var recoveryKeyRE = regexp.MustCompile(`[cbdefghijklnrtuv]{8}(?:-[cbdefghijklnrtuv]{8}){7}`)

var errNoRecoveryKey = errors.New("no recovery key in systemd-cryptenroll output")

// ExtractRecoveryKey finds the recovery key in systemd-cryptenroll output.
func ExtractRecoveryKey(out []byte) (string, error) {
	k := recoveryKeyRE.Find(out)
	if k == nil {
		return "", errNoRecoveryKey
	}
	return string(k), nil
}

// setupLUKS formats the root partition as LUKS2 and leaves it open at
// /dev/mapper/root. The volume ends up with exactly two key slots: the
// TPM2 (sealed to PCR 7) and a recovery key. Formatting needs some key, so
// a random key file on tmpfs is used and then removed; no passphrase the
// user would type at boot ever exists.
func (in *Installer) setupLUKS(ctx context.Context, p plan.Plan) (string, error) {
	in.step(ctx, "Encrypting the root partition")
	keyFile, err := writeRandomKey(in.keyDir)
	if err != nil {
		return "", err
	}
	defer os.Remove(keyFile)

	dev := p.RootPartition()
	if err := in.run.Run(ctx, "cryptsetup", "luksFormat", "--type", "luks2", "--batch-mode",
		"--label", "osmium-root", "--key-file", keyFile, dev); err != nil {
		return "", fmt.Errorf("format LUKS on %s: %w", dev, err)
	}
	if err := in.run.Run(ctx, "cryptsetup", "open", "--key-file", keyFile, dev, plan.MapperName); err != nil {
		return "", fmt.Errorf("open LUKS on %s: %w", dev, err)
	}

	in.step(ctx, "Generating the recovery key")
	out, err := in.run.Output(ctx, "systemd-cryptenroll", "--unlock-key-file="+keyFile, "--recovery-key", dev)
	if err != nil {
		return "", fmt.Errorf("enroll recovery key: %w", err)
	}
	key, err := ExtractRecoveryKey(out)
	if err != nil {
		return "", err
	}

	in.step(ctx, "Sealing the disk key to the TPM")
	if err := in.run.Run(ctx, "systemd-cryptenroll", "--unlock-key-file="+keyFile,
		"--tpm2-device=auto", "--tpm2-pcrs=7", dev); err != nil {
		return "", fmt.Errorf("enroll TPM2: %w", err)
	}
	if err := in.run.Run(ctx, "cryptsetup", "luksRemoveKey", "--batch-mode", dev, keyFile); err != nil {
		return "", fmt.Errorf("remove temporary key: %w", err)
	}
	return key, nil
}

func writeRandomKey(dir string) (string, error) {
	f, err := os.CreateTemp(dir, "osmium-key-*")
	if err != nil {
		return "", fmt.Errorf("create key file: %w", err)
	}
	name := f.Name()
	key := make([]byte, 64)
	rand.Read(key)
	_, werr := f.Write(key)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(name)
		return "", fmt.Errorf("write key file: %w", err)
	}
	return name, nil
}

// HasTPM2 reports whether a TPM 2.0 is available, from sysfs.
func HasTPM2(sysClassTPM string) bool {
	entries, err := os.ReadDir(sysClassTPM)
	if err != nil {
		return false
	}
	for _, e := range entries {
		v, err := os.ReadFile(sysClassTPM + "/" + e.Name() + "/tpm_version_major")
		if err == nil && len(v) > 0 && v[0] == '2' {
			return true
		}
	}
	return false
}
