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
  lists, systemd presets and the `osmium` migration runner. It also
  brings the shell: the accounts Osmium creates (the installer's and
  homed-firstboot's) log in to fish, with Starship's pastel-powerline
  prompt (`/etc/skel/.config/starship.toml`, copied into older homes by
  user migration 0002), zoxide and fzf's key bindings set up for
  interactive fish in `/usr/share/fish/vendor_conf.d/osmium.fish`. root
  keeps bash, and existing accounts keep their shell.
- `osmium-desktop` — the desktop (see "The desktop" below): the boot
  splash, Hyprland, DankMaterialShell, the greeter, audio, Bluetooth, the
  keyring, fonts and theming, plus Osmium's Hyprland defaults in `/usr/share/osmium/hypr`
  and the starting user configuration in `/etc/skel`. DMS's optional
  helpers come with it: khal (calendar events in the clock popout),
  qt6-imageformats (WebP, TIFF and other wallpaper formats), dgop (Arch's
  `dux-gop`: the system monitor CLI, which DMS themes; the shell's own
  monitoring is built in) and dsearch (`dux-search`, below). (Hyprland's
  configuration lives here rather than in a separate
  `osmium-config-hyprland`: it only makes sense together with the shell.)
- `osmium-apps` — the applications: Ghostty, Firefox, Google Chrome (from
  Chaotic-AUR, see below), Nautilus (with gvfs,
  network shares found through avahi and WS-Discovery, and thumbnailers),
  Papers, Loupe, Showtime, File Roller, Text Editor, Calculator, Disks,
  LibreOffice (see "Office" below), CUPS with cups-browsed, avahi and
  nss-mdns, system-config-printer, Flatpak and fwupd; GTK 4 apps:
  Resources, Mission Center, Disk Usage Analyzer, Seahorse, Secrets,
  Document Scanner, Snapshot, Decibels, Amberol, Shortwave, Sound
  Recorder, Characters, Fonts, Clocks, Impression, Pika Backup, Flatseal,
  Warehouse, NewsFlash, Fragments, Apostrophe, Eyedropper, Video Trimmer,
  Connections and dconf Editor; and terminal tools:
  fastfetch, btop, nvtop, yazi, lazygit, eza, bat, fd, ripgrep, fzf,
  zoxide, tealdeer, duf and dust.
  Also Penguin Mail and EncomPlayer, from the packages below.

Four packages in `[osmium]` are not Osmium's own: upstream apps built
from their tagged release source in the same clean chroot, because Arch
does not carry them. They keep upstream's version.

- `dux-greeter` — DankMaterialShell's greetd greeter (`dms-greeter`).
  Arch's extra carries the shell but not the greeter.
- `dux-search` — `dsearch`, the indexed file search behind DMS's
  launcher. Its user service, `dsearch.service`, is enabled by
  osmium-desktop's preset and indexes the home; settings go in
  `~/.config/dsearch/config.toml` (an example is in
  `/usr/share/doc/dux-search`).
- `penguin-mail` — Penguin Mail, mail, calendar and contacts in GTK 4 and
  libadwaita (Gmail, Microsoft, IMAP, OpenPGP, S/MIME). Upstream's release
  builds compile in the project's Google and Microsoft sign-in clients
  from CI secrets; Osmium's build has none, so a Gmail account signs in
  through the app's "own Google project" setup or GNOME Online Accounts
  (docs/setup.md upstream), and Microsoft sign-in is not offered.
- `encomplayer` — EncomPlayer, a terminal music player; ffmpeg adds the
  formats it does not decode itself.

The presets in the packages are applied by the installer
(`systemctl preset-all`) and after that by osmium-base's pacman hook
`zz-osmium-presets.hook` (`osmium presets apply`). The hook applies an
Osmium preset rule the first time it appears on a machine (a new line in
an Osmium preset file, or the first install), and again whenever a
transaction installs the unit file the rule names (so `enable cups.socket`
takes effect when cups arrives later). A rule already applied is not
applied again on upgrades, so a unit the administrator disabled stays
disabled. What has been applied is recorded in `/var/lib/osmium/presets`.

Only machine-specific files stay written by the installer: fstab,
crypttab, hostname, hosts, locale, vconsole, limine.conf, mkinitcpio's
HOOKS, snapper's root config (copied from the template) and pacman.conf
(the stock file with `[osmium]` added above `[core]` and `[chaotic-aur]`
after everything else).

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
pacstraps `osmium-base`, `osmium-boot`, `osmium-desktop` and
`osmium-apps` from it (and their Arch dependencies from Arch's mirrors,
so installing needs the network). The installed system
gets a copy of that repository at the same path and an `[osmium]` entry
whose servers are in `/etc/pacman.d/osmium-mirrorlist` (owned by
osmium-base): for now `Server = file:///var/lib/osmium/repo`, so
`pacman -Syu` works with no repository host. Moving the repository to a
web host is a one-line change to that file in osmium-base.

### Chaotic-AUR

Osmium does not build and sign everything itself: packages that only
the AUR has come prebuilt from [Chaotic-AUR](https://aur.chaotic.cx).
For now that is Google Chrome (`google-chrome`, which osmium-apps depends
on, so `[osmium]` is only installable with `[chaotic-aur]` configured;
every Osmium install has it).

Repository order is the rule that keeps this safe: `[osmium]`, `[core]`,
`[extra]`, then `[chaotic-aur]` last, so a package Arch or Osmium also
carries always comes from them, never from Chaotic-AUR. `[chaotic-aur]`
keeps pacman's default `SigLevel` and reads its servers from
`/etc/pacman.d/chaotic-mirrorlist`.

Trust is pinned in this repository, not fetched at install time.
Chaotic-AUR's own instructions fetch key `3056513887B78AEB` from a
keyserver; Osmium instead carries Chaotic-AUR's two master keys, the ones
its `chaotic-trusted` lists, in the ISO's
`iso/airootfs/usr/share/pacman/keyrings/` (`chaotic.gpg` and
`chaotic-trusted`):

    EF925EA60F33D0CB85C44AD13056513887B78AEB  Pedro Henrique Lara Campos (3056513887B78AEB)
    67BF8CA6DA181643C9723B4ED6C9442437365605  TNE (Garuda Linux)

The live system's `pacman-init` populates them like Arch's own keys
(imported and locally signed), so pacstrap checks `chaotic-keyring`,
`chaotic-mirrorlist` and `google-chrome` against them. Both are needed:
Chaotic-AUR signs with either (Chrome currently with TNE's). The installer
pacstraps `chaotic-keyring` and `chaotic-mirrorlist` explicitly, because
the `pacman.conf` it writes includes the mirror list. On the installed
system those two packages own Chaotic-AUR's keys (`pacman-key --populate
chaotic`) and servers and update them like any other package; the ISO's
copy is only the starting point. If Chaotic-AUR ever signs with a key not
pinned here, installs fail at pacstrap until the files on the ISO are
updated (export the new key from a `chaotic-keyring` checked against the
current pins). Redistributing their keys in osmium-keyring instead would
re-trust a key on every osmium-keyring upgrade even after chaotic-keyring
revoked it, and re-signing their packages into `[osmium]` would shadow
their updates, since `[osmium]` comes first.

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
replace a file that is already there. Numbers are shared between
packages: osmium-base uses 0001-0999, osmium-desktop 1001-1999,
osmium-apps 2001-2999.

## The desktop

Booting shows Osmium's wordmark on black and nothing else until the
greeter. Limine's menu is hidden (`quiet: yes`, `timeout: 2`): press any
key in those two seconds to get it, with the snapshot entries. The installer puts `quiet splash loglevel=3 rd.udev.log_level=3`
on the kernel command line (before `kernel_cmdline_extra`, which can
override them) and the `plymouth` hook in the initramfs, between `kms`
and `sd-encrypt`. osmium-desktop brings Plymouth and its `osmium` theme
(`/usr/share/plymouth/themes/osmium`): the stock two-step module, so if
the TPM ever refuses to unlock root the recovery key prompt appears on
the splash. The images are rendered from the installer's wordmark by
`tools/render-plymouth-theme.py`. plymouth owns both files the default
theme is read from, so system migration `1002-plymouth-theme` names it
in `/etc/plymouth/plymouthd.conf` when no theme is set there, and
rebuilds the initramfs. Plymouth quits with `--retain-splash`
(osmium-desktop's `plymouth-quit.service.d/osmium.conf`), so the logo
stays up until the greeter's Hyprland draws over it.

The machine boots to `graphical.target` (systemd's default) and greetd
(`display-manager.service`, enabled by osmium-desktop's preset) shows
DankMaterialShell's greeter, `dms-greeter`, running under Hyprland on
tty1. Logging in there goes through `/etc/pam.d/greetd`:
`pam_systemd_home` (from Arch's `system-auth`) unlocks and mounts the
systemd-homed LUKS home with the password, and `pam_gnome_keyring`
unlocks the GNOME keyring's "login" keyring with the same password
(creating it at the first login). The session is Hyprland
(`start-hyprland`), which starts `hyprland-session.target`; that pulls in
`graphical-session.target`, which starts DankMaterialShell
(`dms.service`, a user unit enabled by preset). DMS is the bar, launcher,
notifications, control centre (network, Bluetooth, audio, power
profiles), lock screen, polkit agent, clipboard history, screenshots and
wallpaper.

greetd's own `/etc/greetd/config.toml` is left alone: osmium-desktop's
drop-in `greetd.service.d/osmium.conf` points greetd at
`/usr/share/osmium/greetd/config.toml`. `pam_gnome_keyring` is added to
`/etc/pam.d/greetd` (auth and session) and `/etc/pam.d/passwd` (password)
by system migration `1001-pam-gnome-keyring`, which edits those files in
place and only adds what is missing.

**Changing your password:** use `passwd`. It changes the homed password
(through `pam_systemd_home`) and the keyring's password together.
`homectl passwd` bypasses PAM, so the keyring keeps the old password and
asks for it at the next login; unlock it once with the old password and
change it in Seahorse (or `secret-tool`-aware apps), or delete
`~/.local/share/keyrings/login.keyring` (losing what it stores) to start a new one, or change its password with Seahorse if you install it.

#### One look: everything follows the wallpaper

There is one colour source: DMS runs matugen on the wallpaper (the
"dynamic" theme) and its templates write the palette for each toolkit,
following DMS's application theming guide with nothing for the user to
press:

| What | How it gets the palette |
|---|---|
| DMS (bar, launcher, notifications, OSDs, polkit, lock screen) | DMS's own theme |
| Hyprland borders | `~/.config/hypr/dms/colors.lua`; rounding and gaps from DMS's `dms/layout.lua` (its corner radius) |
| GTK 3 (and Firefox) | DMS's patched copy of adw-gtk3 in `~/.local/share/themes`, made at login by `osmium-dms-gtk-theme.service` the way DMS's "Apply GTK colors" does; DMS re-patches it on every theme change and GTK 3 apps follow live |
| GTK 4 and libadwaita | `~/.config/gtk-4.0/dank-colors.css`, imported by `gtk.css`, accent included. Open windows follow live: DMS nudges GTK 4.22+ to reload (a brief reduced-motion toggle) because `dms.service` runs with `DMS_ENABLE_GTK_REFRESH=1` (Osmium's drop-in); without it they keep the old colours until restarted. Text Editor's `recolor-window` is off (`90_osmium-apps.gschema.override`) so its header bar wears the palette too; its text area keeps the editor's style scheme |
| Qt 6 | qt6ct (`QT_QPA_PLATFORMTHEME` and `QT_QPA_PLATFORMTHEME_QT6`), reading DMS's `~/.config/qt6ct/colors/matugen.conf`; running Qt apps pick a change up when restarted |
| Ghostty | the `dankcolors` theme, live |
| Firefox | its built-in system theme: dark from the portal, and with `widget.gtk.libadwaita-colors.enabled` off it reads the GTK 3 theme, so the tab strip takes the palette's header bar colour. The toolbar and Firefox's own accent stay Firefox's (no add-on, nothing downloaded). File chooser through the portal (`/usr/lib/firefox/browser/defaults/preferences/osmium.js`) |
| The greeter | each account's theme is published to the greeter's per-user slot (`osmium-greeter-profile.path`), so the login screen shows the last user's wallpaper and palette. Osmium's dux-greeter build also lists homed's UID range (60001-60513), which upstream's user list leaves out |

Google Chrome is a native Wayland client. Chrome picks Wayland or
XWayland by `XDG_SESSION_TYPE`, which pam_systemd gives Hyprland but not
the systemd user manager that DMS (and so every app its launcher starts)
takes its environment from; Osmium's Hyprland defaults export it there
(`hl.env("XDG_SESSION_TYPE", "wayland", true)`), so no Chrome flags are
needed. Chrome follows the dark preference and keeps its own theme rather
than the palette (its Appearance settings offer a GTK mode). Its first start
asks to accept Google's additional terms of service.

Dark everywhere: `color-scheme` is `prefer-dark` (DMS keeps it in step
with its own light/dark mode), which xdg-desktop-portal-gtk hands to
Firefox, libadwaita and Electron apps. One icon theme (Adwaita), one
cursor (Adwaita, 24 px: gsettings, `XCURSOR_*`/`HYPRCURSOR_SIZE`), one UI
font (Noto Sans 11) and one monospace font (JetBrainsMono Nerd Font 11)
for GTK, Qt, Ghostty and DMS. Window buttons are hidden
(`button-layout ':'`): windows close with Super+Q and Hyprland draws the
borders and rounding. Every app uses the same GTK file chooser, through
xdg-desktop-portal.

Folder icons stay Adwaita blue whatever the palette: Adwaita's full-colour
folders do not follow the accent, and the themes whose folders can be
recoloured (Papirus with papirus-folders, from the AUR) offer a fixed set of
swatches, not the wallpaper's colour. Qt 5: no Qt 5 app is installed
(qt5-wayland is there for ones you add), so there is no qt5ct; DMS writes a
qt5ct palette anyway if you install it.

The login screen remembers the last account and asks for its password, so
logging in needs only the keyboard. The installer writes that memory for
the account it creates; for an account made at the first boot's prompt,
`osmium-greeter-members.service` does it when there is exactly one.
Known gap: with two or more accounts and nobody remembered (or after
"Not listed?"), dux-greeter shows a user list that only a mouse can open;
upstream's picker has no keyboard handling, and patching its QML is not a
small change.

Known gap: `homectl passwd` changes the account (and home) password but not
the GNOME keyring's. The login no longer unlocks the keyring, so apps that
keep secrets there ask for the old password. Delete
`~/.local/share/keyrings/login.keyring` (losing what it stores) to start a
new one, or change its password with Seahorse if you install it. A proper
fix is for later.

Two wallpapers ship, `/usr/share/backgrounds/osmium/osmium.jpg` (the
default, blue-grey) and `osmium-ember.jpg` (copper), both generated by
`tools/make-wallpaper` under Osmium's licence.
Fonts: Noto (with CJK and emoji), JetBrains Mono, Fira Code, Hack and
Cascadia Code Nerd Fonts and the Nerd Font symbols;
`/usr/share/fontconfig/conf.avail/75-osmium-fonts.conf` (enabled the Arch
way, by a link in `conf.default`) makes Noto Color Emoji the emoji
fallback of every generic family and JetBrains Mono the monospace font.

Office: LibreOffice Fresh (Arch's current feature branch, for the newest
Office import filters), with US English spelling (hunspell-en_us) and
hyphenation (hyphen-en); other languages are a `hunspell-*` or
`libreoffice-fresh-*` package away. Liberation, Carlito and Caladea are
metric-compatible with Arial, Times New Roman and Courier New, and with
Calibri and Cambria (fontconfig's aliases map the names), so Office
documents keep their line and page breaks. It fits the desktop without
being told: under Hyprland it picks its GTK 3 plugin, so it wears DMS's
adw-gtk3 colours and dark mode, and from the dark theme it picks the Sifr
Dark icons (what it gives GNOME in dark mode). Osmium only turns off the
Tip of the Day, in `/usr/lib/libreoffice/share/registry/osmium.xcd`
(LibreOffice reads every `.xcd` there as its defaults, below the user's
own settings). LibreOffice's one-time Welcome dialog stays: it is where
the tabbed interface and the appearance are chosen.

### How your desktop configuration is layered

Hyprland 0.57 reads only Lua (`~/.config/hypr/hyprland.lua`). A new
account gets, from `/etc/skel` (and accounts older than osmium-desktop
from user migration `1001-desktop-config`, which copies only what is
missing):

    ~/.config/hypr/hyprland.lua    yours: requires the layers below, then your own settings
    ~/.config/hypr/osmium -> /usr/share/osmium/hypr
                                   Osmium's defaults (defaults.lua, rules.lua, binds.lua),
                                   updated with osmium-desktop; never edit
    ~/.config/hypr/dms/*.lua       written by DMS's settings (colours, gaps, cursor,
                                   input, window rules, displays, keybind editor)
    ~/.config/hypr/monitors.lua    this machine's monitors; empty = auto-detect
    ~/.config/dms/settings.json    DMS settings (starts with the dynamic, wallpaper-based theme,
                                   fixed 5px corners and a power button on the bar)
    ~/.config/ghostty/config       Ghostty: the DMS colours, JetBrains Mono Nerd Font
    ~/.config/gtk-4.0/gtk.css      imports DMS's colours (GTK 3 uses DMS's adw-gtk3 copy)
    ~/.config/qt6ct/qt6ct.conf     DMS's Qt palette (written by the migration)

`hyprland.lua` loads Osmium's defaults first, then DMS's files, then
`monitors.lua`; whatever you add at the end wins. To change a default,
set it again at the end (`hl.config({ general = { gaps_out = 16 } })`);
to change a key, `hl.unbind("SUPER + B")` then `hl.bind(...)`, or use
DMS's keybind editor. To stop following Osmium's defaults entirely,
replace the `osmium` link with a copy. GTK and GNOME defaults (adw-gtk3
dark, Adwaita icons and cursor, Noto Sans, JetBrains Mono) come from
`/usr/share/glib-2.0/schemas/90_osmium-desktop.gschema.override`;
your own `gsettings` win.

Windows tile (dwindle; Super+Alt+Space switches to master/stack).
Dialogs, file pickers, settings panels and small utilities float centred
(`rules.lua`); Super+T floats or tiles any window. Super with the left
mouse button moves a window, with the right button resizes it, and
floating windows also resize from their borders.

### Keybindings

Super+K (or Super+Shift+/) shows them all in DMS's cheat sheet, which
reads `binds.lua` and your overrides.

| Keys | Action |
|---|---|
| Super+Return | Terminal (Ghostty) |
| Super+Space | Launcher (apps, files, calculator, emoji) |
| Super+E | Files (Nautilus) |
| Super+B / Super+Shift+B | Firefox / private window |
| Super+Q | Close window |
| Super+T | Float / tile window |
| Super+F / Super+Shift+F | Fullscreen / maximise |
| Super+P | Pin a floating window to every workspace |
| Super+C | Centre a floating window |
| Super+G, Super+Alt+Tab | Group windows as tabs, next tab |
| Super+J | Toggle split direction (dwindle) |
| Super+Alt+Space | Switch layout: dwindle / master |
| Super+Alt+Return | Swap with master |
| Super+arrows | Move focus |
| Super+Shift+arrows | Swap window |
| Super+Ctrl+arrows | Focus monitor |
| Super+Shift+Ctrl+arrows | Move window to monitor |
| Super+minus / equal (+Shift) | Narrower / wider (shorter / taller) |
| Super+1..9, 0 | Workspace 1..10 |
| Super+Shift+1..9, 0 | Move window to workspace 1..10 |
| Super+[ / ], Super+scroll | Previous / next workspace |
| Super+S / Super+Shift+S | Scratchpad / move window there |
| Super+Tab | Workspace overview |
| Super+V | Clipboard history |
| Super+N | Notifications |
| Super+A | Control centre (network, Bluetooth, audio) |
| Super+D | Dashboard |
| Super+comma | DMS settings |
| Super+Ctrl+Space | Wallpaper |
| Super+Shift+N | Night light |
| Super+Ctrl+L | Lock |
| Super+Escape | Power menu (log out, suspend, restart, shut down) |
| Ctrl+Alt+Delete | Process list |
| Print / Shift+Print / Alt+Print | Screenshot: region / screen / window (also Super+Shift+R) |
| Media and brightness keys | Volume, mute, playback, brightness (also when locked) |

## Building the ISO

Needs `archiso`, `devtools`, `go` and sudo (mkarchiso runs as root):

    tools/build-iso

It runs `tools/build-packages` first (`OSMIUM_SKIP_PACKAGES=1` uses
`out/repo` as it is) and copies the repository onto the ISO. The ISO's
own Osmium packages (`osmium-keyring`) are verified against a build-only
keyring in `work/iso-keyring`, never the host's. The ISO lands in
`out/osmium-YYYY.MM.DD-x86_64.iso`. Packages are cached in
`work/pkgcache`.

The ISO boots with systemd-boot, whose menu shows for three seconds
(`iso/efiboot/loader/loader.conf`). The default entry boots quietly
(`quiet splash loglevel=3 rd.udev.log_level=3`): from the menu to the
installer the screen shows only Osmium's wordmark on black, the same
Plymouth theme as the installed system (`tools/build-iso` copies it from
osmium-desktop's tree into the live system, and
`/etc/plymouth/plymouthd.conf` names it). The `plymouth` hook sits after
`kms` in the initramfs, so the splash is up while the ISO is found and
mounted. The entry also has the serial console for the VM tests, and
`plymouth.ignore-serial-consoles`: without it Plymouth would see the
serial console and show text instead of the splash. Plymouth quits after
the pacman keyring is set up and keeps the splash on screen
(`--retain-splash`); root then logs in silently on tty1 and
`osmium-console` starts the installer in kmscon, which needs the DRM
device Plymouth has just let go of. The "basic console" entry boots
with the messages on screen, no splash, and runs the installer on the
Linux console: the way in when the graphical console misbehaves.

## Testing in a VM

Needs `qemu-system-x86`, `edk2-ovmf`, `swtpm`, `openssl`, `python3` and `mtools` (and `python-pillow` for `--desktop`):

    tools/vm-test              # TPM2 path: encrypted root
    tools/vm-test --no-tpm     # no TPM: plain root
    tools/vm-test --secureboot # Secure Boot firmware in Setup Mode, plus TPM2
    tools/vm-test --secureboot-later  # same firmware; enrol later with osmium-secureboot-enroll
    tools/vm-test --prompt-user  # no account in the answers: answer homed-firstboot's prompts instead
    tools/vm-test --skip-build # reuse the newest ISO in out/
    OSMIUM_TEST_INSTALLER=1 tools/vm-test --skip-build  # run a fresh installer build, not the ISO's
    tools/vm-test --desktop    # TPM2 path, then log in through the greeter and check the desktop

The test is headless. It first boots the ISO as a person would (no
answers file), takes two screendumps a second until the installer is up
(`work/vm/<mode>/iso-shots/`), and checks over the serial console (root
has no password on the ISO) that the boot showed the splash and no text
console, that the command line has `quiet`, `splash` and
`plymouth.ignore-serial-consoles`, that Plymouth has quit, and that the
installer runs inside kmscon rather than on the Linux console. Then it
boots the ISO with the answers file passed as a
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
`pacman -Syu`) and Chaotic-AUR (listed last, its pinned keys locally
signed, chaotic-keyring, chaotic-mirrorlist and Chrome installed from it
and verified, `pacman -Sy`), then reinstalls the kernel with pacman and checks snap-pac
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

`--desktop` installs the TPM2 path and boots it with a virtio GPU that the
host's GPU renders (`-device virtio-vga-gl -display
egl-headless,rendernode=/dev/dri/renderD128`; needs `qemu-ui-egl-headless`
and a host render node, chosen with `OSMIUM_RENDER_NODE`). It logs in
through the greeter by sending keys over QMP, checks the session on the
serial console (Hyprland and DMS for the user, the homed home, Chaotic-AUR, the login
keyring unlocked, portals, PipeWire, fonts, printing and other services, no
failed units), opens a terminal, Nautilus, the launcher and the keybind
cheat sheet through their keybindings and saves a screendump of each in
`work/vm/desktop/shots/`. It also converts a document in Office's fonts
to .docx and PDF with `soffice --headless`, and opens Writer twice: on the
GTK 3 plugin, with dark icons, and with no Tip of the Day the second
time. QEMU's `screendump` cannot read a GL scanout, so
the frames come from QEMU's VNC server on a unix socket (`tools/qmp.py`).
`OSMIUM_REUSE_INSTALL=1 tools/vm-test --desktop --skip-build` boots the
disk the last desktop run installed again, for iterating on the session.
It opens Google Chrome twice, as DMS's launcher would and with a
throwaway profile, and checks each is a Wayland client, not XWayland.
It then tours the apps (Nautilus, Papers, Text Editor, qt6ct, Ghostty,
Firefox and its file chooser, a polkit prompt answered with the password, a
notification, the lock screen), changes the wallpaper to a copper one,
checks every toolkit's palette file changed, tours again, logs out and
shows the greeter. Ghostty needs OpenGL 4.3, which virgl does not offer
over every host driver; when it fails that way the test renders apps in
software (`LIBGL_ALWAYS_SOFTWARE`), a VM-only workaround. With
`OSMIUM_HOLD=1` (or `early`, right after the console login) the VM stays
up instead of touring: write a shell line, `!shot NAME`, `!keys COMBO`,
`!type TEXT`, `!tour` or `!quit` to `work/vm/desktop/hold.cmd` and read the
answer in `hold.out`.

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
