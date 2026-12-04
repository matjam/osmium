#!/usr/bin/env python3
"""Small QMP client for tools/vm-test: screendumps and key presses.

    tools/qmp.py SOCKET screendump FILE.png
    tools/qmp.py SOCKET type TEXT        # types TEXT, \\n as Return
    tools/qmp.py SOCKET keys KEY...      # e.g. keys meta_l-ret ctrl-alt-delete

Keys use QEMU's qcode names; "a-b" presses a and b together.
"""

import json
import os
import socket
import struct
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
        self.path = path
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

    def screendump(self, path):
        """Save the screen as PNG. QEMU's screendump cannot read a virgl
        (GL) scanout ("no surface"), so then read the frame egl-headless
        hands to the VNC server on vnc.sock next to the QMP socket."""
        try:
            self.cmd("screendump", filename=path, format="png")
        except RuntimeError as e:
            if "no surface" not in str(e):
                raise
            vnc_screendump(os.path.join(os.path.dirname(self.path), "vnc.sock"), path)

    def keys(self, combo, hold=100):
        names = combo.split("-") if combo != "-" else ["minus"]
        self.cmd("send-key", keys=[{"type": "qcode", "data": k} for k in names], **{"hold-time": hold})


def _recv(s, n):
    buf = bytearray()
    while len(buf) < n:
        chunk = s.recv(n - len(buf))
        if not chunk:
            raise EOFError("VNC server closed the connection")
        buf += chunk
    return bytes(buf)


def vnc_screendump(sock_path, png_path, timeout=30):
    """Grab one full frame from QEMU's VNC server (no auth, raw encoding)
    and write it as PNG."""
    from PIL import Image
    s = socket.socket(socket.AF_UNIX)
    s.settimeout(timeout)
    s.connect(sock_path)
    try:
        _recv(s, 12)
        s.sendall(b"RFB 003.008\n")
        types = _recv(s, _recv(s, 1)[0])
        if 1 not in types:
            raise RuntimeError(f"VNC server wants authentication: {list(types)}")
        s.sendall(b"\x01")
        if struct.unpack(">I", _recv(s, 4))[0] != 0:
            raise RuntimeError("VNC security handshake failed")
        s.sendall(b"\x01")  # shared
        w, h = struct.unpack(">HH", _recv(s, 4))
        _recv(s, 16)
        _recv(s, struct.unpack(">I", _recv(s, 4))[0])
        # 32 bpp, depth 24, little endian, true colour, BGRX.
        s.sendall(struct.pack(">BxxxBBBBHHHBBBxxx", 0, 32, 24, 0, 1, 255, 255, 255, 16, 8, 0))
        s.sendall(struct.pack(">BxHi", 2, 1, 0))  # raw encoding only
        s.sendall(struct.pack(">BBHHHH", 3, 0, 0, 0, w, h))
        img = Image.new("RGB", (w, h))
        covered = 0
        while covered < w * h:
            mtype = _recv(s, 1)[0]
            if mtype == 2:  # bell
                continue
            if mtype == 3:  # cut text
                _recv(s, 3)
                _recv(s, struct.unpack(">I", _recv(s, 4))[0])
                continue
            if mtype != 0:
                raise RuntimeError(f"unexpected VNC message {mtype}")
            _recv(s, 1)
            for _ in range(struct.unpack(">H", _recv(s, 2))[0]):
                x, y, rw, rh, enc = struct.unpack(">HHHHi", _recv(s, 12))
                if enc != 0:
                    # Pseudo-encodings (desktop size and the like) carry no pixels.
                    continue
                data = _recv(s, rw * rh * 4)
                img.paste(Image.frombuffer("RGB", (rw, rh), data, "raw", "BGRX", 0, 1), (x, y))
                covered += rw * rh
        img.save(png_path)
    finally:
        s.close()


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
        q.screendump(sys.argv[3])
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
