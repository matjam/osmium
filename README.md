# Osmium

A personal, opinionated Arch Linux desktop: an installer ISO plus a pacman repository of configuration packages. Arch is the only upstream.

Status: being built. It installs and boots (LUKS root unlocked by the TPM, Secure Boot, systemd-homed encrypted homes, snapshots); the desktop is in progress. Built for one person's machines and shared as-is.

## Layout

- `installer/` — the Go code: `osmium-install`, the installer (Bubble Tea TUI, or unattended with `--answers file.json`); `osmium-boot`, which keeps the installed system's Secure Boot chain and snapshot boot entries in step after updates; and `osmium`, the system tool (for now: migrations).
- `packages/` — PKGBUILDs for the Osmium repository. Each package's files live under `packages/<name>/root/` at their installed paths.
- `iso/` — the archiso profile for the installer ISO (UEFI only). It boots straight into the installer on tty1.
- `tools/` — build and test scripts. Build outputs go to `work/` and `out/` (both gitignored).

## Packages and the repository

Osmium is a pacman repository, `osmium`, plus the ISO. The packages:

- `osmium-keyring` — the Osmium packaging key, installed the Arch way
  (`/usr/share/pacman/keyrings/osmium{.gpg,-trusted,-revoked}`, then
  `pacman-key --populate osmium`), so pacman trusts the repository with the
  default `SigLevel`.
- `osmium-boot` — `osmium-boot`, `osmium-secureboot-enroll`, the mkinitcpio
  hooks, the pacman hook, the systemd units and a preset that enables them.
- `osmium-base` — depends on the base system (kernel, firmware, btrfs,
  LUKS, snapper, NetworkManager, ...) and ships the configuration every
  Osmium machine shares, in package-owned paths: homed and zram defaults
  under `/usr/lib/systemd`, the homed-firstboot and systemd-firstboot
  drop-ins, the sudoers drop-in, snapper's config template, the mirror
  lists, systemd presets and the `osmium` migration runner.
- `osmium-desktop`, `osmium-apps` and `osmium-config-*` arrive in
  milestone 4 as further directories under `packages/`.

Only machine-specific files stay written by the installer: fstab,
crypttab, hostname, hosts, locale, vconsole, limine.conf, mkinitcpio's
HOOKS, snapper's root config (copied from the template) and pacman.conf
(the stock file with `[osmium]` added above `[core]`).

Build the packages and the repository (needs `devtools`; uses sudo for
the chroot):

    tools/build-packages            # all packages
    tools/build-packages osmium-boot

