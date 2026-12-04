#!/usr/bin/env python3
"""Drive the installed Osmium system over its serial console.

Used by tools/vm-test after the install. Connects to QEMU's serial unix
socket, waits for the login prompt (failing if any password or passphrase
prompt shows up first), logs in as the homed user created at first boot,
checks the home is a LUKS-backed homed home, and powers the VM off.

Everything received is appended to the log file. Exit status 0 means
every check passed.
"""

import argparse
import codecs
import json
import re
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
        return int(m.group(2)), m.group(1)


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
    rc, out = s.run("readlink /etc/initcpio/post/sbctl; systemctl is-enabled osmium-boot-update.path")
    ok &= check("sbctl's kernel-signing post hook is masked, limine.conf watched",
                "/dev/null" in out and "enabled" in out, out)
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
    rc, out = s.run("cat /etc/pacman.d/mirrorlist")
    servers = re.findall(r"^Server = (\S+)", out, re.M)
    ok &= check("installed mirrorlist has several mirrors", len(servers) >= 4, out)
    return ok


def check_kernel_update(s, sudo):
    """Reinstall the kernel: snap-pac must snapshot around it, mkinitcpio
    must run our post hook (not sbctl's) and pacman our hook."""
    ok = True
    rc, before = sudo("snapper --no-headers -c root list --columns number")
    rc, out = sudo("pacman -S --noconfirm linux 2>&1", timeout=600)
    print(out[-3000:])
    ok &= check("pacman reinstalls the kernel", rc == 0, out[-2000:])
    ok &= check("mkinitcpio ran the osmium-boot post hook", "Running post hook: [osmium-boot]" in out, out[-2000:])
    ok &= check("sbctl's post hook did not sign the kernel", "Running post hook: [sbctl]" not in out, out[-2000:])
    ok &= check("pacman ran the osmium-boot hook", "Updating Limine hashes" in out, out[-2000:])
    rc, after = sudo("snapper --no-headers -c root list --columns number")
    ok &= check("snap-pac took pre and post snapshots",
                len(after.split()) >= len(before.split()) + 2, before + " -> " + after)
    ok &= check_boot_chain(s, sudo)
    return ok


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--socket", required=True)
    ap.add_argument("--log", required=True)
    ap.add_argument("--user", required=True)
    ap.add_argument("--password", required=True)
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
    args = ap.parse_args()

    s = Serial(args.socket, args.log)
    ok = True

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

    # Let the console settle (homed-firstboot and boot messages), then log in.
    time.sleep(3)
    s.line("")
    s.expect([r"login:"], 60)
    s.line(args.user)
    s.expect([r"[Pp]assword:"], 60)
    s.line(args.password)
    try:
        s.expect([r"[$#] ?$", r"\$ "], 180, fail=[r"Login incorrect"])
    except Exception as e:  # noqa: BLE001
        check(f"console login as {args.user}", False, str(e))
        return 1
    check(f"console login as {args.user}", True)
    s.line("export TERM=dumb SYSTEMD_PAGER= SYSTEMD_COLORS=0 PAGER=cat; stty -echo")
    time.sleep(1)

    rc, out = s.run("whoami")
    ok &= check("shell runs as the homed user", rc == 0 and args.user in out, out)

    rc, out = s.run(f"homectl inspect {args.user} --no-pager")
    print(out)
    ok &= check("homectl inspect succeeds", rc == 0, out)
    ok &= check("home storage is luks", re.search(r"Storage:\s*luks", out) is not None, out)
    ok &= check("home is active", re.search(r"State:\s*active", out) is not None, out)
    ok &= check("home file system is btrfs", re.search(r"File System:\s*btrfs", out) is not None, out)
    ok &= check("home has online discard", re.search(r"(LUKS Discard|Discard):\s*online=yes", out) is not None, out)
    ok &= check("user is in wheel", re.search(r"Aux\. Groups:\s*wheel", out) is not None, out)

    rc, out = s.run(f"findmnt -no SOURCE,FSTYPE /home/{args.user}")
    ok &= check(f"/home/{args.user} is mounted from a homed LUKS device",
                rc == 0 and "/dev/mapper/home-" in out and "btrfs" in out, out)

    rc, out = s.run("cat /proc/cmdline")
    print(out.strip())

    def sudo(cmd, timeout=120):
        return s.run(f"echo '{args.password}' | sudo -S -p '' {cmd}", timeout)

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

    ok &= check_boot_chain(s, sudo)
    ok &= check_snapper(s, sudo, args.first_boot)
    if args.first_boot:
        ok &= check_kernel_update(s, sudo)

    rc, out = s.run("systemctl is-enabled systemd-homed.service systemd-homed-firstboot.service NetworkManager.service")
    ok &= check("homed, homed-firstboot and NetworkManager enabled", rc == 0, out)
    rc, out = s.run("systemctl --failed --no-legend --plain | tee /dev/stderr | wc -l")
    count = re.search(r"(\d+)\s*$", out)
    ok &= check("no failed units", count is not None and count.group(1) == "0", out)

    if args.enroll_secureboot:
        ok &= enroll_secureboot(s, sudo)

    s.line(f"echo '{args.password}' | sudo -S -p '' systemctl poweroff")
    try:
        s.expect([r"reboot: Power down"], 120)
    except (TimeoutError, EOFError):
        pass  # QEMU exits (closing the socket) as the guest powers off
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
