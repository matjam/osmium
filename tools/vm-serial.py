#!/usr/bin/env python3
"""Drive the installed Osmium system over its serial console.

Used by tools/vm-test after the install (and, with --live-iso, to check
the ISO's own boot before it). Connects to QEMU's serial unix
socket, waits for the login prompt (failing if any password or passphrase
prompt shows up first), logs in as the homed user (created by the
installer, or with --prompt-user at first boot), checks the home is a
LUKS-backed homed home, and powers the VM off.

Everything received is appended to the log file. Exit status 0 means
every check passed.
"""

import argparse
import codecs
import json
import re
import os
import socket
import sys
import time


# Terminal control sequences: systemd's OSC 3008 context markers, other OSC
# and DCS strings, and CSI sequences. Stripped before matching.
CONTROL = re.compile(r"\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1bP[^\x1b]*\x1b\\|\x1b\[[0-?]*[ -/]*[@-~]|\x1b[78=>\\]|\r")


class Serial:
    def __init__(self, path, log_path, connect_timeout=60):
        deadline = time.monotonic() + connect_timeout
        while True:
            try:
                self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
                self.sock.connect(path)
                break
            except OSError:
                if time.monotonic() > deadline:
                    raise
                time.sleep(0.5)
        self.sock.settimeout(1.0)
        self.log = open(log_path, "ab", buffering=0)
        self.buf = ""
        self.raw = ""
        # The serial line delivers a byte or a few at a time, splitting
        # multi-byte UTF-8 characters across reads.
        self.decoder = codecs.getincrementaldecoder("utf-8")(errors="replace")

    def send(self, text):
        self.sock.sendall(text.encode())

    def line(self, text):
        self.send(text + "\r")

    def expect(self, patterns, timeout, fail=()):
        """Wait until one of patterns matches the unread output.

        Returns (index, match). Raises if a fail pattern matches first or
        the timeout expires.
        """
        regs = [re.compile(p) for p in patterns]
        fails = [re.compile(p) for p in fail]
        deadline = time.monotonic() + timeout
        while True:
            for f in fails:
                m = f.search(self.buf)
                if m:
                    raise RuntimeError(f"unexpected output: {m.group(0)!r}")
            for i, r in enumerate(regs):
                m = r.search(self.buf)
                if m:
                    self.buf = self.buf[m.end():]
                    return i, m
            if time.monotonic() > deadline:
                tail = self.buf[-400:]
                raise TimeoutError(f"timed out waiting for {patterns!r}; last output: {tail!r}")
            try:
                data = self.sock.recv(4096)
            except socket.timeout:
                continue
            if not data:
                raise EOFError("serial console closed")
            self.log.write(data)
            self.raw = CONTROL.sub("", self.raw + self.decoder.decode(data))
            # An escape sequence split across reads stays in raw until the
            # rest arrives (from its first unmatched ESC, which may be the
            # start of an OSC whose terminator is itself split); such
            # sequences never contain a newline.
            cut = self.raw.find("\x1b")
            if cut >= 0 and "\n" not in self.raw[cut:] and len(self.raw) - cut < 4096:
                done, self.raw = self.raw[:cut], self.raw[cut:]
            else:
                done, self.raw = self.raw, ""
            self.buf += done

    def run(self, cmd, timeout=120):
        """Run a shell command, return (status, output)."""
        tag = f"OSM{int(time.monotonic() * 1000) % 100000}"
        self.line(f"{cmd}; echo {tag}-RC=$?")
        _, m = self.expect([rf"(?s)\n(.*?){tag}-RC=(\d+)"], timeout)
        # With echo off the shell prompt is the start of the output.
        return int(m.group(2)), PROMPT.sub("", m.group(1), count=1)


PROMPT = re.compile(r"^\[[^\]\n]*\][$#] ")

# Prompts that would mean the user has to type something at boot.
BOOT_PROMPTS = [
    r"Please enter passphrase",
    r"Please enter recovery key",
    r"Enter passphrase for",
    r"🔐",
    r"Please enter user name to create",
    r"[Rr]oot password",
]


def check(name, ok, detail=""):
    print(f"[{'PASS' if ok else 'FAIL'}] {name}" + (f": {detail}" if detail and not ok else ""))
    return ok


# Checks every path in limine.conf carries the BLAKE2B hash of the file
# on the ESP. Prints "HASH OK <file>" or "HASH BAD <file>" per path line.
HASH_CHECK = (
    "sh -c 'n=0; grep -E \"^[[:space:]]*(path|module_path):\" /boot/limine.conf > /tmp/lp; "
    "while read -r k v; do n=$((n+1)); f=${v#boot():/}; h=${f#*#}; f=${f%%#*}; "
    "[ \"$f\" != \"$h\" ] && [ \"$(b2sum /boot/$f | cut -d\" \" -f1)\" = \"$h\" ] "
    "&& echo HASH OK $f || echo HASH BAD $f; done < /tmp/lp; echo PATHS $n'"
)


def check_boot_chain(s, sudo):
    ok = True
    rc, out = sudo(HASH_CHECK)
    print(out.strip())
    paths = re.search(r"PATHS (\d+)", out)
    ok &= check("every limine.conf path has the file's current BLAKE2B hash",
                rc == 0 and "HASH BAD" not in out and paths is not None and int(paths.group(1)) >= 2, out)
    rc, out = sudo("ls /boot/EFI/limine/BOOTX64.EFI /boot/EFI/BOOT/BOOTX64.EFI")
    ok &= check("Limine installed at EFI/limine and the fallback path", rc == 0, out)
    rc, out = sudo("sbctl verify")
    print(out.strip())
    ok &= check("both Limine copies are signed",
                re.search(r"✓ /boot/EFI/limine/BOOTX64.EFI is signed", out) is not None
                and re.search(r"✓ /boot/EFI/BOOT/BOOTX64.EFI is signed", out) is not None, out)
    rc, out = s.run("systemctl is-enabled osmium-boot-update.path")
    ok &= check("limine.conf is watched (osmium-boot-update.path enabled by preset)", "enabled" in out, out)
    rc, out = s.run("pacman -Qqo /usr/bin/osmium-boot /usr/lib/initcpio/post/zz-osmium-boot "
                    "/usr/share/libalpm/hooks/zzz-osmium-boot.hook /usr/lib/systemd/system/osmium-tpm-reseal.service")
    ok &= check("the boot chain's files belong to the osmium-boot package",
                rc == 0 and out.split().count("osmium-boot") == 4, out)
    rc, out = s.run("ls /usr/local/bin /etc/initcpio/post /etc/pacman.d/hooks 2>/dev/null | grep -c osmium")
    ok &= check("nothing of Osmium's left in /usr/local or loose in /etc", out.strip().endswith("0"), out)
    return ok


def check_secureboot(s, sudo):
    ok = True
    rc, out = sudo("sbctl status --json")
    print(out.strip())
    try:
        st = json.loads(out[out.index("{"):out.rindex("}") + 1])
    except ValueError:
        st = {}
    ok &= check("sbctl: Secure Boot enabled", st.get("secure_boot") is True, out)
    ok &= check("sbctl: firmware out of Setup Mode", st.get("setup_mode") is False, out)
    ok &= check("sbctl: Microsoft keys enrolled too", "microsoft" in (st.get("vendors") or []), out)
    rc, out = s.run("bootctl status --no-pager 2>/dev/null | grep -i 'secure boot'")
    print(out.strip())
    ok &= check("bootctl: Secure Boot enabled (user)", re.search(r"Secure Boot: enabled \(user\)", out) is not None, out)
    # The reseal runs once, at the first Secure Boot boot. Wait for it.
    for _ in range(60):
        rc, out = s.run("systemctl show -P ActiveState osmium-tpm-reseal.service")
        if "activating" not in out:
            break
        time.sleep(2)
    rc, out = s.run("systemctl show -P Result osmium-tpm-reseal.service; test -e /var/lib/osmium/tpm-reseal-pending && echo PENDING")
    ok &= check("TPM reseal ran and nothing is pending", "success" in out and "PENDING" not in out, out)
    return ok


def enroll_secureboot(s, sudo):
    """Run osmium-secureboot-enroll as a user would after putting the
    firmware in Setup Mode. The TPM2 slot must become provisional."""
    ok = True
    rc, out = sudo("sbctl status --json")
    ok &= check("firmware is in Setup Mode before enrolling", '"setup_mode": true' in out or '"setup_mode":true' in out, out)
    rc, out = sudo("osmium-secureboot-enroll 2>&1", timeout=300)
    print(out.strip())
    ok &= check("osmium-secureboot-enroll succeeds", rc == 0 and "Done." in out, out)
    rc, out = sudo("cat /var/lib/osmium/tpm-reseal-pending")
    ok &= check("reseal marker written", rc == 0 and "/dev/disk/by-uuid/" in out, out)
    rc, out = sudo("cryptsetup luksDump /dev/vda2")
    slots = re.findall(r"^\s+(\d+): luks2", out, re.M)
    ok &= check("still exactly two key slots (TPM2 + recovery)", len(slots) == 2 and "systemd-recovery" in out, out)
    ok &= check("TPM2 slot bound to no PCRs until Secure Boot is on",
                re.search(r"tpm2-hash-pcrs:\s*$", out, re.M) is not None, out)
    return ok


def check_snapper(s, sudo, first_boot):
    ok = True
    rc, out = sudo("snapper --no-headers -c root list --columns number,type,description")
    print(out.strip())
    ok &= check("snapper root config has the 'Fresh install' snapshot", rc == 0 and "Fresh install" in out, out)
    if not first_boot:
        ok &= check("pacman pre/post snapshots survived the reboot",
                    re.search(r"\bpre\b", out) is not None and re.search(r"\bpost\b", out) is not None, out)
    rc, out = sudo("btrfs subvolume show /.snapshots")
    ok &= check("/.snapshots is the @snapshots subvolume", rc == 0 and re.search(r"Name:\s*@snapshots", out) is not None, out)
    rc, out = s.run("cat /etc/pacman.d/osmium-arch-mirrorlist")
    servers = re.findall(r"^Server = (\S+)", out, re.M)
    ok &= check("installed Arch mirror list has several mirrors", len(servers) >= 4, out)
    rc, out = sudo("cat /boot/limine.conf")
    entries = re.findall(r"^//(\d+)  ", out, re.M)
    print("snapshot entries:", entries)
    ok &= check("Limine has a Snapshots menu with an entry for 'Fresh install'",
                "\n/Snapshots\n" in out and re.search(r"^//\d+  .*Fresh install$", out, re.M) is not None, out)
    if not first_boot:
        ok &= check("snapshot entries for the kernel update's pre and post snapshots",
                    re.search(r"^//\d+  .*  pre  ", out, re.M) is not None
                    and re.search(r"^//\d+  .*  post  ", out, re.M) is not None, out)
    return ok


