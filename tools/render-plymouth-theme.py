#!/usr/bin/env python3
"""Render the images of Osmium's Plymouth theme.

    python3 tools/render-plymouth-theme.py     # needs Pillow (python-pillow)

The logo (watermark.png) is the installer's block-letter wordmark
(`wordmark` in installer/internal/tui/intro.go) drawn in the installer's
primary colour (the default palette's Primary in installer/internal/tui/
theme.go), each half block a square, with a soft glow, on a transparent
background that Plymouth lays over black. The password prompt's images
(entry.png, bullet.png, lock.png), which the two-step module needs, are
drawn in the same colour. The output goes to osmium-desktop's theme
directory and is committed; rerun this after changing the wordmark or the
colour.
"""
import os
import re

from PIL import Image, ImageDraw, ImageFilter

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT = os.path.join(REPO, "packages/osmium-desktop/root/usr/share/plymouth/themes/osmium")
UNIT = 10  # pixels per half block
GLOW = 12  # blur radius of the glow, and the logo's margin


def wordmark():
    src = open(os.path.join(REPO, "installer/internal/tui/intro.go"), encoding="utf-8").read()
    block = re.search(r"var wordmark = \[\]string\{(.*?)\n\}", src, re.S).group(1)
    return re.findall(r'"([^"]*)"', block)


def primary():
    src = open(os.path.join(REPO, "installer/internal/tui/theme.go"), encoding="utf-8").read()
    h = re.search(r'Primary: hex\("#([0-9a-fA-F]{6})"\)', src).group(1)
    return tuple(int(h[i:i + 2], 16) for i in (0, 2, 4))


def logo(rows, colour):
    # A terminal cell is twice as tall as wide: one unit wide, two high.
    halves = {"█": (0, 1), "▀": (0,), "▄": (1,)}
    width = max(len(r) for r in rows)
    mark = Image.new("L", (width * UNIT, len(rows) * 2 * UNIT), 0)
    d = ImageDraw.Draw(mark)
    for y, row in enumerate(rows):
        for x, ch in enumerate(row):
            for half in halves.get(ch, ()):
                top = (2 * y + half) * UNIT
                d.rectangle([x * UNIT, top, (x + 1) * UNIT - 1, top + UNIT - 1], fill=255)
    size = (mark.width + 2 * GLOW, mark.height + 2 * GLOW)
    alpha = Image.new("L", size, 0)
    alpha.paste(mark, (GLOW, GLOW))
    glow = alpha.filter(ImageFilter.GaussianBlur(GLOW / 2)).point(lambda v: v * 0.6)
    alpha = Image.composite(alpha, glow, alpha)
    img = Image.new("RGBA", size, colour + (0,))
    img.putalpha(alpha)
    return img


def entry(colour):
    img = Image.new("RGBA", (300, 34), (0, 0, 0, 0))
    ImageDraw.Draw(img).rounded_rectangle([0, 0, 299, 33], radius=5, fill=(3, 7, 12, 255), outline=colour + (255,), width=2)
    return img


def bullet(colour):
    img = Image.new("RGBA", (10, 10), (0, 0, 0, 0))
    ImageDraw.Draw(img).ellipse([1, 1, 8, 8], fill=colour + (255,))
    return img


def lock(colour):
    img = Image.new("RGBA", (34, 34), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    d.arc([9, 2, 24, 20], 180, 360, fill=colour + (255,), width=3)
    d.line([9, 11, 9, 16], fill=colour + (255,), width=3)
    d.line([23, 11, 23, 16], fill=colour + (255,), width=3)
    d.rounded_rectangle([5, 15, 28, 32], radius=3, fill=colour + (255,))
    d.rectangle([15, 21, 18, 27], fill=(0, 0, 0, 0))
    return img


def main():
    colour = primary()
    os.makedirs(OUT, exist_ok=True)
    images = {
        "watermark.png": logo(wordmark(), colour),
        "entry.png": entry(colour),
        "bullet.png": bullet(colour),
        "lock.png": lock(colour),
    }
    for name, img in images.items():
        path = os.path.join(OUT, name)
        img.save(path, optimize=True)
        print(f"{path} {img.width}x{img.height}")


if __name__ == "__main__":
    main()
