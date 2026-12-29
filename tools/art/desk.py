#!/usr/bin/env python3
"""Draws the furniture of the reception desk on /sysop (ADR 0089).

    python3 tools/art/desk.py [OUT_DIR]

It writes lossless WebP to web/img/showcase, or to OUT_DIR: the wallpaper, the desk in three parts, the lamp, the
rack for letters, the bell, the mug and the letters that lie there. The page shows one pixel of them as two of the
screen's. The light comes from the lamp, and the outline is the one that the cast has. The same code gives the
same bytes on each run (Pillow 11.2.1).
"""
import random
import sys
from pathlib import Path

from PIL import Image, ImageDraw

OUT = Path(__file__).resolve().parents[2] / "web/img/showcase"

INK = "#0b0713"
WOOD = ["#24100a", "#3b1c10", "#57301a", "#784724", "#9c6431", "#c48a48", "#e6b872"]
BRASS = ["#5a3a10", "#8f6318", "#c8952c", "#f0c95a", "#fff0ae"]
GREEN = ["#063a22", "#0c5a34", "#168049", "#35b06a", "#9be8b4"]
CREAM = ["#a8946c", "#d8c79c", "#f5ebcd", "#fffaf0"]


class Art:
    def __init__(self, w, h, ground=(0, 0, 0, 0)):
        self.im = Image.new("RGBA", (w, h), ground)
        self.d = ImageDraw.Draw(self.im)

    def box(self, x, y, w, h, c):
        if w > 0 and h > 0:
            self.d.rectangle((x, y, x + w - 1, y + h - 1), fill=c)

    def frame(self, x, y, w, h, light, dark):
        self.box(x, y, w, 1, light)
        self.box(x, y, 1, h, light)
        self.box(x, y + h - 1, w, 1, dark)
        self.box(x + w - 1, y, 1, h, dark)


def grain(a, x, y, w, h, tones, seed, lines=1.0):
    """Wood: a flat tone with long, thin lines in the two beside it."""
    r = random.Random(seed)
    a.box(x, y, w, h, tones[1])
    for _ in range(int(w * h / 90 * lines)):
        long = r.randint(6, 26)
        gx, gy = r.randint(x, x + w - 1), r.randint(y, y + h - 1)
        a.box(gx, gy, min(long, x + w - gx), 1, r.choice((tones[0], tones[2])))