def check_repo(s, sudo, key_fpr):
    """The installed system uses the Osmium repository, signed and
    verified, and the configuration came from packages."""
    ok = True
    rc, out = s.run("grep -v '^#' /etc/pacman.conf | grep -E '^\\[|Include|SigLevel'")
    print(out.strip())
    repos = re.findall(r"^\[(\w+)\]", out, re.M)
    ok &= check("pacman.conf lists [osmium] before [core]",
                "osmium" in repos and "core" in repos and repos.index("osmium") < repos.index("core"), out)
    ok &= check("signature checking is not weakened", "TrustAll" not in out and "Never" not in out, out)
    rc, out = s.run("cat /etc/pacman.d/osmium-mirrorlist")
    ok &= check("[osmium] is served from the local copy", "Server = file:///var/lib/osmium/repo" in out, out)
    rc, out = sudo(f"pacman-key --list-keys {key_fpr}")
    print(out.strip())
    ok &= check("pacman's keyring has the Osmium packaging key", rc == 0 and key_fpr in out.replace(" ", ""), out)
    rc, out = sudo(f"pacman-key --list-sigs {key_fpr}")
    ok &= check("the Osmium key is locally signed (trusted)", rc == 0 and "Pacman Keyring Master Key" in out, out)
    rc, out = sudo("pacman -Syu --noconfirm 2>&1", timeout=900)
    print(out[-2000:])
    ok &= check("pacman -Syu works", rc == 0, out[-2000:])
    rc, out = s.run("pacman -Sl osmium")
    print(out.strip())
    ok &= check("pacman -Sl osmium lists the installed Osmium packages",
                all(re.search(rf"^osmium {p} \S+ \[installed\]", out, re.M) for p in ("osmium-base", "osmium-boot", "osmium-keyring")), out)
    rc, out = s.run("LANG=C pacman -Qi osmium-base osmium-boot osmium-keyring | grep -E '^(Name|Validated By)'")
    print(out.strip())
    ok &= check("every Osmium package was validated by its signature",
                rc == 0 and len(re.findall(r"^Validated By\s*:.*\bSignature\b", out, re.M)) == 3, out)
    rc, out = s.run("pacman -Qqo /usr/lib/systemd/homed.conf.d/osmium.conf /usr/lib/systemd/zram-generator.conf "
                    "/etc/sudoers.d/10-osmium-wheel /usr/lib/systemd/system-preset/80-osmium.preset 2>&1")
    ok &= check("Osmium's shared configuration belongs to osmium-base", out.split().count("osmium-base") == 4, out)
    rc, out = s.run("systemctl is-enabled systemd-networkd.service systemd-resolved.service NetworkManager.service snapper-cleanup.timer; "
                    "systemctl --user is-enabled osmium-migrate.service")
    ok &= check("presets: NetworkManager and Osmium's units on, networkd and resolved off",
                out.split() == ["disabled", "disabled", "enabled", "enabled", "enabled"], out)
    rc, out = s.run("cat /sys/module/zswap/parameters/enabled; swapon --noheadings --show=NAME; "
                    "sysctl -n vm.swappiness vm.page-cluster")
    ok &= check("swap is zram only, zswap is off, zram sysctls applied",
                out.split() == ["N", "/dev/zram0", "180", "0"], out)
    return ok


# The Chaotic-AUR keys the ISO pins (see the README); the installed
# system must trust them through chaotic-keyring.
CHAOTIC_TRUSTED = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                               "../iso/airootfs/usr/share/pacman/keyrings/chaotic-trusted")


def check_chaotic(s, sudo):
    """Chaotic-AUR is the last repository, its keys are trusted, and its
    keyring, mirror list and Chrome came from it, signed."""
    ok = True
    rc, out = s.run("pacman-conf --repo-list")
    repos = out.split()
    ok &= check("[chaotic-aur] is the last repository", rc == 0 and repos[-1:] == ["chaotic-aur"] and "core" in repos, out)
    rc, out = s.run("grep -A2 '^\\[chaotic-aur\\]' /etc/pacman.conf; grep -c '^Server' /etc/pacman.d/chaotic-mirrorlist")
    ok &= check("[chaotic-aur] uses chaotic-mirrorlist, with servers, and default signature checking",
                "Include = /etc/pacman.d/chaotic-mirrorlist" in out and "SigLevel" not in out
                and re.search(r"^[1-9]\d*$", out, re.M) is not None, out)
    fprs = [l.split(":")[0] for l in open(CHAOTIC_TRUSTED) if l.strip()]
    for fpr in fprs:
        rc, out = sudo(f"sh -c 'pacman-key --list-keys {fpr} && pacman-key --list-sigs {fpr}'")
        print(out.strip())
        ok &= check(f"Chaotic-AUR key {fpr} is locally signed and fully trusted",
                    rc == 0 and fpr in out.replace(" ", "") and "Pacman Keyring Master Key" in out
                    and re.search(r"\[\s*(full|ultimate)\s*\]", out) is not None, out)
    rc, out = s.run("pacman -Sl chaotic-aur | grep -E '^chaotic-aur (chaotic-keyring|chaotic-mirrorlist|google-chrome) '")
    print(out.strip())
    ok &= check("chaotic-keyring, chaotic-mirrorlist and google-chrome are installed from [chaotic-aur]",
                all(re.search(rf"^chaotic-aur {p} \S+ \[installed\]", out, re.M)
                    for p in ("chaotic-keyring", "chaotic-mirrorlist", "google-chrome")), out)
    rc, out = s.run("LANG=C pacman -Qi chaotic-keyring chaotic-mirrorlist google-chrome | grep -E '^(Name|Validated By)'")
    ok &= check("they were validated by their signatures",
                rc == 0 and len(re.findall(r"^Validated By\s*:.*\bSignature\b", out, re.M)) == 3, out)
    rc, out = sudo("pacman -Sy --noconfirm 2>&1", timeout=600)
    print(out[-1500:])
    ok &= check("pacman -Sy works with [chaotic-aur]", rc == 0 and "chaotic-aur" in out, out[-1500:])
    return ok


def check_chrome(s, q, shots, env, hypr):
    """Chrome opens as a native Wayland client: as DMS's launcher starts it
    (a scope with DMS's environment), then with a throwaway profile and no
    first-run screens. Chrome picks Wayland by XDG_SESSION_TYPE, which
    Osmium's Hyprland defaults export to the session."""
    ok = True
    rc, out = s.run("tr '\\0' '\\n' < /proc/$(pgrep -u $(id -u) -x qs | head -n1)/environ | grep -E '^(XDG_SESSION_TYPE|WAYLAND_DISPLAY)='")
    ok &= check("DMS (and so its launcher's apps) runs with XDG_SESSION_TYPE=wayland", "XDG_SESSION_TYPE=wayland" in out, out)
    # The first-run terms dialog has Chrome's name in its title, not its class.
    find = (f"{hypr} clients -j | jq -r '.[] | select((.class + \" \" + .title) | test(\"chrome\"; \"i\")) | "
            "\"chrome-window \\(.class) xwayland=\\(.xwayland)\"'")
    t = int(time.time())
    runs = (
        ("default", f"osmium-chrome-default-{t}.scope",
         "(xargs -0 -a /proc/$(pgrep -u $(id -u) -x qs | head -n1)/environ sh -c "
         "'exec env -i \"$@\" systemd-run --user --scope --collect --quiet "
         f"--unit=osmium-chrome-default-{t} google-chrome-stable' _ >/dev/null 2>&1 &)"),
        ("fresh-profile", f"osmium-chrome-fresh-{t}.service",
         f"{env} systemd-run --user --collect --quiet --unit=osmium-chrome-fresh-{t} "
         "google-chrome-stable --user-data-dir=/tmp/osmium-chrome --no-first-run"),
    )
    for name, unit, cmd in runs:
        s.run(cmd)
        wins = []
        for _ in range(30):
            time.sleep(2)
            wins = re.findall(r"^chrome-window (\S*) xwayland=(\w+)", s.run(find)[1], re.M)
            if wins:
                break
        time.sleep(5)
        shot(q, shots, f"chrome-{name}")
        print(f"chrome ({name}) windows: {wins}")
        ok &= check(f"Chrome ({name}) opens a window", bool(wins),
                    s.run(f"journalctl --user -u {unit} -n 30 --no-pager -o cat")[1])
        ok &= check(f"Chrome ({name}) is a Wayland client (xwayland: 0)", bool(wins) and all(x == "false" for _, x in wins), str(wins))
        s.run(f"{env} systemctl --user stop {unit}")
        for _ in range(15):
            time.sleep(2)
            if "chrome-window" not in s.run(find)[1]:
                break
        ok &= check(f"Chrome ({name}) closes", "chrome-window" not in s.run(find)[1])
    s.run("rm -rf /tmp/osmium-chrome")
    return ok


def check_crypttab(s, sudo):
    ok = True
    rc, out = sudo("cat /etc/crypttab; test -e /etc/crypttab.initramfs && echo LEGACY")
    ok &= check("root unlock is in /etc/crypttab with x-initrd.attach, no crypttab.initramfs",
                re.search(r"^root\s+UUID=\S+\s+none\s+\S*x-initrd\.attach", out, re.M) is not None and "LEGACY" not in out, out)
    rc, out = sudo("sh -c 'd=$(mktemp -d) && cd $d && lsinitcpio -x /boot/initramfs-linux.img && cat etc/crypttab; cd /; rm -rf $d'")
    ok &= check("the initramfs carries the root crypttab line", re.search(r"^root\s+UUID=", out, re.M) is not None, out)
    return ok


def check_migrations(s, sudo):
    ok = True
    rc, out = sudo("cat /var/lib/osmium/migrations/system; test -s /etc/osmium/boot.conf && echo CONF")
    ok &= check("system migration 0001 ran (pacman hook) and made /etc/osmium/boot.conf",
                "0001-etc-osmium" in out and "CONF" in out, out)
    for _ in range(30):
        rc, out = s.run("systemctl --user show -P ActiveState osmium-migrate.service")
        if out.strip() in ("active", "failed"):
            break
        time.sleep(2)
    rc, out = s.run("systemctl --user show -P ActiveState,Result osmium-migrate.service; "
                    "cat ~/.local/state/osmium/migrations; test -s ~/.config/osmium/README && echo README")
    ok &= check("user migration 0001 ran at login and is recorded in the home",
                "0001-config-dir" in out and "README" in out and "success" in out, out)
    rc, out = s.run("grep -x 0002-starship-config ~/.local/state/osmium/migrations; "
                    "cmp ~/.config/starship.toml /etc/skel/.config/starship.toml && echo SAME")
    ok &= check("the account has Osmium's Starship configuration (migration 0002 recorded)",
                "0002-starship-config" in out and "SAME" in out, out)
    return ok


def check_quiet_boot(s, sudo):
    """The boot shows Plymouth's Osmium splash instead of messages, and
    Plymouth has handed over by the time anyone logs in."""
    ok = True
    rc, out = s.run("cat /proc/cmdline")
    words = out.split()
    ok &= check("the kernel command line has quiet and splash", "quiet" in words and "splash" in words, out)
    rc, out = s.run("plymouth-set-default-theme")
    ok &= check("Plymouth's theme is osmium", out.strip().splitlines()[-1:] == ["osmium"], out)
    rc, out = sudo("lsinitcpio /boot/initramfs-linux.img | grep -E 'plymouthd$|themes/osmium/(osmium.plymouth|watermark.png)$'")
    ok &= check("the initramfs has Plymouth and the osmium theme",
                all(f in out for f in ("plymouthd", "osmium.plymouth", "watermark.png")), out)
    rc, out = s.run("systemctl show -P ExecStart plymouth-quit.service; pgrep -x plymouthd || echo NOPLYMOUTH")
    ok &= check("Plymouth quit keeping the splash for the greeter", "--retain-splash" in out and "NOPLYMOUTH" in out, out)
    return ok


