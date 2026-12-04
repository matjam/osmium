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
            self.raw = CONTROL.sub("", self.raw + data.decode("utf-8", errors="replace"))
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

    rc, out = s.run("systemctl is-enabled systemd-homed.service systemd-homed-firstboot.service NetworkManager.service")
    ok &= check("homed, homed-firstboot and NetworkManager enabled", rc == 0, out)
    rc, out = s.run("systemctl --failed --no-legend --plain | tee /dev/stderr | wc -l")
    count = re.search(r"(\d+)\s*$", out)
    ok &= check("no failed units", count is not None and count.group(1) == "0", out)

    s.line(f"echo '{args.password}' | sudo -S -p '' systemctl poweroff")
    try:
        s.expect([r"reboot: Power down"], 120)
    except (TimeoutError, EOFError):
        pass  # QEMU exits (closing the socket) as the guest powers off
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
