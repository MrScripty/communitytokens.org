#!/usr/bin/env python3
"""Split the Economy of Wisdom badge artwork into its three pieces and write what the site uses.

Usage: eow_badges.py SOURCE.png

SOURCE is the supplied image, three artworks on black: the EoW emblem, the EoW Member banner and
the EoW Founder shield. For each piece the script removes the black that touches the image border
(a border flood fill on near-black, so the black inside a design stays) and crops to what is left.

It writes:

* tools/art/src/<name>.png: the full-size cut of each piece, the source the badge composer
  (tools/cmd/badges) reads, and tools/art/src/eow-founder-mark.png, the Founder shield's logo and
  laurels above its words and ribbon, which the composer draws at the left of the
  88x31 EoW Founder.
* web/img/badges/art/<name>.png and .webp at 1x and 2x (<name>@2x.*) for each size the pages show
  them at: the emblem 120 px wide, the Member banner 264 px wide, the Founder shield 180 px wide,
  and eow-founder-40, the same shield 40 px tall for the leaderboard.

Needs Python 3 with Pillow and numpy. The output is the same bytes on each run with the same
SOURCE.
"""
import pathlib
import sys

import numpy as np
from PIL import Image, ImageDraw

HERE = pathlib.Path(__file__).resolve().parent
SRC = HERE / "src"
ART = HERE.parent.parent / "web" / "img" / "badges" / "art"

NEAR_BLACK = 40  # a pixel whose brightest channel is at or under this is black
GAP = 24  # columns of background that separate one artwork from the next

# The pieces from left to right, with the width of each at 1x, or its height when by_height.
PIECES = [("eow-emblem", 120, False), ("eow-member", 264, False), ("eow-founder", 180, False)]
FOUNDER_SMALL = ("eow-founder-40", 40)

# The Founder shield's logo and laurels as fractions of the cut shield (left, top, right, bottom):
# above its words and ribbon, inside its gold frame.
MARK_BOX = (0.09, 0.07, 0.91, 0.60)


def background(rgb):
    """The near-black pixels connected to the image border."""
    dark = (rgb.max(axis=2) <= NEAR_BLACK).astype(np.uint8) * 255
    mask = Image.fromarray(dark).copy()
    w, h = mask.size
    seeds = [(0, 0), (w - 1, 0), (0, h - 1), (w - 1, h - 1)]
    seeds += [(x, 0) for x in range(0, w, 8)] + [(x, h - 1) for x in range(0, w, 8)]
    seeds += [(0, y) for y in range(0, h, 8)] + [(w - 1, y) for y in range(0, h, 8)]
    for seed in seeds:
        if mask.getpixel(seed) == 255:
            ImageDraw.floodfill(mask, seed, 128)
    return np.asarray(mask) == 128


def runs(columns):
    """Spans [a, b) of True columns, joined across gaps shorter than GAP."""
    out = []
    start = None
    last = None
    for x, on in enumerate(columns):
        if not on:
            continue
        if start is None:
            start = last = x
        elif x - last > GAP:
            out.append((start, last + 1))
            start = x
        last = x
    if start is not None:
        out.append((start, last + 1))
    return out


def split(im):
    rgb = np.asarray(im.convert("RGB"))
    bg = background(rgb)
    spans = runs((~bg).any(axis=0))
    if len(spans) != len(PIECES):
        sys.exit("found %d artworks, want %d" % (len(spans), len(PIECES)))
    pieces = []
    for a, b in spans:
        rgba = np.dstack([rgb[:, a:b], np.where(bg[:, a:b], 0, 255).astype(np.uint8)])
        cut = Image.fromarray(rgba, "RGBA")
        pieces.append(cut.crop(cut.getchannel("A").getbbox()))
    return pieces


def founder_mark(shield):
    """The shield's logo and laurels, cropped above its words and ribbon."""
    w, h = shield.size
    l, t, r, b = MARK_BOX
    return shield.crop((round(w * l), round(h * t), round(w * r), round(h * b)))


def size_at(im, width=None, height=None):
    """The size at 1x for a given width or height, keeping the piece's proportions."""
    if width is not None:
        return width, round(im.height * width / im.width)
    return round(im.width * height / im.height), height


def sized(im, size, k):
    return im.resize((size[0] * k, size[1] * k), Image.LANCZOS)


def save(im, name):
    im.save(ART / (name + ".png"), optimize=True)
    im.save(ART / (name + ".webp"), "WEBP", lossless=True, quality=100, method=6)


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    pieces = split(Image.open(sys.argv[1]))
    SRC.mkdir(exist_ok=True)
    ART.mkdir(parents=True, exist_ok=True)
    by_name = {}
    for (name, width, _), piece in zip(PIECES, pieces):
        by_name[name] = piece
        piece.save(SRC / (name + ".png"), optimize=True)
        size = size_at(piece, width=width)
        save(sized(piece, size, 1), name)
        save(sized(piece, size, 2), name + "@2x")
    founder_mark(by_name["eow-founder"]).save(SRC / "eow-founder-mark.png", optimize=True)
    name, height = FOUNDER_SMALL
    size = size_at(by_name["eow-founder"], height=height)
    save(sized(by_name["eow-founder"], size, 1), name)
    save(sized(by_name["eow-founder"], size, 2), name + "@2x")
    for p in sorted(ART.iterdir()):
        print("%-28s %6d bytes" % (p.name, p.stat().st_size))


main()