def check_fish(s):
    """Interactive fish gets osmium-base's vendor configuration, and the
    terminal tools osmium-apps brings are there."""
    ok = True
    rc, out = s.run("TERM=xterm-256color fish -i -c 'functions fish_prompt | string match -q \"*starship*\"; and echo STARSHIP; "
                    "functions -q z; and echo ZOXIDE; bind | string match -q \"*fzf*\"; and echo FZF; "
                    "echo \"GREETING[$fish_greeting]\"' </dev/null 2>&1")
    ok &= check("interactive fish has the Starship prompt, zoxide, fzf's key bindings and no greeting",
                all(w in out for w in ("STARSHIP", "ZOXIDE", "FZF", "GREETING[]")), out)
    tools = "fastfetch btop nvtop yazi lazygit eza bat fd rg fzf zoxide tldr duf dust"
    rc, out = s.run(f"for t in {tools}; do command -v $t >/dev/null || echo MISSING $t; done")
    ok &= check("the terminal tools are installed", rc == 0 and "MISSING" not in out, out)
    return ok


def prepare_snapshot_boot(s, sudo, record):
    """Leave a marker on / that no snapshot has, then ask Limine (through
    the Boot Loader Interface's one-shot entry) to boot the newest
    snapshot entry next time. Writes the snapshot number to record."""
    ok = True
    rc, conf = sudo("cat /boot/limine.conf")
    titles = re.findall(r"^//((\d+)  .*)$", conf, re.M)
    ok &= check("snapshot entries to boot", len(titles) > 0, conf)
    if not titles:
        return ok
    title, num = titles[0]
    rc, out = sudo("touch /etc/osmium-after-snapshot && sync")
    ok &= check("marker written to / after the snapshot", rc == 0, out)
    # Limine names entries by path; take its own spelling if it exports
    # the list (LoaderEntries).
    rc, out = s.run("bootctl list --json=short --no-pager 2>/dev/null | head -c 20000")
    entry_id = "Snapshots/" + title
    m = re.search(r'"id":"([^"]*' + re.escape(title) + r')"', out)
    if m:
        entry_id = m.group(1)
    print("one-shot entry:", entry_id)
    rc, out = sudo(f"bootctl set-oneshot '{entry_id}'")
    ok &= check("one-shot boot entry set for the snapshot", rc == 0, out)
    with open(record, "w") as f:
        f.write(f"{num}\n")
    return ok


def check_snapshot_boot(s, sudo, num):
    ok = True
    rc, out = s.run("cat /proc/cmdline")
    print(out.strip())
    ok &= check(f"booted snapshot {num} (rootflags subvol=/@snapshots/{num}/snapshot, volatile overlay)",
                f"subvol=/@snapshots/{num}/snapshot" in out and "systemd.volatile=overlay" in out, out)
    rc, out = s.run("findmnt -no FSTYPE /; test -e /etc/osmium-after-snapshot && echo MARKER")
    ok &= check("/ is an overlay over the snapshot", out.split()[0] == "overlay" if out.split() else False, out)
    ok &= check("/ is the snapshot's content (the later marker is absent)", "MARKER" not in out, out)
    rc, out = sudo("touch /etc/osmium-snapshot-write && echo WROTE")
    ok &= check("the snapshot boot is writable (changes go to tmpfs)", "WROTE" in out, out)
    rc, out = s.run("systemctl --failed --no-legend --plain | tee /dev/stderr | wc -l")
    count = re.search(r"(\d+)\s*$", out)
    ok &= check("no failed units in the snapshot boot", count is not None and count.group(1) == "0", out)
    return ok


def check_kernel_update(s, sudo):
    """Reinstall the kernel: snap-pac must snapshot around it, mkinitcpio
    must run our post hook (not sbctl's) and pacman our hook."""
    ok = True
    rc, before = sudo("snapper --no-headers -c root list --columns number")
    rc, out = sudo("pacman -S --noconfirm linux 2>&1", timeout=600)
    print(out[-3000:])
    ok &= check("pacman reinstalls the kernel", rc == 0, out[-2000:])
    ok &= check("mkinitcpio ran the osmium-boot post hook", "Running post hook: [zz-osmium-boot]" in out, out[-2000:])
    ok &= check("osmium-boot's post hook ran after sbctl's (it hashes the final kernel)",
                "Running post hook: [sbctl]" not in out
                or out.index("Running post hook: [sbctl]") < out.index("Running post hook: [zz-osmium-boot]"), out[-2000:])
    ok &= check("mkinitcpio does not warn about crypttab.initramfs", "crypttab.initramfs is deprecated" not in out, out[-2000:])
    ok &= check("pacman ran the osmium-boot hook", "Updating Limine snapshot entries" in out, out[-2000:])
    rc, after = sudo("snapper --no-headers -c root list --columns number")
    ok &= check("snap-pac took pre and post snapshots",
                len(after.split()) >= len(before.split()) + 2, before + " -> " + after)
    ok &= check_boot_chain(s, sudo)
    return ok


def login(s, user, password):
    """Log in on the serial console's login prompt; True on a shell."""
    s.expect([r"login:"], 60)
    s.line(user)
    s.expect([r"[Pp]assword:"], 60)
    s.line(password)
    try:
        shell_after_login(s, 180)
    except Exception:  # noqa: BLE001
        return False
    return True


def shell_after_login(s, timeout):
    """Wait for the login shell after the password, and return it ($SHELL).
    Osmium's accounts log in to fish with a Starship prompt, which no
    pattern matches reliably, so this asks the shell to print a marker
    (the same in fish and sh) until it answers. Then it switches to bash,
    which the checks' commands are written for. fish first asks the
    terminal what it supports and waits up to 10 s for answers the serial
    console never gives; text typed meanwhile can arrive mangled (a lone
    quote leaves every later try inside a string). So this waits for
    fish's prompt (its OSC 133 prompt mark, after the queries) before the
    first try, and starts each retry with Ctrl+C, which clears the line;
    never before the shell is up, where it could cut the login short."""
    deadline = time.monotonic() + timeout
    try:
        s.expect([r"\]133;A"], 60, fail=[r"Login incorrect"])
    except TimeoutError:
        pass  # a shell without the mark; the tries below still find it
    first = True
    while True:
        if not first:
            s.send("\x03")
            time.sleep(0.5)
        first = False
        s.line("printf 'OSM-%s-SHELL\\n' \"$SHELL\"")
        try:
            _, m = s.expect([r"OSM-(/\S*)-SHELL"], 10, fail=[r"Login incorrect"])
            break
        except TimeoutError:
            if time.monotonic() > deadline:
                raise
    shell = m.group(1)
    time.sleep(2)  # answers to the retries above
    s.line("exec bash")
    s.expect([r"\][$#] ?$"], 60)
    s.line("export TERM=dumb SYSTEMD_PAGER= SYSTEMD_COLORS=0 PAGER=cat; stty -echo")
    time.sleep(1)
    return shell


def change_password(s, user, old, new):
    """homectl passwd as root, with both passwords in homectl's
    environment. They reach the root shell on stdin, after sudo's own
    password line, so neither sudo's log nor any command line has them.
    -k makes sudo read its password even with cached credentials."""
    return s.run(f"printf '%s\\n%s\\n%s\\n' '{old}' '{old}' '{new}' | sudo -k -S -p '' "
                 f"sh -c 'read -r o; read -r n; PASSWORD=$o NEWPASSWORD=$n homectl passwd {user}' 2>&1", 180)


def check_passwd(s, user, old, new):
    """Change the password on the installed system, which re-signs the
    record with the signing key the installer copied, log in again with
    the new one, and change it back."""
    ok = True
    rc, out = change_password(s, user, old, new)
    ok &= check("homectl passwd works on the installed system", rc == 0, out)
    if rc != 0:
        return ok
    s.line("exit")
    ok &= check("console login with the new password", login(s, user, new))
    rc, out = s.run(f"homectl inspect {user} --no-pager | grep -E 'State|Local Sig|Passwords'")
    ok &= check("the re-signed record is still trusted", re.search(r"Local Sig\.:\s*yes", out) is not None, out)
    rc, out = change_password(s, user, new, old)
    ok &= check("homectl passwd changes it back", rc == 0, out)
    return ok


def check_no_password(s, sudo, passwords):
    """No file on the installed system's disk (outside the encrypted
    home) holds a password. The patterns go in a file on tmpfs, so the
    grep command line logged by sudo does not contain them."""
    pats = "\\n".join(passwords)
    rc, out = s.run(f"printf '{pats}\\n' > /tmp/osm-pat && chmod 600 /tmp/osm-pat && echo OK")
    dirs = "/boot /etc /usr /var /root /opt /srv /.snapshots"
    rc, out = sudo(f"sh -c 'grep -r -l -s -F -f /tmp/osm-pat {dirs}; echo GREP-RC=$?; rm -f /tmp/osm-pat'", timeout=1200)
    print(out.strip())
    return check("no password in any file on the system disk (outside the encrypted home)",
                 "GREP-RC=1" in out, out)


def busy(png):
    """True if the screendump shows more than a blank or text-mode screen:
    many distinct colours (a wallpaper, a rendered UI)."""
    try:
        from PIL import Image
    except ImportError:
        return True
    with Image.open(png) as im:
        colours = im.convert("RGB").resize((320, 200)).getcolors(maxcolors=100000)
    return colours is None or len(colours) > 200


def same_screen(a, b):
    """True if two screendumps look alike (the clock may have ticked)."""
    from PIL import Image, ImageChops
    with Image.open(a) as ia, Image.open(b) as ib:
        diff = ImageChops.difference(ia.convert("L").resize((192, 108)), ib.convert("L").resize((192, 108)))
        return sum(diff.getdata()) / (192 * 108) < 6


def shot(q, shots, name):
    path = f"{shots}/{name}.png"
    q.screendump(path)
    print(f"screendump: {path}")
    return path


def greeter_field(path):
    """What the greeter's login field is: "entry" (a text field, with its
    coloured badge and keyboard button) or "picker" (DMS's user list)."""
    from PIL import Image
    im = Image.open(path).convert("RGB")
    badge, kbd = im.getpixel((860, 532)), im.getpixel((1100, 540))
    return "entry" if sum(badge) > 150 and sum(kbd) > 200 else "picker"