Packages are built in a clean chroot (`work/packages/chroot`, made with
`mkarchroot`, using Osmium's Arch mirror list) from a `git archive` of
HEAD, so a package always matches committed code; uncommitted changes are
not built. `pkgver` is `r<commit count>.g<hash>`. The signed packages and
the signed database `osmium.db` land in `out/repo/`.

### The signing key

The packaging key is an ed25519 GnuPG key without a passphrase, kept
outside the repository in its own GnuPG home:

    ~/.local/share/osmium/signing/gnupg        # GNUPGHOME (private key)
    ~/.local/share/osmium/signing/fingerprint  # the key build-packages signs with

Only the public key is committed, in `packages/osmium-keyring/`.
`build-packages` refuses to run if that public key is not the signing
key. Never commit the private key; back up the signing directory instead.
To make a key on a new machine:

    export GNUPGHOME=~/.local/share/osmium/signing/gnupg
    mkdir -p -m 700 "$GNUPGHOME"
    gpg --batch --pinentry-mode loopback --passphrase '' \
        --quick-generate-key "Osmium Packaging Key <packaging@osmium.invalid>" ed25519 sign never
    gpg --list-secret-keys --with-colons | awk -F: '/^fpr/{print $10; exit}' > ~/.local/share/osmium/signing/fingerprint

then export it into `packages/osmium-keyring/osmium.gpg` and
`osmium-trusted` (`<fingerprint>:4:`).

### Where installed systems get packages

The ISO carries the repository at `/var/lib/osmium/repo`; its
`pacman.conf` lists `[osmium]` above `[core]`, and the installer
pacstraps `osmium-base` and `osmium-boot` from it. The installed system
gets a copy of that repository at the same path and an `[osmium]` entry
whose servers are in `/etc/pacman.d/osmium-mirrorlist` (owned by
osmium-base): for now `Server = file:///var/lib/osmium/repo`, so
`pacman -Syu` works with no repository host. Moving the repository to a
web host is a one-line change to that file in osmium-base.

## Configuration layering and migrations

Defaults are read-only: in `/usr/share/osmium/` (or `/etc/xdg` and
`/usr/lib/...` where the program reads them there). A user's or
administrator's own files include or override them; `~/.config` is seeded
once from `/etc/skel`. Packages never overwrite user files.

Changes that cannot be expressed that way are numbered, idempotent
migrations, shipped as executables named `NNNN-description`:

- system migrations in `/usr/share/osmium/migrations/system/` run as root
  from a pacman hook (`osmium migrate system`) after the package that
  ships them is installed; what has run is recorded in
  `/var/lib/osmium/migrations/system`.
- user migrations in `/usr/share/osmium/migrations/user/` run at each
  login from the user unit `osmium-migrate.service` (`osmium migrate
  user`), when the homed home is mounted; what has run is recorded in
  the home, in `~/.local/state/osmium/migrations`.

They run in number order; the first failure stops the run and is retried
next time. A migration must check before it changes anything and never
replace a file that is already there.

## Building the ISO

Needs `archiso`, `devtools`, `go` and sudo (mkarchiso runs as root):

    tools/build-iso

It runs `tools/build-packages` first (`OSMIUM_SKIP_PACKAGES=1` uses
`out/repo` as it is) and copies the repository onto the ISO. The ISO's
own Osmium packages (`osmium-keyring`) are verified against a build-only
keyring in `work/iso-keyring`, never the host's. The ISO lands in
`out/osmium-YYYY.MM.DD-x86_64.iso`. Packages are cached in
`work/pkgcache`.

## Testing in a VM

Needs `qemu-system-x86`, `edk2-ovmf`, `swtpm`, `openssl`, `python3` and `mtools`:

    tools/vm-test              # TPM2 path: encrypted root
    tools/vm-test --no-tpm     # no TPM: plain root
    tools/vm-test --secureboot # Secure Boot firmware in Setup Mode, plus TPM2
    tools/vm-test --secureboot-later  # same firmware; enrol later with osmium-secureboot-enroll
    tools/vm-test --prompt-user  # no account in the answers: answer homed-firstboot's prompts instead
    tools/vm-test --skip-build # reuse the newest ISO in out/
    OSMIUM_TEST_INSTALLER=1 tools/vm-test --skip-build  # run a fresh installer build, not the ISO's

The test is headless. It boots the ISO with the answers file passed as a
systemd credential, installs unattended to a 24 GiB virtual disk, creating
the user `osmtest` during the install, then boots the installed disk, which
must go straight to a login prompt. It logs in on the serial console and
checks the home is a LUKS homed home (btrfs, online discard, wheel, the real
name, image `/home/osmtest.home`, signed by a trusted key), that
`homectl passwd` works and the new password logs in, and that the password is
nowhere it should not be: not in the install log, the live system's journal,
the 9p results, any file on the system disk outside the encrypted home, or
(without a TPM) the raw disk image. It also checks root's LUKS slots (TPM2 + recovery key),
the subvolumes, the Limine hashes and signatures, snapper, the snapshot
boot entries, the migrations (system and user), `/etc/crypttab`, and that
no unit failed. On that first boot it checks the `[osmium]` repository
(listed first, signed and verified, the key in pacman's keyring,
`pacman -Syu`), then reinstalls the kernel with pacman and checks snap-pac
snapshotted it and the hooks refreshed the boot chain; a second boot then
checks the updated system still boots without a password. The last
regular boot writes a marker to `/` and sets Limine's one-shot entry
(`bootctl set-oneshot`) to the newest snapshot; the next boot must come
up in that snapshot, on a tmpfs overlay, without the marker.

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

`osmium-boot update` (in `/usr/bin`, from the osmium-boot package)
redoes all of that, regenerates the snapshot entries, and is idempotent.
It runs from:

- `/usr/lib/initcpio/post/zz-osmium-boot`, after every initramfs build
  (kernel updates, microcode, `mkinitcpio -P`). mkinitcpio runs post hooks
  by name, `/etc/initcpio/post` before `/usr/lib/initcpio/post`, so this
  runs after sbctl's post hook, which signs the kernel on the ESP in
  place: the hash recorded is of the final file. The signature is
  harmless (Limine, not the firmware, loads the kernel and checks it by
  hash), so sbctl's hook is left alone rather than masked from /etc.
- `/usr/share/libalpm/hooks/zzz-osmium-boot.hook`, after every pacman
  transaction (after snap-pac's post snapshot).
- `snapper-cleanup.service` (a drop-in), after snapper deletes snapshots.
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
The installer takes a "Fresh install" snapshot last.

Limine's menu has a "Snapshots" directory with an entry for each of the
newest snapshots (5 by default; `SNAPSHOT_ENTRIES` in
`/etc/osmium/boot.conf`, defaults in `/usr/share/osmium/boot.conf`). Each
boots the snapshot's own kernel with the initramfs osmium-boot recorded
for that kernel version (the ESP's initramfs is replaced at each kernel
update, so osmium-boot keeps a copy per version). The copies live in
`/boot/osmium/snapshots`, named by version and content hash so identical
files are stored once, and use at most `SNAPSHOT_ESP_BUDGET_MIB` (512) of
the 1 GiB ESP; older snapshots lose their entries first. Every path is
hashed into limine.conf like the main entry's, so Secure Boot holds.

A snapshot is read-only, so its entry boots with
`systemd.volatile=overlay`: the initramfs (with osmium-boot's
`osmium-snapshot` mkinitcpio hook) lays a tmpfs over the snapshot, the
system boots normally, and changes are lost at shutdown. The entry also
masks `systemd-remount-fs.service`, which would try to remount the
overlay root with the fstab's btrfs options. Making a
snapshot the permanent root is not automated yet. To boot one from a
running system:
`systemctl reboot --boot-loader-entry=...` or `bootctl set-oneshot`.

## The user account

The installer asks for the user name, an optional real name and the
password, and creates the account during the install, so the first boot
goes straight to a login prompt. The account is a systemd-homed home:
LUKS2 with btrfs inside, online discard, in `wheel`, unlocked by the login
password.

The live system's homed creates it. The installer bind-mounts the new
system's `/home` over the live `/home` (and its `/etc/skel` over the live
one), runs `homectl create` with the password in `NEWPASSWORD`, then copies
the user's signed record and homed's signing key pair (`local.private`,
`local.public`) into the new system's `/var/lib/systemd/home`. homed
refuses records signed by a key it does not know, and the private key lets
the installed system re-sign the record (`homectl passwd`). The storage
settings are pinned in the record for every machine (`--match=any`), since
homectl otherwise ties them to the live ISO's machine ID, and the copied
record leaves out the live system's `binding` and `status` sections.

If any of that fails, the install still finishes: the done screen says so,
and `systemd-homed-firstboot` asks for the account at first boot, as it
does whenever no user exists.

## Mirrors

The ISO build, the package build chroot, the live ISO and the installed
system share one Arch mirror list,
`packages/osmium-base/root/etc/pacman.d/osmium-arch-mirrorlist` (installed
by osmium-base and included by pacman.conf for `[core]` and `[extra]`):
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
      "kernel_cmdline_extra": "",
      "user_name": "alice",
      "real_name": "Alice Example",
      "password": "..."
    }

`user_name`, `real_name` (optional) and `password` describe the user's
account. Leave out `user_name` and `password` and the first boot asks for
the account instead. The installer never logs the password: it goes to
`homectl create` in its environment (`NEWPASSWORD`), and is wiped from
memory after the install. Keep the answers file itself somewhere
temporary.

`skip_secure_boot_enroll` (optional, default false) leaves firmware keys
alone even in Setup Mode, for machines where another OS seals its disk key
to PCR 7 (BitLocker); the TUI never asks it. `confirm_erase` must repeat
`disk`. The installer refuses to run anywhere but
the live ISO unless given `--i-know-what-im-doing`, and then only against a
loop device. It refuses any disk with mounted or open partitions.
`--dry-run --answers file.json` validates the file and prints the plan.

## License

Osmium is free software: you can redistribute it and/or modify it under the
terms of the GNU General Public License as published by the Free Software
Foundation, either version 3 of the License, or (at your option) any later
version. See [LICENSE](LICENSE).

The ISO profile under `iso/` is derived from archiso's `releng` profile, which
is also GPL-3.0-or-later. Installed packages come from Arch Linux and keep
their own licenses.
