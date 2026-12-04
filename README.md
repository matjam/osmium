# Osmium

A personal, opinionated Arch Linux desktop: an installer ISO plus a pacman repository of configuration packages. Arch is the only upstream.

Status: being built. The design lives in the Gandalf vault (project:osmium).

## Layout

- `installer/` — `osmium-install`, the Go installer (Bubble Tea TUI, or unattended with `--answers file.json`), and `osmium-boot`, which keeps the installed system's Secure Boot chain in step after updates.
- `iso/` — the archiso profile for the installer ISO (UEFI only). It boots straight into the installer on tty1.
- `tools/` — build and test scripts. Build outputs go to `work/` and `out/` (both gitignored).

## Building the ISO

Needs `archiso`, `go` and sudo (mkarchiso runs as root):

    tools/build-iso

The ISO lands in `out/osmium-YYYY.MM.DD-x86_64.iso`. Packages are cached in `work/pkgcache`.

## Testing in a VM

Needs `qemu-system-x86`, `edk2-ovmf`, `swtpm`, `openssl`, `python3` and `mtools`:

    tools/vm-test              # TPM2 path: encrypted root
    tools/vm-test --no-tpm     # no TPM: plain root
    tools/vm-test --secureboot # Secure Boot firmware in Setup Mode, plus TPM2
    tools/vm-test --secureboot-later  # same firmware; enrol later with osmium-secureboot-enroll
    tools/vm-test --prompt-user  # answer homed-firstboot's prompts on the console instead of a credential
    tools/vm-test --skip-build # reuse the newest ISO in out/
    OSMIUM_TEST_INSTALLER=1 tools/vm-test --skip-build  # run a fresh installer build, not the ISO's

The test is headless. It boots the ISO with the answers file passed as a
systemd credential, installs unattended to a 24 GiB virtual disk, then boots
the installed disk with a `home.create.osmtest` credential so
systemd-homed-firstboot creates the user, logs in on the serial console and
checks the home is a LUKS homed home, root's LUKS slots (TPM2 + recovery key),
the subvolumes, the Limine hashes and signatures, snapper, and that no unit
failed. On that first boot it reinstalls the kernel with pacman and checks
snap-pac snapshotted it and the hooks refreshed the boot chain; a second boot
then checks the updated system still boots without a password.

`--secureboot` uses OVMF's Secure Boot build with an empty variable store
(Setup Mode), so the installer enrols its keys. The checks add `sbctl status`
and `bootctl status` (Secure Boot enabled, user mode, Microsoft keys present)
and the TPM2 reseal. Then, on throwaway copies of the disk, firmware variables
and TPM state, it tampers with the initramfs, the kernel and limine.conf in
turn and checks Limine refuses each; a screenshot of each refusal is kept as
`work/vm/secureboot/tamper-*/screen.ppm`.

`--secureboot-later` installs on the same firmware with
`skip_secure_boot_enroll` set, runs `osmium-secureboot-enroll` on the first
boot, and checks the second boot comes up with Secure Boot on and reseals
the TPM2 slot, and a third boot unlocks with the resealed slot.

Logs and the recovery key are in `work/vm/<mode>/`.

## Secure Boot

Every install is signed. The installer creates the machine's own keys with
sbctl, writes BLAKE2B hashes of the kernel and initramfs into limine.conf,
enrols limine.conf's own hash into Limine (`limine enroll-config`) and signs
Limine at `\EFI\limine\BOOTX64.EFI` (the firmware boot entry) and at the
fallback `\EFI\BOOT\BOOTX64.EFI`. Both read `limine.conf` at the ESP root
(`/boot/limine.conf`). With Secure Boot on, Limine refuses any file whose
hash does not match and any config that is not the enrolled one.

`osmium-boot update` (in `/usr/local/bin`, built from
`installer/cmd/osmium-boot`) redoes all of that and is idempotent. It runs
from:

- `/etc/initcpio/post/osmium-boot`, after every initramfs build (kernel
  updates, microcode, `mkinitcpio -P`). sbctl's own post hook, which signs
  the kernel in place and would change its hash afterwards, is masked by
  `/etc/initcpio/post/sbctl -> /dev/null`; the kernel needs no signature
  because Limine, not the firmware, loads it and checks its hash.
- `/etc/pacman.d/hooks/zzz-osmium-boot.hook`, when the limine package (or a
  kernel) changes.
- `osmium-boot-update.path`, when `/boot/limine.conf` is edited.

If the firmware is in Setup Mode at install time, the installer enrols the
keys (with Microsoft's, `sbctl enroll-keys -m`, so option ROMs such as GPU
firmware still load) and Secure Boot is on from the first boot. Otherwise
the system boots signed with Secure Boot off; to turn it on later, put the
firmware in Setup Mode ("Reset to Setup Mode" / "Clear Secure Boot keys"),
boot Osmium and run `sudo osmium-secureboot-enroll`.

Enrolling keys changes what the firmware measures into PCR 7, and the new
value cannot be known until the firmware boots with Secure Boot on. So
whenever keys are enrolled (by the installer or by
`osmium-secureboot-enroll`), the root disk's TPM2 slot is first replaced by
one bound to no PCRs and `/var/lib/osmium/tpm-reseal-pending` is written.
On the next boot that has Secure Boot on, `osmium-tpm-reseal.service`
reseals the slot to PCR 7 and removes the marker. The recovery key slot is
never touched. Until that boot the disk key is not bound to the boot chain;
if the firmware leaves Secure Boot off after enrolment, the login message
says so and the reseal waits.

## Snapshots

snapper manages `/` (the `@` subvolume) with the `root` config, keeping
snapshots in the top-level `@snapshots` subvolume at `/.snapshots`.
snap-pac takes a pre and post snapshot around every pacman transaction;
the number cleanup keeps 20 (10 important). Timeline snapshots are off.
The installer takes a "Fresh install" snapshot last. Booting snapshots
from Limine is not done yet (see the follow-ups in the vault).

## Mirrors

The ISO build, the live ISO and the installed system share one mirror list,
`plan.Mirrors` in the installer (`osmium-install --print-mirrorlist`):
Arch's own mirrors first, then independent ones. pacman moves to the next
server when one fails or is out of sync.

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

`skip_secure_boot_enroll` (optional, default false) leaves firmware keys
alone even in Setup Mode, for machines where another OS seals its disk key
to PCR 7 (BitLocker); the TUI never asks it. `confirm_erase` must repeat
`disk`. The installer refuses to run anywhere but
the live ISO unless given `--i-know-what-im-doing`, and then only against a
loop device. It refuses any disk with mounted or open partitions.
`--dry-run --answers file.json` validates the file and prints the plan.