def greeter_login(s, q, shots, user, password, remembered=False, timeout=300):
    """Wait for DMS's greeter to draw, then log in through it with the
    keyboard, as a person would."""
    from qmp import char_combo
    deadline = time.monotonic() + timeout
    while True:
        p = shot(q, shots, "greeter")
        if busy(p):
            break
        if time.monotonic() > deadline:
            return check("the greeter is on screen", False, "the screen stayed blank")
        time.sleep(5)
    # Let it finish its intro animation and focus its input.
    time.sleep(10)
    shot(q, shots, "greeter")
    check("the greeter is on screen", True)

    def typ(text):
        for c in text:
            q.keys(char_combo(c))
            time.sleep(0.08)
    # The installer (or, for an account made at the first boot's prompt,
    # osmium-greeter-members) makes the greeter remember the account, so
    # it asks for the password straight away: a text field, never the
    # greeter's mouse-only user picker. Keyboard only from here.
    if remembered:
        check("the greeter asks for the password, not a pick from its user list",
              greeter_field(shot(q, shots, "greeter")) == "entry")
    else:
        typ(user)
        q.keys("ret")
        time.sleep(3)
        shot(q, shots, "greeter-user")
    before = shot(q, shots, "greeter-password")
    for attempt in range(3):
        typ(password)
        q.keys("ret")
        # Logged in once the screen stops looking like the password prompt
        # (a key the busy greeter drops fails the login and clears the field).
        for _ in range(12):
            time.sleep(5)
            if not same_screen(before, shot(q, shots, "after-password")):
                return True
        print(f"the greeter still asks for the password (attempt {attempt + 1})")
    return True


THEMED_FILES = {
    "GTK 3 (DMS's adw-gtk3 copy)": "~/.local/share/themes/adw-gtk3-dark/gtk-3.0/gtk-dark.css",
    "GTK 4 (dank-colors.css)": "~/.config/gtk-4.0/dank-colors.css",
    "Qt (qt6ct matugen.conf)": "~/.config/qt6ct/colors/matugen.conf",
    "Ghostty (dankcolors)": "~/.config/ghostty/themes/dankcolors",
    "Hyprland borders (dms/colors.lua)": "~/.config/hypr/dms/colors.lua",
    "Firefox (system theme: GTK 3)": "~/.local/share/themes/adw-gtk3-dark/gtk-3.0/gtk.css",
    "the greeter (its slot for this user)": "/var/cache/dms-greeter/users/$(id -un)/colors.json",
}


