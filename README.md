# Osmium

A personal, opinionated Arch Linux desktop: an installer ISO plus a pacman repository of configuration packages. Arch is the only upstream.

Status: being built. The design lives in the Gandalf vault (project:osmium).

## Layout

- `installer/` — `osmium-install`, the Go installer (Bubble Tea TUI, or unattended with `--answers file.json`).
- `iso/` — the archiso profile for the installer ISO (UEFI only). It boots straight into the installer on tty1.
- `tools/` — build and test scripts. Build outputs go to `work/` and `out/` (both gitignored).

## Building the ISO

Needs `archiso`, `go` and sudo (mkarchiso runs as root):

    tools/build-iso

The ISO lands in `out/osmium-YYYY.MM.DD-x86_64.iso`. Packages are cached in `work/pkgcache`.

## Testing in a VM

Needs `qemu-system-x86`, `edk2-ovmf`, `swtpm`, `openssl` and `python3`:

    tools/vm-test              # TPM2 path: encrypted root
    tools/vm-test --no-tpm     # no TPM: plain root
    tools/vm-test --prompt-user  # answer homed-firstboot's prompts on the console instead of a credential
    tools/vm-test --skip-build # reuse the newest ISO in out/
    OSMIUM_TEST_INSTALLER=1 tools/vm-test --skip-build  # run a fresh installer build, not the ISO's

The test is headless. It boots the ISO with the answers file passed as a
systemd credential, installs unattended to a 24 GiB virtual disk, then boots
the installed disk with a `home.create.osmtest` credential so
systemd-homed-firstboot creates the user, logs in on the serial console and
checks the home is a LUKS homed home, root's LUKS slots (TPM2 + recovery key),
the subvolumes and that no unit failed. Logs and the recovery key are in
`work/vm/<tpm|notpm>/`.

## Installer answers file

    {
      "disk": "/dev/nvme0n1",
      "hostname": "box",
      "timezone": "Europe/London",
      "keymap": "us",
      "confirm_erase": "/dev/nvme0n1",
      "recovery_key_file": "/run/recovery-key",
      "kernel_cmdline_extra": ""
    }

`confirm_erase` must repeat `disk`. The installer refuses to run anywhere but
the live ISO unless given `--i-know-what-im-doing`, and then only against a
loop device. It refuses any disk with mounted or open partitions.
`--dry-run --answers file.json` validates the file and prints the plan.
