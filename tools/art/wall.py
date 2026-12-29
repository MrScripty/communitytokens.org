#!/usr/bin/env python3
"""Draws a picture for the wall of a computer's room.

    python3 tools/art/wall.py

It writes web/img/figures/first-light.webp: the sun between the Lions, the two peaks north of
Vancouver, with its light on the inlet and one window lit on the shore. The picture is 28 by 26
pixels, in the wooden frame of laurel.webp, so either one hangs in the same place. It draws the icon
first-light of prompts.json once more, with the sky in it. Needs Pillow. The same code gives the
same bytes on each run.
"""
import math
import pathlib

from PIL import Image

OUT = pathlib.Path(__file__).resolve().parents[2] / "web/img/figures"
W, H = 28, 26
FRAME = 3  # the edge and two pixels of wood
VW, VH = W - 2 * FRAME, H - 2 * FRAME
EDGE, SHINE, WOOD, SHADE = (28, 18, 36), (178, 133, 86), (138, 90, 48), (85, 54, 38)
# Colours of web/style.css :root, by the letters of master.py; M is midnight.
INK = {"K": (0, 0, 0), "W": (255, 255, 255), "N": (0, 0, 128), "C": (0, 51, 204), "P": (90, 31, 168),
       "Y": (240, 192, 0), "Q": (255, 122, 144), "M": (22, 22, 84)}
# The peaks, the shore and the water, over the sky from row PEAKS on; "." lets the sky through.
PEAKS = 8
LAND = """
....KK.........KK.....
...KWWK.......KWWK....
..KWWQQK.....KWWQQK...
.KWWNQNNK...KWWNQNNK..
KWNNNNNNNK.KWNNNNNNNKK
NNNNNNNNNNKWNNNNNYYNNN
NNNNNNNNNNNNNNNNNYYNNN
KKKKKKKKKKKKKKKKKKKKKK
CCCCCCYYYYYYYYYYCCCCCC
CCQQQCCCYYYYYYCCCCCCCC
CCCCCCCYYYYYYCCCCQQQCC
CCCCCCCCCYYYYCCCCCCCCC
""".split()
SUN = (10.5, 9)
# What shines on the sun, its ray at the top, and the rays at its left; the right side mirrors those.
GLINT = [(8, 6), (9, 6), (8, 7)]
TOP_RAY = [(x, y) for x in (10, 11) for y in range(3)]
RAYS = [(2, 1), (3, 1), (3, 2), (4, 2), (4, 3), (5, 3)] + [(x, y) for x in range(3) for y in (7, 8)]


def sky(x, y):
    """The sun, its rose glow and the purple around it, each fading over a chequered ring."""
    d = math.hypot(x - SUN[0], y - SUN[1])
    even = (x + y) % 2 == 0
    if (x, y) in GLINT:
        return "W"
    if d <= 5.2 or (x, y) in TOP_RAY or (x, y) in RAYS or (VW - 1 - x, y) in RAYS:
        return "Y"
    if d < 6.5 or (even and d < 7.6):
        return "Q"
    if d < 9.4 or (even and d < 10.6):
        return "P"
    return "M"


def view(x, y):
    land = LAND[y - PEAKS][x] if y >= PEAKS else "."
    return INK[sky(x, y) if land == "." else land]


def frame(x, y):
    if x in (0, W - 1) and y in (0, H - 1):
        return (0, 0, 0, 0)
    if x in (0, W - 1) or y in (0, H - 1):
        return EDGE + (255,)
    return {1: SHINE, H - 2: SHADE}.get(y, WOOD) + (255,)


def main():
    im = Image.new("RGBA", (W, H))
    for y in range(H):
        for x in range(W):
            vx, vy = x - FRAME, y - FRAME
            inside = 0 <= vx < VW and 0 <= vy < VH
            im.putpixel((x, y), view(vx, vy) + (255,) if inside else frame(x, y))
    im.save(OUT / "first-light.webp", lossless=True, quality=100, method=6)


if __name__ == "__main__":
    main()