def ux_tour(s, sudo, q, shots, user, password, uid, env, hypr):
    """One look across the desktop: the shell and every kind of app take
    their colours from DMS's matugen palette. Screendumps of each, then the
    wallpaper changes to one of another hue and everything is shown again,
    then the greeter after logging out."""
    from qmp import char_combo
    ok = True

    def typ(text):
        for c in text:
            q.keys(char_combo(c))
            time.sleep(0.08)

    def clients():
        return s.run(f"{hypr} clients | grep -E '^\\s*class:' ")[1]

    def close_all():
        for _ in range(8):
            if "class:" not in clients():
                return
            q.keys("meta_l-q")
            time.sleep(1.5)
        # Something asked a question (unsaved changes): end it.
        s.run(f"{hypr} clients -j | jq -r '.[].pid' | xargs -r kill")
        time.sleep(2)

    def app(cmd, cls, name, wait=40):
        # As the launcher starts apps: in the user manager, with the
        # session environment Hyprland exported to it.
        unit = f"osmium-tour-{name}-{int(time.time())}"
        s.run(f"{env} systemd-run --user --collect --quiet --unit={unit} {cmd}")
        out = ""
        for _ in range(wait // 2):
            time.sleep(2)
            out = clients()
            if cls in out:
                break
        time.sleep(3)
        shot(q, shots, name)
        if cls not in out:
            print(f"clients:\n{out.strip()}")
            print(s.run(f"journalctl --user -u {unit} -n 30 --no-pager -o cat")[1].strip())
        return cls in out

    def sums():
        cmd = "; ".join(f"echo \"{k}=$(md5sum < {v} 2>/dev/null | cut -c1-12)\"" for k, v in THEMED_FILES.items())
        return dict(l.split("=", 1) for l in s.run(cmd)[1].splitlines() if "=" in l)

    # The theming DMS's "Apply GTK/Qt colors" buttons would set up is in
    # place without anyone pressing them.
    rc, out = s.run("cat ~/.local/share/themes/adw-gtk3-dark/.dms-copy; grep -c 'BEGIN DMS OVERRIDE' ~/.local/share/themes/adw-gtk3-dark/gtk-3.0/gtk-dark.css; "
                    "grep -c dank-colors ~/.config/gtk-4.0/gtk.css; grep color_scheme_path ~/.config/qt6ct/qt6ct.conf")
    print(out.strip())
    ok &= check("GTK 3: DMS's adw-gtk3 copy exists and carries the matugen colours",
                "sha256=" in out and re.search(r"^[1-9]", out.split("sha256=")[-1].split("\n", 1)[-1].strip(), re.M) is not None, out)
    ok &= check("Qt: qt6ct reads DMS's matugen palette", "qt6ct/colors/matugen.conf" in out, out)
    rc, out = s.run("for k in gtk-theme icon-theme cursor-theme cursor-size color-scheme font-name monospace-font-name; do "
                    "echo $k=$(gsettings get org.gnome.desktop.interface $k); done; gsettings get org.gnome.desktop.wm.preferences button-layout")
    print(out.strip())
    ok &= check("GTK settings: adw-gtk3-dark, dark, Adwaita icons and cursor 24, Noto Sans and JetBrains Mono",
                all(x in out for x in ["gtk-theme='adw-gtk3-dark'", "color-scheme='prefer-dark'", "icon-theme='Adwaita'",
                                       "cursor-theme='Adwaita'", "cursor-size=24", "Noto Sans", "JetBrainsMono"]), out)
    rc, out = s.run(f"{env} busctl --user call org.freedesktop.portal.Desktop /org/freedesktop/portal/desktop "
                    "org.freedesktop.portal.Settings ReadOne ss org.freedesktop.appearance color-scheme")
    ok &= check("the portal tells apps to be dark (color-scheme 1)", re.search(r"u 1\b", out) is not None, out)
    rc, out = s.run("id -nG")
    ok &= check("the user is in the greeter group (publishes the theme to the login screen)", "greeter" in out.split(), out)
    rc, out = s.run("pacman -Q gtk4 libadwaita gnome-text-editor adwaita-icon-theme nautilus; "
                    "grep -nE 'accent|window_bg_color|headerbar_bg|view_bg' ~/.config/gtk-4.0/dank-colors.css | head -n 20; "
                    "cat ~/.config/gtk-4.0/gtk.css; gsettings get org.gnome.desktop.interface accent-color; "
                    "gsettings list-recursively org.gnome.TextEditor | grep -E 'recolor|style-scheme|font'; "
                    "ls /usr/share/icons/Adwaita/scalable/places/ | grep -c folder; grep -lE 'accent' /usr/share/icons/Adwaita/scalable/places/folder*.svg | head -n 3; "
                    "systemctl --user show-environment | grep -E 'GTK|DMS|QT|LIBGL'")
    print("gtk details:\n" + out.strip())
    rc, out = s.run("pacman -Q firefox; bsdtar -xOf /usr/lib/firefox/browser/omni.ja defaults/preferences/firefox.js 2>/dev/null | grep -nE 'native-theme|toolbar-theme'; "
                    "bsdtar -xOf /usr/lib/firefox/omni.ja greprefs.js 2>/dev/null | grep -nE 'native-theme'; grep -aoE 'browser\\.theme\\.native[a-z-]*' /usr/lib/firefox/libxul.so | sort -u")
    print("firefox theme prefs:\n" + out.strip())
    rc, out = s.run(f"{env} timeout 90 dms doctor 2>&1 | sed 's/\\x1b\\[[0-9;]*m//g' | tail -n 70", 120)
    print("dms doctor:\n" + out.strip())

    def round_(tag):
        close_all()
        q.keys("meta_l-spc")
        time.sleep(4)
        shot(q, shots, f"{tag}-launcher")
        q.keys("esc")
        time.sleep(2)
        r = True
        r &= check(f"{tag}: Nautilus opens", app("nautilus --new-window", "org.gnome.Nautilus", f"{tag}-nautilus"))
        q.keys("meta_l-q"); time.sleep(2)
        pdf = s.run("ls /usr/share/cups/data/default-testpage.pdf 2>/dev/null || find /usr/share -name '*.pdf' 2>/dev/null | head -n1")[1].strip().splitlines()
        pdf = pdf[-1] if pdf else ""
        r &= check(f"{tag}: Papers opens a PDF", app(f"papers {pdf}", "org.gnome.Papers", f"{tag}-papers"), pdf)
        q.keys("meta_l-q"); time.sleep(2)
        r &= check(f"{tag}: Text Editor opens", app("gnome-text-editor /etc/os-release", "org.gnome.TextEditor", f"{tag}-text-editor"))
        q.keys("meta_l-q"); time.sleep(2)
        close_all()
        r &= check(f"{tag}: Qt (qt6ct) opens", app("qt6ct", "qt6ct", f"{tag}-qt6ct"))
        q.keys("meta_l-q"); time.sleep(2)
        close_all()
        r &= check(f"{tag}: Ghostty opens", app("ghostty", "com.mitchellh.ghostty", f"{tag}-ghostty"))
        typ("ls --color /usr/share\n")
        time.sleep(6)  # software rendering in the VM is slow
        shot(q, shots, f"{tag}-ghostty")
        q.keys("meta_l-q"); time.sleep(2)
        close_all()
        # A polkit question, as any app would ask it: DMS's agent answers.
        unit = f"osmium-tour-pkexec-{tag}"
        s.run(f"{env} systemd-run --user --collect --quiet --unit={unit} pkexec /usr/bin/true")
        time.sleep(6)
        shot(q, shots, f"{tag}-polkit")
        typ(password)
        q.keys("ret")
        time.sleep(6)
        out = s.run(f"journalctl -b --no-pager -o cat -t pkexec | tail -n 3")[1]
        r &= check(f"{tag}: DMS's polkit agent asked and the password was accepted",
                   out.count("COMMAND=/usr/bin/true") >= (1 if tag == "blue" else 2), out)
        r &= check(f"{tag}: Firefox opens", app("firefox", "firefox", f"{tag}-firefox", 90))
        time.sleep(10)
        shot(q, shots, f"{tag}-firefox")
        q.keys("ctrl-o")
        time.sleep(6)
        shot(q, shots, f"{tag}-firefox-file-chooser")
        out = clients()
        r &= check(f"{tag}: Firefox's file chooser is the portal's GTK one", "xdg-desktop-portal-gtk" in out, out)
        q.keys("esc"); time.sleep(2)
        q.keys("ctrl-q"); time.sleep(4)
        s.run(f"{env} notify-send -a Osmium 'Osmium' 'Notifications come from DMS and wear its colours.'")
        time.sleep(2)
        shot(q, shots, f"{tag}-notification")
        time.sleep(6)
        s.run(f"{env} dms ipc call lock lock")
        time.sleep(5)
        shot(q, shots, f"{tag}-lock")
        typ(password)
        q.keys("ret")
        time.sleep(6)
        return r

    before = sums()
    ok &= round_("blue")
    # Windows already open when the wallpaper changes: GTK 4 (4.22 and
    # later) and Ghostty restyle in place.
    close_all()
    app("nautilus --new-window", "org.gnome.Nautilus", "live-before")
    app("ghostty", "com.mitchellh.ghostty", "live-before")
    rc, out = s.run(f"{env} dms ipc call wallpaper set /usr/share/backgrounds/osmium/osmium-ember.jpg")
    print(out.strip())
    time.sleep(25)  # matugen, the templates, the GTK patch, the greeter slot
    shot(q, shots, "live-after")
    after = sums()
    print(f"palette files before: {before}\npalette files after:  {after}")
    for k in THEMED_FILES:
        ok &= check(f"wallpaper change: {k} took the new palette", before.get(k) and after.get(k) and before[k] != after[k], f"{before.get(k)} -> {after.get(k)}")
    ok &= round_("ember")

    # Log out: the greeter now shows this user's wallpaper and palette.
    rc, out = s.run("loginctl list-sessions --no-legend | awk '$3==\"" + user + "\" && $4==\"seat0\" {print $1}'")
    sid = out.strip().splitlines()[-1] if out.strip() else ""
    if sid:
        s.run(f"loginctl terminate-session {sid}")
        time.sleep(25)
        shot(q, shots, "greeter-after-logout")
        out = s.run("cat /var/cache/dms-greeter/.local/state/memory.json")[1]
        ok &= check("the greeter remembers the user (and so shows their palette)",
                    f'"lastSuccessfulUser": "{user}"' in out, out)
    return ok


# A Writer document in Office's fonts, flat ODF so it fits on one line.
OFFICE_FODT = (
    '<?xml version="1.0"?><office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" '
    'xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" '
    'xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0" office:version="1.3" '
    'office:mimetype="application/vnd.oasis.opendocument.text"><office:automatic-styles>'
    + "".join(f'<style:style style:name="{f}" style:family="paragraph"><style:text-properties fo:font-family="{f}"/></style:style>'
              for f in ("Calibri", "Cambria", "Arial"))
    + "</office:automatic-styles><office:body><office:text>"
    + "".join(f'<text:p text:style-name="{f}">Osmium office check in {f}.</text:p>' for f in ("Calibri", "Cambria", "Arial"))
    + "</office:text></office:body></office:document>"
)


def check_office(s, q, shots, env, hypr):
    """LibreOffice: Office documents convert with their fonts, and Writer
    opens in the session through the GTK 3 VCL plugin (adw-gtk3, dark mode)
    with a dark icon theme and no Tip of the Day."""
    ok = True
    rc, out = s.run("pacman -Q libreoffice-fresh hunspell-en_us hyphen-en ttf-liberation ttf-carlito ttf-caladea")
    ok &= check("office: LibreOffice Fresh, en_US spelling and hyphenation, Liberation, Carlito and Caladea are installed", rc == 0, out)
    rc, out = s.run("for f in Arial 'Times New Roman' 'Courier New' Calibri Cambria; do fc-match \"$f\"; done")
    ok &= check("office: Arial, Times New Roman, Courier New, Calibri and Cambria resolve to metric-compatible fonts",
                all(f'"{x}"' in out for x in ("Liberation Sans", "Liberation Serif", "Liberation Mono", "Carlito", "Caladea")), out)

    # Headless, in a throwaway profile: .fodt to .docx to PDF.
    lo = "soffice -env:UserInstallation=file:///tmp/osm-office/profile --headless"
    rc, out = s.run(f"rm -rf /tmp/osm-office && mkdir -p /tmp/osm-office && cd /tmp/osm-office && printf '%s' '{OFFICE_FODT}' > check.fodt && "
                    f"timeout 180 {lo} --convert-to docx check.fodt && timeout 180 {lo} --convert-to pdf check.docx && "
                    "pdffonts check.pdf && pdftotext check.pdf - ; cd", 420)
    print(out.strip())
    ok &= check("office: soffice converts .fodt to .docx to PDF, in Carlito, Caladea and Liberation Sans",
                all(x in out for x in ("Carlito", "Caladea", "LiberationSans", "Osmium office check in Calibri.")), out)

    # LibreOffice's windows: Writer's (libreoffice-writer) and its dialogs (soffice).
    windows = f"{hypr} clients -j | jq -r '.[] | select(.class | test(\"^(libreoffice|soffice)\")) | \"\\(.pid) \\(.class) \\(.title)\"'"

    def writer(name):
        """Start Writer as the launcher would; its windows once settled."""
        s.run(f"{env} systemd-run --user --collect --quiet --unit=osmium-tour-{name}-{int(time.time())} libreoffice --writer")
        out = ""
        for _ in range(45):
            time.sleep(2)
            out = s.run(windows)[1].strip()
            if "libreoffice-writer" in out:
                break
        time.sleep(8)  # dialogs open after the document window
        shot(q, shots, name)
        out = s.run(windows)[1].strip()
        print(f"LibreOffice windows:\n{out}")
        return out

    def close(pid):
        for _ in range(10):
            if s.run(f"test -d /proc/{pid}")[0] != 0:
                return
            q.keys("meta_l-q")
            time.sleep(3)
        s.run(f"kill {pid}")
        time.sleep(3)

    # The first start shows LibreOffice's one-time Welcome dialog (user
    # interface and appearance choices) over the document.
    out = writer("writer")
    ok &= check("office: Writer opens (class libreoffice-writer)", "libreoffice-writer" in out,
                out or s.run(f"{hypr} clients | grep -E 'class:|title:'")[1])
    pid = out.split()[0] if out else "0"
    rc, out = s.run(f"grep -o 'libvclplug_[a-z0-9]*lo.so' /proc/{pid}/maps | sort -u; "
                    f"ls -l /proc/{pid}/fd | awk '/images_/ {{print $9, $NF}}' | sort -n")
    print(out.strip())
    ok &= check("office: Writer runs on the GTK 3 VCL plugin", out.split()[:1] == ["libvclplug_gtk3lo.so"], out)
    # The theme LibreOffice picked is the first icon archive it opened;
    # the rest are its fallbacks.
    first = re.search(r"images_\w+\.zip", out)
    print(f"icon theme: {first.group(0) if first else None}")
    ok &= check("office: Writer picked a dark icon theme by itself", first is not None and first.group(0).endswith("_dark.zip"), out)
    close(pid)

    out = writer("writer-again")
    rc, tip = s.run("grep -c LastTipOfTheDayShown ~/.config/libreoffice/4/user/registrymodifications.xcu")
    ok &= check("office: the next start shows the document alone (no Tip of the Day)",
                len(out.splitlines()) == 1 and "libreoffice-writer" in out and tip.strip().endswith("0"), f"{out}\n{tip}")
    close(out.split()[0] if out else "0")
    return ok


GTK_APPS = {
    "resources": "org.gnome.Resources", "mission-center": "io.missioncenter.MissionCenter",
    "baobab": "org.gnome.baobab", "seahorse": "org.gnome.seahorse.Application",
    "secrets": "org.gnome.World.Secrets", "simple-scan": "org.gnome.SimpleScan",
    "snapshot": "org.gnome.Snapshot", "decibels": "org.gnome.Decibels", "amberol": "io.bassi.Amberol",
    "shortwave": "de.haeckerfelix.Shortwave", "gnome-sound-recorder": "org.gnome.SoundRecorder",
    "gnome-characters": "org.gnome.Characters", "gnome-font-viewer": "org.gnome.font-viewer",
    "gnome-clocks": "org.gnome.clocks", "impression": "io.gitlab.adhami3310.Impression",
    "pika-backup": "org.gnome.World.PikaBackup", "flatseal": "com.github.tchx84.Flatseal",
    "warehouse": "io.github.flattool.Warehouse", "newsflash": "io.gitlab.news_flash.NewsFlash",
    "fragments": "de.haeckerfelix.Fragments", "apostrophe": "org.gnome.gitlab.somas.Apostrophe",
    "eyedropper": "com.github.finefindus.eyedropper", "video-trimmer": "org.gnome.gitlab.YaLTeR.VideoTrimmer",
    "gnome-connections": "org.gnome.Connections", "dconf-editor": "ca.desrt.dconf-editor",
}


def check_gtk_apps(s, q, shots, env, hypr):
    """The GTK 4 apps are installed with their launcher entries, and one of
    them (Resources) opens in the session; gvfs can find Windows-style
    network shares."""
    ok = True
    rc, out = s.run("pacman -Q " + " ".join(GTK_APPS) + " gvfs-wsdd")
    ok &= check("GTK apps and gvfs-wsdd are installed", rc == 0, out)
    files = " ".join(f"/usr/share/applications/{d}.desktop" for d in GTK_APPS.values())
    rc, out = s.run(f"ls {files} 2>&1 >/dev/null | head")
    ok &= check("every GTK app has its launcher entry", rc == 0 and out.strip() == "", out)
    s.run(f"{env} systemd-run --user --collect --quiet --unit=osmium-tour-resources-{int(time.time())} resources")
    out = ""
    for _ in range(30):
        time.sleep(2)
        out = s.run(f"{hypr} clients -j | jq -r '.[] | select(.class == \"org.gnome.Resources\") | .pid'")[1].strip()
        if out:
            break
    shot(q, shots, "resources")
    ok &= check("Resources opens (class org.gnome.Resources)", out != "", s.run(f"{hypr} clients | grep -E 'class:|title:'")[1])
    if out:
        pid = out.split()[0]
        for _ in range(5):
            if s.run(f"test -d /proc/{pid}")[0] != 0:
                break
            q.keys("meta_l-q")
            time.sleep(3)
    return ok


def check_upstream_apps(s, q, shots, env, hypr):
    """Penguin Mail and EncomPlayer, the upstream apps [osmium] builds from
    release source: installed, EncomPlayer reports the packaged version,
    and Penguin Mail opens a window in the session."""
    ok = True
    rc, out = s.run("pacman -Q penguin-mail encomplayer; encomplayer --version | cat; "
                    "ls /usr/share/applications/io.github.c9dev.PenguinMail.desktop")
    print(out.strip())
    ver = re.search(r"^encomplayer (\S+)-\d+$", out, re.M)
    ok &= check("Penguin Mail and EncomPlayer are installed, with Penguin Mail's desktop file", rc == 0, out)
    ok &= check("encomplayer --version reports the packaged version",
                ver is not None and re.search(rf"^encomplayer v{re.escape(ver.group(1))}$", out, re.M) is not None, out)
    cls = "io.github.c9dev.PenguinMail"
    unit = f"osmium-tour-penguin-mail-{int(time.time())}"
    s.run(f"{env} systemd-run --user --collect --quiet --unit={unit} penguin-mail")
    out = ""
    for _ in range(45):  # WebKit's first start in software rendering is slow
        time.sleep(2)
        out = s.run(f"{hypr} clients | grep -E '^\\s*class:'")[1]
        if cls in out:
            break
    time.sleep(3)
    shot(q, shots, "penguin-mail")
    ok &= check("Penguin Mail opens a window", cls in out, out)
    if cls not in out:
        print(s.run(f"journalctl --user -u {unit} -n 30 --no-pager -o cat")[1].strip())
    # It may stay in the tray after its window closes; end the whole unit.
    q.keys("meta_l-q")
    time.sleep(2)
    s.run(f"{env} systemctl --user stop {unit}")
    time.sleep(2)
    out = s.run(f"{hypr} clients | grep -E '^\\s*class:'")[1]
    ok &= check("Penguin Mail closes", cls not in out, out)
    return ok


def check_desktop(s, sudo, q, shots, user, password):
    """The graphical session: Hyprland and DMS run for the user in the homed
    home, the keyring is unlocked, portals, PipeWire, fonts, printing."""
    ok = True
    uid = s.run(f"id -u {user}")[1].strip().splitlines()[-1]
    env = f"XDG_RUNTIME_DIR=/run/user/{uid} DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/{uid}/bus"
    for _ in range(60):
        rc, out = s.run("loginctl list-sessions --no-legend; loginctl show-session -p Type -p Desktop -p Service -p TTY $(loginctl list-sessions --no-legend | awk '$3==\"" + user + "\" {print $1}')")
        if "Type=wayland" in out:
            break
        time.sleep(3)
    print(out.strip())
    ok &= check("greetd started a Wayland session for the user", "Type=wayland" in out and "Service=greetd" in out, out)
    rc, out = s.run(f"pgrep -u {user} -a Hyprland; pgrep -u {user} -af 'dms run|quickshell|qs '")
    print(out.strip())
    ok &= check("Hyprland runs as the user", re.search(r"\bHyprland\b", out) is not None, out)
    for _ in range(40):
        rc, out = s.run(f"{env} systemctl --user is-active dms.service")
        if out.strip().endswith("active") and "inactive" not in out:
            break
        time.sleep(3)
    ok &= check("DankMaterialShell (dms.service) is active", out.strip().endswith("active") and "inactive" not in out, out)
    hypr = f"{env} HYPRLAND_INSTANCE_SIGNATURE=$(ls /run/user/{uid}/hypr | head -n1) hyprctl"
    rc, out = s.run(f"{hypr} version | head -n3; {hypr} monitors | head -n3; {hypr} configerrors")
    print(out.strip())
    ok &= check("hyprctl reaches the user's Hyprland", rc == 0 and "Hyprland" in out and "Monitor" in out, out)
    ok &= check("Hyprland reports no config errors", "rror" not in out.split("Monitor", 1)[-1].split("\n", 3)[-1] or "no errors" in out.lower(), out)
    # The config as a new account has it on its first login, before DMS
    # has written ~/.config/hypr/dms: Hyprland must find no errors in it
    # (a failed require would show the error bar and skip the rest).
    rc, out = s.run("rm -rf /tmp/osm-hy && cp -a ~/.config/hypr /tmp/osm-hy && rm -rf /tmp/osm-hy/dms && "
                    "Hyprland --verify-config -c /tmp/osm-hy/hyprland.lua 2>&1 | sed -n '/Config parsing result/,$p'; rm -rf /tmp/osm-hy")
    ok &= check("Hyprland's config has no errors before DMS writes its files (first login)",
                "config ok" in out, out)
    rc, out = s.run("grep -c '^palette = ' ~/.config/ghostty/themes/dankcolors /etc/skel/.config/ghostty/themes/dankcolors; "
                    "grep -x 1002-ghostty-theme ~/.local/state/osmium/migrations")
    ok &= check("Ghostty has a dankcolors theme from the start (skel and migration 1002)",
                out.count(":16") == 2 and "1002-ghostty-theme" in out, out)
    rc, out = s.run(f"{hypr} layers | grep -c 'namespace: dms' ; {hypr} layers | grep -o 'namespace: [a-z:-]*' | sort -u | head -20")
    print(out.strip())
    ok &= check("DMS draws its bar and wallpaper (layer surfaces)", re.search(r"namespace: dms", out) is not None, out)

    # DMS's optional helpers: khal (calendar events), qt6-imageformats
    # (WebP/TIFF wallpapers), dgop (the monitor CLI DMS themes) and dsearch
    # (launcher file search, a user service).
    # (Arch's dux-gop reports "dgop version dev": its build sets no version.)
    rc, out = s.run("pacman -Q khal qt6-imageformats dux-gop dux-search && dgop version && dgop memory >/dev/null && dsearch version --json")
    print(out.strip())
    ok &= check("khal, qt6-imageformats, dux-gop and dux-search are installed; dgop and dsearch run",
                rc == 0 and all(f"\n{p} " in "\n" + out for p in ["khal", "qt6-imageformats", "dux-gop", "dux-search"])
                and re.search(r"^dgop version ", out, re.M) is not None and '"index_schema"' in out, out)
    for _ in range(20):
        rc, out = s.run(f"{env} systemctl --user is-active dsearch.service; {env} timeout 20 dsearch index status 2>&1 | sed 's/\\x1b\\[[0-9;]*m//g'")
        if out.split()[:1] == ["active"] and "Index Statistics (server)" in out:
            break
        time.sleep(3)
    print(out.strip())
    ok &= check("dsearch.service is active and the dsearch CLI reaches it",
                out.split()[:1] == ["active"] and "Index Statistics (server)" in out, out)
    # A new file is found the way the launcher looks for it: the service's
    # watcher indexes it and `dsearch search` answers.
    s.run("mkdir -p ~/Documents && echo probe > ~/Documents/osmium-dsearch-probe.txt")
    for _ in range(20):
        time.sleep(3)
        rc, out = s.run(f"{env} timeout 20 dsearch search osmium-dsearch-probe --json 2>&1")
        if "Documents/osmium-dsearch-probe.txt" in out:
            break
    ok &= check("dsearch finds a new file in the home (watcher and search)",
                "Documents/osmium-dsearch-probe.txt" in out, out)
    s.run("rm -f ~/Documents/osmium-dsearch-probe.txt")
    # DMS runs its dgop matugen template only when it finds dgop on PATH.
    for _ in range(20):
        rc, out = s.run("test -s ~/.config/dgop/colors.json && head -c 200 ~/.config/dgop/colors.json")
        if rc == 0:
            break
        time.sleep(3)
    ok &= check("DMS found dgop: it wrote dgop's colours (~/.config/dgop/colors.json)", rc == 0, out)
    rc, out = s.run(f"{env} timeout 90 dms doctor --json 2>/dev/null")
    try:
        doctor = {r["name"]: r for r in json.loads(out[out.index("{"):])["results"]}
    except (ValueError, KeyError) as e:
        doctor = {}
        print(f"dms doctor --json: {e}\n{out.strip()[-2000:]}")
    found = {n: (doctor.get(n) or {}).get("status", "absent") + ": " + (doctor.get(n) or {}).get("message", "")
             for n in ["khal", "dux-search", "qt6-imageformats"]}
    print(f"dms doctor: {found}")
    ok &= check("dms doctor finds khal, dux-search (dsearch) and qt6-imageformats",
                all(v.startswith("ok: ") for v in found.values()), str(found))

    rc, out = s.run(f"homectl inspect {user} --no-pager | grep -E 'State|Storage'; findmnt -no SOURCE,FSTYPE /home/{user}")
    ok &= check("the home is the homed LUKS home, active", "luks" in out and "/dev/mapper/home-" in out and "active" in out, out)

    rc, out = s.run(f"{env} timeout 30 sh -c 'printf osmium-secret | secret-tool store --label=osmium-test osmium test && secret-tool lookup osmium test'")
    print(out.strip())
    ok &= check("gnome-keyring is unlocked: secret-tool stores and reads a secret without a prompt", rc == 0 and "osmium-secret" in out, out)
    rc, out = s.run(f"{env} busctl --user get-property org.freedesktop.secrets /org/freedesktop/secrets/collection/login org.freedesktop.Secret.Collection Locked")
    ok &= check("the login keyring is unlocked", "false" in out, out)

    rc, out = s.run(f"{env} timeout 30 busctl --user call org.freedesktop.portal.Desktop /org/freedesktop/portal/desktop "
                    "org.freedesktop.portal.Settings ReadOne ss org.freedesktop.appearance color-scheme; "
                    f"sleep 2; {env} systemctl --user is-active xdg-desktop-portal.service xdg-desktop-portal-hyprland.service xdg-desktop-portal-gtk.service")
    print(out.strip())
    ok &= check("portals are up (xdg-desktop-portal, -hyprland, -gtk)", out.strip().split()[-3:] == ["active"] * 3, out)
    rc, out = s.run(f"{env} systemctl --user is-active pipewire.service pipewire-pulse.service wireplumber.service; {env} timeout 10 wpctl status | head -n 12")
    print(out.strip())
    ok &= check("PipeWire, pipewire-pulse and WirePlumber run", out.split()[:3] == ["active"] * 3, out)

    rc, out = s.run("fc-match emoji; fc-match 'sans-serif:charset=1f600'; fc-match monospace; fc-match sans-serif")
    print(out.strip())
    lines = out.strip().splitlines()
    ok &= check("fonts: emoji resolves to Noto Color Emoji, also as the sans-serif fallback",
                len(lines) >= 4 and "Noto Color Emoji" in lines[-4] and "Noto Color Emoji" in lines[-3], out)
    ok &= check("fonts: monospace is JetBrains Mono Nerd Font, sans-serif Noto Sans",
                "JetBrains" in lines[-2] and "Noto Sans" in lines[-1], out)

    # bluetooth.service only starts with an adapter (the VM has none), so
    # it is checked for being enabled.
    rc, out = s.run("systemctl is-active cups.socket avahi-daemon.service power-profiles-daemon.service greetd.service; "
                    "systemctl is-enabled cups-browsed.service bluetooth.service; systemctl get-default")
    print(out.strip())
    ok &= check("cups (socket), avahi, power-profiles-daemon and greetd are up, cups-browsed and bluetooth enabled; graphical.target is the default",
                out.split()[:6] == ["active"] * 4 + ["enabled"] * 2 and "graphical.target" in out, out)
    rc, out = s.run("grep -E 'pam_gnome_keyring' /etc/pam.d/greetd /etc/pam.d/passwd; grep '^hosts:' /etc/nsswitch.conf")
    ok &= check("PAM and nsswitch migrations applied", out.count("pam_gnome_keyring") == 3 and "mdns_minimal" in out, out)
    rc, out = s.run("echo \"installed: $(pacman -Qq | wc -l) packages, $(du -sh --exclude=/home /usr /etc /var 2>/dev/null | awk '{print $1}' | paste -sd+) (usr+etc+var), "
                    "$(LC_ALL=C pacman -Qi | awk '/^Installed Size/ {s+=$4*($5==\"KiB\"?1/1024:($5==\"GiB\"?1024:1))} END {printf \"%.0f MiB\", s}') by pacman\"")
    print(out.strip().splitlines()[-1] if out.strip() else out)
    rc, out = s.run("cat /var/lib/osmium/presets")
    ok &= check("the preset hook recorded Osmium's rules", "system enable greetd.service" in out and "user enable dms.service" in out, out)
    rc, out = s.run(f"ls -la ~/.config/hypr ~/.config/hypr/osmium/ && readlink ~/.config/hypr/osmium")
    ok &= check("the user's Hyprland config was seeded and links to Osmium's defaults",
                "/usr/share/osmium/hypr" in out and "hyprland.lua" in out, out)

    # Apps, through the keybindings.
    def press(combo, name, wait=12):
        q.keys(combo)
        time.sleep(wait)
        return shot(q, shots, name)
    shot(q, shots, "desktop")
    # Ghostty needs OpenGL 4.3, which virgl does not offer on every host
    # (not over NVIDIA's driver: the context fails with BadMatch and no
    # window opens). If a trial run shows that, apps started from now on
    # render OpenGL in software; Hyprland and DMS keep the GPU. Real
    # hardware needs none of this.
    rc, out = s.run(f"{env} WAYLAND_DISPLAY=wayland-1 timeout -s KILL 30 ghostty --gtk-single-instance=false 2>&1 | grep -E 'BadMatch|loaded OpenGL' | tail -n 5", 90)
    print(out.strip())
    if "BadMatch" in out:
        print("virgl offers no OpenGL 4.3 here: apps render in software")
        s.run(f"{env} systemctl --user set-environment LIBGL_ALWAYS_SOFTWARE=1; "
              f"{env} dbus-update-activation-environment --systemd LIBGL_ALWAYS_SOFTWARE=1")
    # A Ghostty left from the probe would take the next window (Ghostty is
    # single-instance) and fail the same way.
    s.run(f"{env} systemctl --user stop app-com.mitchellh.ghostty.service; pkill -KILL -x ghostty; sleep 1; "
          f"{env} systemctl --user reset-failed")
    q.keys("meta_l-ret")
    for _ in range(20):  # the first start builds font caches
        time.sleep(3)
        rc, out = s.run(f"{hypr} clients | grep -E 'class:' ")
        if "com.mitchellh.ghostty" in out:
            break
    time.sleep(3)
    shot(q, shots, "terminal")
    ok &= check("Super+Return opens Ghostty", "com.mitchellh.ghostty" in out, out)
    if "com.mitchellh.ghostty" not in out:
        print(s.run("journalctl --user -b -n 400 --no-pager -o short | grep -iE 'ghostty|egl|opengl' | tail -n 30")[1].strip())
    press("meta_l-e", "nautilus", 15)
    rc, out = s.run(f"{hypr} clients | grep -E 'class:' ")
    print(out.strip())
    ok &= check("Super+E opens Nautilus", "org.gnome.Nautilus" in out, out)
    press("meta_l-spc", "launcher", 5)
    q.keys("esc")
    time.sleep(2)
    press("meta_l-k", "keybinds", 5)
    q.keys("esc")
    time.sleep(1)
    press("meta_l-esc", "powermenu", 4)
    q.keys("esc")
    time.sleep(1)
    rc, out = s.run(f"{hypr} getoption decoration:rounding")
    ok &= check("windows have DMS's fixed 5px corners", re.search(r"^int: 5$", out, re.M) is not None, out)
    rc, out = s.run("grep -c powerMenuButton ~/.config/dms/settings.json")
    ok &= check("the bar has DMS's power button", re.search(r"^[1-9]", out.strip(), re.M) is not None, out)

    ok &= check_office(s, q, shots, env, hypr)
    ok &= check_gtk_apps(s, q, shots, env, hypr)
    # Hyprland exports its session environment to the user manager, from
    # which DMS and the apps its launcher starts take theirs.
    rc, out = s.run(f"{env} systemctl --user show-environment | grep -E '^(ELECTRON_OZONE_PLATFORM_HINT|QT_QPA_PLATFORMTHEME|SDL_VIDEODRIVER|TERMINAL|XCURSOR_THEME|XDG_SESSION_TYPE)='")
    ok &= check("the user manager has Hyprland's session environment (Electron, Qt, SDL, terminal, cursor, session type)",
                all(f"{k}=" in out for k in ("ELECTRON_OZONE_PLATFORM_HINT", "QT_QPA_PLATFORMTHEME", "SDL_VIDEODRIVER", "TERMINAL", "XCURSOR_THEME", "XDG_SESSION_TYPE")), out)
    ok &= check_chrome(s, q, shots, env, hypr)

    rc, out = s.run(f"{env} systemctl --user --failed --no-legend --plain | tee /dev/stderr | wc -l")
    count = re.search(r"(\d+)\s*$", out)
    ok &= check("no failed user units", count is not None and count.group(1) == "0", out)
    ok &= check_upstream_apps(s, q, shots, env, hypr)
    if os.environ.get("OSMIUM_HOLD"):
        hold(s, q, shots, lambda: ux_tour(s, sudo, q, shots, user, password, uid, env, hypr))
    else:
        ok &= ux_tour(s, sudo, q, shots, user, password, uid, env, hypr)
    return ok


def hold(s, q, shots, tour):
    """OSMIUM_HOLD=1: keep the logged-in desktop up for debugging. Write a
    command to <vm>/hold.cmd; its output appears in <vm>/hold.out. Shell
    lines run on the serial console as the user; "!shot NAME", "!keys
    COMBO", "!type TEXT", "!tour" and "!quit" drive the rest. Ends after
    "!quit" or 40 idle minutes."""
    from qmp import char_combo
    vm = os.path.dirname(os.path.abspath(shots))
    cmdf, outf = os.path.join(vm, "hold.cmd"), os.path.join(vm, "hold.out")
    print(f"holding: write commands to {cmdf}", flush=True)
    idle = time.monotonic()
    while time.monotonic() - idle < 2400:
        if not os.path.exists(cmdf):
            time.sleep(1)
            continue
        cmd = open(cmdf).read().strip()
        os.unlink(cmdf)
        idle = time.monotonic()
        out = ""
        try:
            if cmd == "!quit":
                with open(outf, "w") as f:
                    f.write("bye")
                break
            elif cmd.startswith("!shot "):
                out = shot(q, shots, cmd.split(None, 1)[1])
            elif cmd.startswith("!keys "):
                for k in cmd.split()[1:]:
                    q.keys(k)
                    time.sleep(0.3)
            elif cmd.startswith("!type "):
                for c in cmd.split(" ", 1)[1]:
                    q.keys(char_combo(c))
                    time.sleep(0.08)
            elif cmd == "!tour":
                out = f"tour ok={tour()}"
            else:
                rc, out = s.run(cmd, 600)
                out = f"{out}\n[rc={rc}]"
        except Exception as e:  # noqa: BLE001
            out = f"error: {e!r}"
        with open(outf + ".new", "w") as f:
            f.write(str(out))
        os.replace(outf + ".new", outf)


def screen_kind(png):
    """Classify an ISO boot screendump: "black", "splash" (only the cyan
    Osmium wordmark on black), "text" (grey console text and nothing
    else) or "other" (firmware logo, boot menu, the installer)."""
    from PIL import Image
    with Image.open(png) as im:
        colours = im.convert("RGB").getcolors(maxcolors=1 << 24)
    cyan = grey = other = 0
    for n, (r, g, b) in colours:
        if max(r, g, b) < 24:
            continue
        if b == max(r, g, b) and r <= 0.45 * b and g >= 0.7 * b:
            cyan += n
        elif max(r, g, b) - min(r, g, b) < 24:
            grey += n
        else:
            other += n
    if cyan > 2000 and grey + other < cyan // 50:
        return "splash"
    # A blinking cursor alone is a few hundred pixels. Console text has
    # a colour or two; kmscon's glyphs are antialiased.
    if grey > 500 and cyan + other < grey // 20 and len(colours) <= 16:
        return "text"
    return "black" if cyan + grey + other < 500 else "other"


def live_iso(args):
    """The ISO's own boot (no answers): Plymouth's splash from the boot
    entry to the installer, which must run inside kmscon. Screendumps go
    to args.shots twice a second until the installer is up; the checks run
    as root on the serial console (root has no password on the ISO), once
    the installer is on screen, so the two logins do not overlap."""
    import threading
    from qmp import QMP

    s = Serial(args.socket, args.log)
    q = QMP(args.qmp)
    stop = threading.Event()
    installer = threading.Event()
    kinds = []

    def dump():
        start = time.monotonic()
        while not stop.is_set():
            path = f"{args.shots}/t{time.monotonic() - start:05.1f}.png"
            try:
                q.screendump(path)
            except (OSError, RuntimeError):
                stop.wait(0.5)
                continue
            kind = screen_kind(path)
            if kind == "other" and any(k == "splash" for _, k in kinds):
                installer.set()
            kinds.append((os.path.basename(path), kind))
            stop.wait(0.5)

    t = threading.Thread(target=dump, daemon=True)
    t.start()
    ok = True
    try:
        installer.wait(180)
        s.line("")
        s.expect([r"login:"], 60)
        s.line("root")
        try:
            s.expect([r"[Pp]assword:"], 5)
            s.line("")
        except TimeoutError:
            pass
        shell_after_login(s, 120)
    except Exception as e:  # noqa: BLE001
        stop.set()
        return check("root login on the live system's serial console", False, str(e))

    rc, out = s.run("cat /proc/cmdline")
    words = out.split()
    ok &= check("the live kernel command line has quiet, splash and plymouth.ignore-serial-consoles",
                all(w in words for w in ("quiet", "splash", "plymouth.ignore-serial-consoles")), out)
    rc, out = s.run("for i in $(seq 120); do test -e /run/osmium/kmscon-session && break; sleep 1; done; "
                    "cat /proc/$(pgrep -xo osmium-install)/environ | tr '\\0' '\\n' | grep OSMIUM_CONSOLE; "
                    "cat /run/osmium/kmscon.log 2>/dev/null")
    ok &= check("the installer runs inside kmscon (no fallback to the Linux console)",
                "OSMIUM_CONSOLE=kmscon" in out and "osmium-console:" not in out, out)
    rc, out = s.run("plymouth-set-default-theme; systemctl show -P ExecStart plymouth-quit.service; "
                    "pgrep -x plymouthd || echo NOPLYMOUTH")
    ok &= check("Plymouth (theme osmium) quit, keeping the splash for kmscon",
                out.split()[:1] == ["osmium"] and "--retain-splash" in out and "NOPLYMOUTH" in out, out)
    # For reading the screendumps: when (seconds since boot) Plymouth
    # quit, root logged in on tty1 and kmscon's session started.
    rc, out = s.run("journalctl -b -o short-monotonic --no-pager | "
                    "grep -E 'Finished Terminate Plymouth|ROOT LOGIN ON tty1'; awk -v m=$(stat -c %.9Y /run/osmium/kmscon-session) "
                    "-v n=$(date +%s.%N) -v u=$(cut -d' ' -f1 /proc/uptime) "
                    "'BEGIN { printf \"[%12.6f] kmscon session started\\n\", u - (n - m) }'")
    print(out.strip())
    time.sleep(3)
    stop.set()
    t.join()
    final = f"{args.shots}/installer.png"
    q.screendump(final)

    print("screens:", " ".join(f"{n}={k}" for n, k in kinds))
    ok &= check("the boot showed the Osmium splash", any(k == "splash" for _, k in kinds), str(kinds))
    first = next((i for i, (_, k) in enumerate(kinds) if k == "splash"), len(kinds))
    texts = [n for n, k in kinds[first:] if k == "text"]
    ok &= check("no text console on screen after the splash appeared", not texts, " ".join(texts))
    ok &= check("the installer is on screen at the end", screen_kind(final) == "other", screen_kind(final))
    print(f"screendumps: {args.shots}")

    s.line("systemctl poweroff")
    try:
        s.expect([r"reboot: Power down"], 120)
    except (TimeoutError, EOFError):
        pass
    return ok


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--socket", required=True)
    ap.add_argument("--log", required=True)
    ap.add_argument("--live-iso", metavar="QMP_SOCKET", dest="qmp",
                    help="this is the ISO booting to the installer: check the splash and the hand-over to kmscon")
    ap.add_argument("--user")
    ap.add_argument("--password")
    ap.add_argument("--encrypted", action="store_true")
    ap.add_argument("--recovery-key-file", help="check this recovery key opens root")
    ap.add_argument("--boot-timeout", type=int, default=600)
    ap.add_argument("--prompt-user", action="store_true",
                    help="answer systemd-homed-firstboot's interactive prompts instead of expecting a credential")
    ap.add_argument("--first-boot", action="store_true",
                    help="this is the first boot: also update the kernel with pacman and check the hooks")
    ap.add_argument("--enroll-secureboot", action="store_true",
                    help="finish by running osmium-secureboot-enroll (firmware in Setup Mode)")
    ap.add_argument("--secureboot", action="store_true",
                    help="expect Secure Boot on with our keys, and the TPM2 slot resealed to PCR 7")
    ap.add_argument("--key", help="fingerprint of the Osmium packaging key")
    ap.add_argument("--real-name", help="expect this real name in the user record")
    ap.add_argument("--new-password",
                    help="on the first boot, change the password to this with homectl passwd, log in with it, change it back")
    ap.add_argument("--prepare-snapshot-boot", metavar="FILE",
                    help="finish by setting Limine's one-shot entry to the newest snapshot; write its number to FILE")
    ap.add_argument("--snapshot-boot", type=int, metavar="N",
                    help="this boot is snapshot N: check that instead of the full set")
    ap.add_argument("--desktop", metavar="QMP_SOCKET",
                    help="log in through the graphical greeter (keys over QMP) and check the desktop")
    ap.add_argument("--shots", help="directory for the screendumps")
    ap.add_argument("--greeter-remembered", action="store_true",
                    help="someone logged in through the greeter before: it asks only for the password")
    args = ap.parse_args()
    if args.qmp:
        return 0 if live_iso(args) else 1
    if not (args.user and args.password and args.key):
        ap.error("--user, --password and --key are required")

    s = Serial(args.socket, args.log)
    ok = True
    q = None
    if args.desktop:
        from qmp import QMP
        q = QMP(args.desktop)

    if args.prompt_user:
        # The prompts the user sees at first boot: name, then password twice.
        # An empty name first: Osmium must ask again rather than finish
        # first boot with no account.
        try:
            s.expect([r"Please enter user name to create"], args.boot_timeout, fail=BOOT_PROMPTS[:-2])
            time.sleep(1)
            s.line("")
            s.expect([r"needs a user account"], 60)
            s.expect([r"Please enter user name to create"], 60)
        except Exception as e:  # noqa: BLE001
            check("first boot refuses to finish without a user", False, str(e))
            return 1
        check("first boot refuses to finish without a user", True)
        try:
            time.sleep(1)
            s.line(args.user)
            for _ in range(2):
                s.expect([r"Please enter new password for user"], 120)
                time.sleep(0.5)
                s.line(args.password)
        except Exception as e:  # noqa: BLE001
            check("first boot asks for the user and creates it", False, str(e))
            return 1
        check("first boot asks for the user and creates it", True)
        boot_fail = BOOT_PROMPTS[:-2] + [r"[Rr]oot password"]
    else:
        boot_fail = BOOT_PROMPTS

    try:
        s.expect([r"login: ?$", r"login:"], args.boot_timeout, fail=boot_fail)
    except Exception as e:  # noqa: BLE001 - report any failure as a test failure
        check("boots to a login prompt without asking for a password", False, str(e))
        return 1
    check("boots to a login prompt without asking for a password", True)

    if q:
        # The graphical login comes first, so it is what unlocks the home.
        if not greeter_login(s, q, args.shots, args.user, args.password, args.greeter_remembered):
            return 1
        time.sleep(30)
        shot(q, args.shots, "after-login")

    # Let the console settle (homed-firstboot and boot messages), then log in.
    time.sleep(3)
    s.line("")
    s.expect([r"login:"], 60)
    s.line(args.user)
    s.expect([r"[Pp]assword:"], 60)
    s.line(args.password)
    try:
        login_shell = shell_after_login(s, 180)
    except Exception as e:  # noqa: BLE001
        check(f"console login as {args.user}", False, str(e))
        return 1
    check(f"console login as {args.user}", True)
    ok &= check("the login shell is fish", login_shell == "/usr/bin/fish", login_shell)
    if q and os.environ.get("OSMIUM_HOLD") == "early":
        hold(s, q, args.shots, lambda: None)

    rc, out = s.run("whoami")
    ok &= check("shell runs as the homed user", rc == 0 and args.user in out, out)

    rc, out = s.run(f"homectl inspect {args.user} --no-pager")
    print(out)
    ok &= check("homectl inspect succeeds", rc == 0, out)
    ok &= check("home storage is luks", re.search(r"Storage:\s*luks", out) is not None, out)
    ok &= check("home is active", re.search(r"State:\s*active", out) is not None, out)
    ok &= check("home file system is btrfs", re.search(r"File System:\s*btrfs", out) is not None, out)
    ok &= check("home has online discard", re.search(r"(LUKS Discard|Discard):\s*online=yes", out) is not None, out)
    ok &= check("user is in wheel", re.search(r"Aux\. Groups:[^:]*\bwheel\b", out) is not None, out)
    ok &= check(f"home image is /home/{args.user}.home",
                re.search(rf"Image Path:\s*/home/{re.escape(args.user)}\.home\s*$", out, re.M) is not None, out)
    ok &= check("the record is signed by a key this system trusts", re.search(r"Local Sig\.:\s*yes", out) is not None, out)
    if args.real_name:
        ok &= check(f"real name is {args.real_name!r}",
                    re.search(rf"Real Name:\s*{re.escape(args.real_name)}\s*$", out, re.M) is not None, out)

    rc, out = s.run(f"findmnt -no SOURCE,FSTYPE /home/{args.user}")
    ok &= check(f"/home/{args.user} is mounted from a homed LUKS device",
                rc == 0 and "/dev/mapper/home-" in out and "btrfs" in out, out)

    rc, out = s.run("cat /proc/cmdline")
    print(out.strip())

    def sudo(cmd, timeout=120):
        return s.run(f"echo '{args.password}' | sudo -S -p '' {cmd}", timeout)

    # However the account was made (by the installer, or by homed-firstboot
    # at the prompt), the login screen remembers it: it asks for the
    # password, not for a pick from its mouse-only user list.
    rc, out = s.run("stat -c '%U:%G %a' /var/cache/dms-greeter/.local/state/memory.json; "
                    "cat /var/cache/dms-greeter/.local/state/memory.json")
    ok &= check("the greeter remembers the account (greeter-owned memory)",
                f'"lastSuccessfulUser": "{args.user}"' in out and "greeter:greeter 640" in out, out)

    if args.first_boot and args.new_password:
        ok &= check_passwd(s, args.user, args.password, args.new_password)

    if args.snapshot_boot is not None:
        ok &= check_snapshot_boot(s, sudo, args.snapshot_boot)
        if args.secureboot:
            rc, out = s.run("bootctl status --no-pager 2>/dev/null | grep -i 'secure boot'")
            ok &= check("the snapshot booted with Secure Boot on", re.search(r"Secure Boot: enabled \(user\)", out) is not None, out)
        s.line(f"echo '{args.password}' | sudo -S -p '' systemctl poweroff")
        try:
            s.expect([r"reboot: Power down"], 120)
        except (TimeoutError, EOFError):
            pass
        return 0 if ok else 1

    if args.secureboot:
        ok &= check_secureboot(s, sudo)
    else:
        rc, out = s.run("bootctl status --no-pager 2>/dev/null | grep -i 'secure boot'")
        print(out.strip())

    rc, out = sudo("cryptsetup status root")
    if args.encrypted:
        ok &= check("root is an active LUKS2 mapping", rc == 0 and "LUKS2" in out, out)
        rc, out = sudo("cryptsetup luksDump /dev/vda2")
        print(out[out.find("Keyslots:"):out.find("Digests:")] if "Keyslots:" in out else out)
        print(out[out.find("Tokens:"):] if "Tokens:" in out else "")
        slots = re.findall(r"^\s+(\d+): luks2", out, re.M)
        ok &= check("LUKS has exactly two key slots (TPM2 + recovery)", len(slots) == 2, out)
        ok &= check("TPM2 token enrolled", "systemd-tpm2" in out, out)
        ok &= check("TPM2 sealed to PCR 7", re.search(r"tpm2-hash-pcrs:\s*7\s*$", out, re.M) is not None, out)
        ok &= check("recovery key token enrolled", "systemd-recovery" in out, out)
        if args.recovery_key_file:
            key = open(args.recovery_key_file).read().strip()
            rc, out = s.run(f"printf %s '{key}' > /tmp/rk && echo '{args.password}' | sudo -S -p '' "
                            "cryptsetup open --test-passphrase --key-file /tmp/rk /dev/vda2; r=$?; rm -f /tmp/rk; (exit $r)")
            ok &= check("recovery key unlocks root", rc == 0, out)
    else:
        ok &= check("root is not encrypted", rc != 0, out)
        rc, out = s.run("findmnt -no SOURCE /")
        ok &= check("root is a plain partition", "/dev/vda2" in out, out)

    rc, out = s.run("findmnt -no OPTIONS /")
    ok &= check("root is the @ subvolume", "subvol=/@" in out, out)
    rc, out = sudo("btrfs subvolume list /")
    for sv in ["@home", "@var_log", "@pkg", "@snapshots"]:
        ok &= check(f"subvolume {sv} exists", re.search(rf"path {re.escape(sv)}\s*$", out, re.M) is not None, out)

    if args.encrypted:
        ok &= check_crypttab(s, sudo)
    ok &= check_boot_chain(s, sudo)
    # The desktop mode's only boot is the first one too.
    ok &= check_snapper(s, sudo, args.first_boot or q is not None)
    ok &= check_migrations(s, sudo)
    ok &= check_fish(s)
    ok &= check_quiet_boot(s, sudo)
    if q or args.first_boot:
        ok &= check_chaotic(s, sudo)
    if q:
        ok &= check_desktop(s, sudo, q, args.shots, args.user, args.password)
    if args.first_boot:
        ok &= check_repo(s, sudo, args.key)
        ok &= check_kernel_update(s, sudo)

    rc, out = s.run("systemctl is-enabled systemd-homed.service systemd-homed-firstboot.service NetworkManager.service")
    ok &= check("homed, homed-firstboot and NetworkManager enabled", rc == 0, out)
    rc, out = s.run("systemctl --failed --no-legend --plain | tee /dev/stderr | wc -l")
    count = re.search(r"(\d+)\s*$", out)
    ok &= check("no failed units", count is not None and count.group(1) == "0", out)
    rc, out = sudo("journalctl -b --no-pager -o cat | grep -c 'Timed out waiting for device' || true")
    ok &= check("boot waited on no missing device (e.g. /dev/tpm0 without a TPM)", out.strip().splitlines()[-1:] == ["0"], out)

    if args.first_boot:
        ok &= check_no_password(s, sudo, [p for p in (args.password, args.new_password) if p])
    if args.enroll_secureboot:
        ok &= enroll_secureboot(s, sudo)
    if args.prepare_snapshot_boot:
        ok &= prepare_snapshot_boot(s, sudo, args.prepare_snapshot_boot)

    s.line(f"echo '{args.password}' | sudo -S -p '' systemctl poweroff")
    try:
        s.expect([r"reboot: Power down"], 120)
    except (TimeoutError, EOFError):
        pass  # QEMU exits (closing the socket) as the guest powers off
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
