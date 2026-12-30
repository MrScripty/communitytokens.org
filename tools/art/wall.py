#!/usr/bin/env python3
"""Draws a picture for the wall of a computer's room.

    python3 tools/art/wall.py

It writes web/img/figures/first-light.webp: an arched window with the sun between the Lions, the two
peaks north of Vancouver, its light on the inlet and on the sill. The picture is 28 by 26 pixels, and
the window is set in the wooden frame of laurel.webp, so either one hangs in the same place. It draws
the icon first-light of prompts.json once more, with wider panes. Needs Pillow. The same code gives
the same bytes on each run.
"""
import pathlib

from PIL import Image

OUT = pathlib.Path(__file__).resolve().parents[2] / "web/img/figures"
W, H = 28, 26
FRAME = 3  # the edge and two pixels of wood
EDGE, SHINE, WOOD, SHADE = (28, 18, 36), (178, 133, 86), (138, 90, 48), (85, 54, 38)
# Colours of web/style.css :root, by the letters of master.py, and "." for the wood around the arch.
INK = {"W": (255, 255, 255), "N": (0, 0, 128), "C": (0, 51, 204), "P": (90, 31, 168),
       "Y": (240, 192, 0), "Q": (255, 122, 144), ".": WOOD}
VIEW = """
......WWWWWWWWWW......
....WWNNNNWWNNNNWW....
...WWNNNNNWWNNNNNWW...
..WWNNNNNNWWNNNNNNWW..
..WNNWNNNNWWNNNNNNNW..
.WWNNNNNNNWWNNNNNNNWW.
.WNNNNNNNNWWNNNNNNNNW.
.WPPPPPPPPWWPPPPPPPPW.
.WPPPPPPPPWWPPPPPPPPW.
.WQQQQQQQQWWQQQQQQQQW.
.WWWWWWWWWWWWWWWWWWWW.
.WQQQQQYYYWWYYYQQQQQW.
.WQQWNYYYYWWYYYYQQQQW.
.WQWWNNYYYWWYYYYQQWNW.
.WQWNNNNYYWWYYYQWWNNW.
.WNWNNNNNYWWYYNWWNNNW.
.WNNNNNNNNWWNNNWNNNNW.
.WCCCYYYYYWWYYYYYCCCW.
.WCCCCCYYYWWYYYCCCCCW.
WWWWWYYYYYYYYYYYYWWWWW
""".split()
# Where the light spills from the sill onto the wood below it.
LIT_ROW, LIT = H - FRAME, range(7, 21)


def frame(x, y):
    if x in (0, W - 1) and y in (0, H - 1):
        return (0, 0, 0, 0)
    if x in (0, W - 1) or y in (0, H - 1):
        return EDGE + (255,)
    if y == LIT_ROW and x in LIT:
        return SHINE + (255,)
    return {1: SHINE, H - 2: SHADE}.get(y, WOOD) + (255,)


def main():
    im = Image.new("RGBA", (W, H))
    for y in range(H):
        for x in range(W):
            inside = FRAME <= x < W - FRAME and FRAME <= y < H - FRAME
            im.putpixel((x, y), INK[VIEW[y - FRAME][x - FRAME]] + (255,) if inside else frame(x, y))
    im.save(OUT / "first-light.webp", lossless=True, quality=100, method=6)


if __name__ == "__main__":
    main()
