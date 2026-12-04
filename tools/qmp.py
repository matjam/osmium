#!/usr/bin/env python3
"""Small QMP client for tools/vm-test: screendumps and key presses.

    tools/qmp.py SOCKET screendump FILE.png
    tools/qmp.py SOCKET type TEXT        # types TEXT, \\n as Return
    tools/qmp.py SOCKET keys KEY...      # e.g. keys meta_l-ret ctrl-alt-delete

Keys use QEMU's qcode names; "a-b" presses a and b together.
"""

import json
import socket
import sys
import time

SHIFTED = {
    "!": "1", "@": "2", "#": "3", "$": "4", "%": "5", "^": "6", "&": "7", "*": "8",
    "(": "9", ")": "0", "_": "minus", "+": "equal", "{": "bracket_left", "}": "bracket_right",
    ":": "semicolon", '"': "apostrophe", "~": "grave_accent", "|": "backslash", "<": "comma",
    ">": "dot", "?": "slash",
}
PLAIN = {
    " ": "spc", "\n": "ret", "-": "minus", "=": "equal", "[": "bracket_left", "]": "bracket_right",
    ";": "semicolon", "'": "apostrophe", "`": "grave_accent", "\\": "backslash", ",": "comma",
    ".": "dot", "/": "slash", "\t": "tab",
}


class QMP:
    def __init__(self, path, timeout=30):
        self.s = socket.socket(socket.AF_UNIX)
        deadline = time.monotonic() + timeout
        while True:
            try:
                self.s.connect(path)
                break
            except OSError:
                if time.monotonic() > deadline:
                    raise
                time.sleep(0.5)
        self.f = self.s.makefile("rw")
        self.f.readline()
        self.cmd("qmp_capabilities")

    def cmd(self, name, **args):
        msg = {"execute": name}
        if args:
            msg["arguments"] = args
        self.f.write(json.dumps(msg) + "\n")
        self.f.flush()
        while True:
            r = json.loads(self.f.readline())
            if "event" in r:
                continue
            if "error" in r:
                raise RuntimeError(f"{name}: {r['error']}")
            return r.get("return")

    def keys(self, combo, hold=100):
        names = combo.split("-") if combo != "-" else ["minus"]
        self.cmd("send-key", keys=[{"type": "qcode", "data": k} for k in names], **{"hold-time": hold})


def char_combo(c):
    if c.isalpha():
        return f"shift-{c.lower()}" if c.isupper() else c
    if c.isdigit():
        return c
    if c in PLAIN:
        return PLAIN[c]
    if c in SHIFTED:
        return f"shift-{SHIFTED[c]}"
    raise ValueError(f"cannot type {c!r}")


def main():
    q = QMP(sys.argv[1])
    op = sys.argv[2]
    if op == "screendump":
        q.cmd("screendump", filename=sys.argv[3], format="png")
    elif op == "type":
        for c in sys.argv[3].encode().decode("unicode_escape"):
            q.keys(char_combo(c))
            time.sleep(0.06)
    elif op == "keys":
        for k in sys.argv[3:]:
            q.keys(k)
            time.sleep(0.15)
    else:
        sys.exit(f"unknown operation {op}")


if __name__ == "__main__":
    main()