def wall():
    """Wallpaper of the night lobby: a small lozenge on every second place."""
    a = Art(24, 32, "#10283f")
    for x in range(0, 24, 12):
        a.box(x, 0, 1, 32, "#0e2438")
    for cx, cy in ((6, 8), (18, 24)):
        for i, w in enumerate((1, 3, 5, 3, 1)):
            a.box(cx - w // 2, cy - 2 + i, w, 1, "#1c4260")
        a.box(cx, cy, 1, 1, "#3d6d86")
        a.box(cx, cy - 4, 1, 1, "#17374f")
        a.box(cx, cy + 4, 1, 1, "#17374f")
    return a.im


def desk(h=240):
    """The desk from the front, for tiling: its top in the lamplight, tall panels, and the plinth."""
    w = 160
    a = Art(w, h)
    grain(a, 0, 0, w, 12, WOOD[4:7], 1, 2)
    a.box(0, 0, w, 1, WOOD[6])
    a.box(0, 12, w, 1, "#f3d394")
    grain(a, 0, 13, w, 6, WOOD[2:5], 2)
    a.box(0, 19, w, 1, INK)
    a.box(0, 20, w, 3, WOOD[0])  # the shadow under the top
    grain(a, 0, 23, w, h - 23, WOOD[1:4], 3)
    tall = h - 58
    for x in (0, 80):
        grain(a, x + 8, 31, 64, tall, WOOD[2:5], 4 + x)
        a.frame(x + 8, 31, 64, tall, WOOD[0], WOOD[4])
        a.frame(x + 9, 32, 62, tall - 2, INK, WOOD[3])
        grain(a, x + 15, 38, 50, tall - 14, WOOD[1:4], 9 + x)
        a.frame(x + 15, 38, 50, tall - 14, WOOD[4], WOOD[0])
        a.box(x + 78, 23, 1, h - 40, WOOD[0])
        a.box(x + 79, 23, 1, h - 40, WOOD[3])
    grain(a, 0, h - 17, w, 17, WOOD[0:3], 7)
    a.box(0, h - 18, w, 1, INK)
    a.box(0, h - 17, w, 1, WOOD[3])
    return a.im


def top():
    return desk().crop((0, 0, 160, 60))


def front():
    """The part between the top and the plinth, which repeats downwards."""
    return desk().crop((0, 60, 160, 180))


def plinth():
    return desk().crop((0, 190, 160, 240))


def lamp():
    """A desk lamp with a green glass shade, lit."""
    a = Art(64, 62)
    # the foot and the stem
    a.box(18, 54, 28, 7, INK)
    a.box(16, 57, 32, 5, INK)
    a.box(19, 55, 26, 3, BRASS[2])
    a.box(17, 58, 30, 3, BRASS[1])
    a.box(19, 55, 26, 1, BRASS[4])
    a.box(17, 58, 30, 1, BRASS[3])
    a.box(29, 20, 6, 35, INK)
    a.box(30, 20, 4, 35, BRASS[2])
    a.box(31, 20, 1, 35, BRASS[4])
    a.box(33, 20, 1, 35, BRASS[1])
    a.box(28, 40, 8, 4, INK)
    a.box(29, 41, 6, 2, BRASS[3])
    # the shade: a long glass, wider at the foot
    top, foot = 3, 20
    for y in range(top, foot):
        t = (y - top) / (foot - top - 1)
        half = round(17 + 12 * t ** 0.7)
        a.box(32 - half - 1, y, 2 * half + 2, 1, INK)
        tone = GREEN[4] if y == top + 2 else GREEN[3] if t < 0.35 else GREEN[2] if t < 0.7 else GREEN[3]
        a.box(32 - half, y, 2 * half, 1, tone)
        a.box(32 - half, y, 2, 1, GREEN[1])
        a.box(32 + half - 2, y, 2, 1, GREEN[1])
    a.box(15, top - 1, 34, 1, INK)
    a.box(28, 0, 8, 3, INK)
    a.box(29, 1, 6, 2, BRASS[3])
    for x in range(19, 27):  # what shines on the glass
        a.box(x, 6 + (x % 2), 1, 2, GREEN[4])
    a.box(2, foot, 60, 4, INK)
    a.box(3, foot, 58, 1, "#ffdf8a")
    a.box(4, foot + 1, 56, 2, CREAM[3])
    # the chain
    for y in range(24, 37, 2):
        a.box(45, y, 1, 1, BRASS[3])
    a.box(44, 37, 3, 3, INK)
    a.box(45, 37, 1, 2, BRASS[4])
    return a.im


def letter(a, x, y, w, h, tone=0, stamp="#d8213b"):
    a.box(x - 1, y - 1, w + 2, h + 2, INK)
    a.box(x, y, w, h, CREAM[2 + tone % 2])
    a.box(x, y + h - 1, w, 1, CREAM[1])
    a.box(x + w - 4, y + 2, 2, 2, stamp)
    a.box(x + 2, y + 3, max(2, w // 2 - 2), 1, CREAM[0])
    a.box(x + 2, y + 5, max(2, w // 2 - 4), 1, CREAM[0])


def rack():
    """Pigeonholes with letters and keys, as a night porter has them."""
    cols, rows, cw, ch = 5, 3, 23, 22
    w, h = cols * (cw + 3) + 7, rows * (ch + 3) + 10
    a = Art(w, h)
    a.box(0, 0, w, h, INK)
    grain(a, 1, 1, w - 2, h - 2, WOOD[2:5], 21)
    a.box(1, 1, w - 2, 2, WOOD[5])
    a.box(1, h - 3, w - 2, 2, WOOD[1])
    r = random.Random(12)
    stamps = ["#d8213b", "#3f6fff", "#168049", "#c8952c"]
    holds = ["two", "key", "one", "", "key", "one", "", "two", "key", "one", "key", "two", "", "one", "book"]
    for i, what in enumerate(holds):
        x, y = 5 + i % cols * (cw + 3), 6 + i // cols * (ch + 3)
        a.box(x, y, cw, ch, INK)
        a.box(x + 1, y + 1, cw - 2, ch - 2, "#1c0d0a")
        a.box(x + 1, y + 1, cw - 2, 4, "#120706")
        a.box(x, y + ch, cw, 1, WOOD[5])
        if what in ("one", "two"):
            if what == "two":
                letter(a, x + 6, y + 6, 14, 12, 1, r.choice(stamps))
            letter(a, x + 3, y + 10, 15, 11, 0, r.choice(stamps))
        elif what == "key":
            a.box(x + 11, y + 3, 1, 3, BRASS[1])
            a.box(x + 9, y + 6, 5, 5, BRASS[3])
            a.box(x + 11, y + 8, 1, 1, INK)
            a.box(x + 11, y + 11, 1, 7, BRASS[3])
            a.box(x + 12, y + 15, 2, 1, BRASS[2])
            a.box(x + 12, y + 17, 2, 1, BRASS[2])
        elif what == "book":
            for j, c in enumerate(("#a3293d", "#2f5fd0", "#c8952c", "#168049")):
                a.box(x + 3 + j * 4, y + 6 + j % 2, 4, ch - 7 - j % 2, INK)
                a.box(x + 3 + j * 4, y + 7 + j % 2, 3, ch - 8 - j % 2, c)
    return a.im


def bell():
    a = Art(28, 20)
    a.box(12, 0, 4, 4, INK)
    a.box(13, 1, 2, 3, BRASS[3])
    for y, half in enumerate((4, 7, 9, 10, 11, 11, 12, 12, 12)):
        a.box(14 - half - 1, 4 + y, 2 * half + 2, 1, INK)
        a.box(14 - half, 4 + y, 2 * half, 1, BRASS[2])
        a.box(14 - half, 4 + y, max(1, half // 3), 1, BRASS[3])
        a.box(14 + half - max(1, half // 3), 4 + y, max(1, half // 3), 1, BRASS[1])
    a.box(10, 3, 8, 1, INK)
    a.box(8, 6, 2, 4, BRASS[4])
    a.box(10, 5, 2, 1, BRASS[4])
    a.box(0, 13, 28, 7, INK)
    a.box(1, 14, 26, 2, BRASS[3])
    a.box(1, 16, 26, 3, BRASS[1])
    return a.im


def mug():
    a = Art(24, 28)
    for x, ys in ((7, (0, 1, 4, 5)), (8, (2, 3, 6, 7)), (13, (1, 2, 5, 6)), (12, (3, 4, 7, 8))):
        for y in ys:
            a.box(x, y, 1, 1, "#b9c4dd")
    a.box(2, 10, 16, 18, INK)
    a.box(3, 11, 14, 16, "#2f5fd0")
    a.box(3, 11, 14, 2, "#3a1c0e")
    a.box(3, 13, 2, 14, "#7fa6ff")
    a.box(15, 13, 2, 14, "#1b3d96")
    a.box(18, 14, 5, 10, INK)
    a.box(18, 16, 3, 6, (0, 0, 0, 0))
    a.box(21, 15, 1, 8, "#2f5fd0")
    a.box(18, 15, 3, 1, "#2f5fd0")
    a.box(18, 22, 3, 1, "#1b3d96")
    a.box(8, 17, 4, 4, "#39ff14")  # the community's token
    a.box(9, 18, 2, 2, "#0d5a00")
    return a.im


def letters():
    """Three letters, one on the other, and a pen."""
    a = Art(56, 18)
    for x, y, w, c in ((4, 12, 42, CREAM[1]), (0, 8, 44, CREAM[2]), (3, 4, 42, CREAM[3])):
        a.box(x, y, w + 2, 6, INK)
        a.box(x + 1, y + 1, w, 4, c)
        a.box(x + 1, y + 4, w, 1, CREAM[1])
    a.box(38, 5, 4, 2, "#d8213b")
    for i in range(16):
        a.box(38 + i, 3 - i // 6, 1, 2, INK)
        a.box(38 + i, 3 - i // 6, 1, 1, "#c8d0e8" if i > 3 else BRASS[3])
    return a.im


PIECES = {"wall": wall, "top": top, "front": front, "plinth": plinth, "lamp": lamp, "rack": rack, "bell": bell, "mug": mug, "letters": letters}


def main(out):
    out.mkdir(parents=True, exist_ok=True)
    for name, draw in PIECES.items():
        im = draw()
        im.save(out / f"desk-{name}.webp", lossless=True, method=6)
        print(name, im.size, (out / f"desk-{name}.webp").stat().st_size)


if __name__ == "__main__":
    main(Path(sys.argv[1]) if len(sys.argv) > 1 else OUT)
