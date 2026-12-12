#!/usr/bin/env python3
"""Cut the Economy of Wisdom logo, on its dark ground, from the supplied Founder shield and write the library's eow-logo.

Usage: eow_logo.py [--check]

Reads tools/art/src/eow-founder.png (cut by eow_badges.py). The Founder shield carries the largest
logo of the supplied art: the white figure holding the globe, inside its open ring, on a flat dark
ground. LOGO boxes the logo, clear of the shield's gold frame, its laurels and the "EoW" lettering
below it; any gold pixel of the box is set to the ground. The box is centred on a square of that
ground, SIDE pixels across at the cut's scale, and the square is what the Marks tile shows. It writes:

* web/img/icons/eow-logo.png and .webp: the large source, 192 x 192, twice the 96 CSS pixels the
  Marks tile shows it at.
* web/img/icons/eow-logo-96.png and .webp: the same square at 96 x 96.

The 24 x 24 master is drawn by hand, not scaled from this square: its rows are under "redraw" in
prompts.json and master.py writes them. master.py lists the icon in icons.json as supplied art.

With --check the script writes nothing and exits 1 unless every file on disk equals what it would
write, byte for byte.

Needs Python 3 with Pillow and numpy (built with Pillow 11.2.1, numpy 2.2.5).
"""
import io
import pathlib
import sys

import numpy as np
from PIL import Image

HERE = pathlib.Path(__file__).resolve().parent
FOUNDER = HERE / "src" / "eow-founder.png"
ICONS = HERE.parent.parent / "web" / "img" / "icons"

LOGO = (155, 30, 480, 322)  # left, top, right, bottom of the logo in the Founder cut
GROUND = (0, 12, 31)  # the shield's dark ground
SIDE = 340  # the square's side at the cut's scale
LARGE = 192  # the large source's side: twice the tile
SMALL = 96  # the tile's side in CSS pixels


def square():
    """The logo on a SIDE x SIDE square of ground, as an RGB image."""
    a = np.asarray(Image.open(FOUNDER).convert("RGBA")).astype(int)
    l, t, r, b = LOGO
    crop = a[t:b, l:r]
    gold = (crop[:, :, 0] > 120) & (crop[:, :, 0] - crop[:, :, 2] > 60)
    rgb = crop[:, :, :3].copy()
    rgb[gold | (crop[:, :, 3] < 255)] = GROUND
    canvas = np.empty((SIDE, SIDE, 3), dtype=np.uint8)
    canvas[:, :] = GROUND
    h, w = rgb.shape[:2]
    oy, ox = (SIDE - h) // 2, (SIDE - w) // 2
    canvas[oy:oy + h, ox:ox + w] = rgb
    return Image.fromarray(canvas, "RGB")


def encode(im, **kw):
    buf = io.BytesIO()
    im.save(buf, **kw)
    return buf.getvalue()


def files():
    sq = square()
    big, small = sq.resize((LARGE, LARGE), Image.LANCZOS), sq.resize((SMALL, SMALL), Image.LANCZOS)
    return {
        ICONS / "eow-logo.png": encode(big, format="PNG", optimize=True),
        ICONS / "eow-logo.webp": encode(big, format="WEBP", lossless=True, quality=100, method=6),
        ICONS / "eow-logo-96.png": encode(small, format="PNG", optimize=True),
        ICONS / "eow-logo-96.webp": encode(small, format="WEBP", lossless=True, quality=100, method=6),
    }


def main():
    check = sys.argv[1:] == ["--check"]
    if sys.argv[1:] and not check:
        sys.exit(__doc__)
    made = files()
    if check:
        bad = [p.name for p, body in made.items() if not p.exists() or p.read_bytes() != body]
        if bad:
            sys.exit("differs from what eow_logo.py makes: " + ", ".join(bad))
        print("eow-logo files match")
        return
    for path, body in made.items():
        path.write_bytes(body)
        print("%s: %d bytes" % (path.name, len(body)))


main()
