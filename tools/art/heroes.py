#!/usr/bin/env python3
"""Draws what stands around the heroes on the front page: the cape, the light over the city and the stone.

    python3 tools/art/heroes.py

It reads the figures of figures.py from web/img/figures and the city from web/img/showcase, and writes to
web/img/figures: hero-KIND.webp and hero-KIND-asleep.webp, the computer in its cape, eight steps of 144 by
84 pixels side by side with the computer 48 pixels in; signal.webp and signal-phone.webp, the roof behind it;
and granite.webp. Needs Pillow and numpy. The same code gives the same bytes on each run.
"""
import math
import pathlib
import random

import numpy as np
from PIL import Image, ImageDraw

IMG = pathlib.Path(__file__).resolve().parents[2] / "web/img"
OUT = IMG / "figures"
BAYER = np.array([[0, 8, 2, 10], [12, 4, 14, 6], [3, 11, 1, 9], [15, 7, 13, 5]]) / 16


def save(im, name):
    im.save(OUT / f"{name}.webp", lossless=True, quality=100, method=6)


def grain(w, h):
    return np.tile(BAYER, (h // 4 + 1, w // 4 + 1))[:h, :w]


# ---- The cape, behind the computer ---------------------------------------------------------------------

RED = [(122, 18, 48), (176, 30, 64), (224, 58, 82), (255, 106, 120)]
INK = (14, 8, 26)
CW, CH, IN = 144, 84, 48


def cape(i):
    a = np.zeros((CH, CW, 4), np.uint8)
    t = 2 * math.pi * i / 8
    for y in range(24, CH):
        for x in range(128):
            u = max(0.0, (66 - x) / 58)  # 0 at the screen, 1 at the hem
            wave = u * (4.2 * math.sin(u * 4.6 - t) + 1.2 * math.sin(u * 9 - 2 * t))
            top = (37 + 9 * u * u + wave) if x < 66 else 40
            low = min((79 + 1.5 * u + wave * .35) if x < 66 else 80, 81.5)
            if not top <= y <= low:
                continue
            v = (y - top) / max(1, low - top)
            if x < 25 - 19 * v + 3.2 * math.sin(v * 9 - t) + 3.5 * abs(math.sin(v * 9.5)):
                continue
            fold = math.sin(v * 8.5 + u * 2.2 * (1 - v) + math.sin(u * 3.4 - t) * .8)
            q = BAYER[y % 4, x % 4] * .3
            tone = 2 if fold + q > .45 else 1 if fold + q > -.5 else 0
            if v < .07:
                tone = 3
            if x >= 60:
                tone = 0 if fold < .2 else 1
            a[y, x] = (*RED[tone], 255)
    solid = a[..., 3] > 0
    ring = np.zeros_like(solid)
    for dx, dy in ((1, 0), (-1, 0), (0, 1), (0, -1)):
        ring |= np.roll(solid, (dy, dx), (0, 1))
    a[ring & ~solid] = (*INK, 255)
    return Image.fromarray(a)


def caped():
    capes = [cape(i) for i in range(8)]
    for kind in ("mac", "pc", "station"):
        for state in ("", "-asleep"):
            src = Image.open(OUT / f"computer-{kind}{state}.webp").convert("RGBA")
            strip = Image.new("RGBA", (CW * 8, CH))
            for i in range(8):
                step = capes[i].copy()
                step.alpha_composite(src.crop((96 * i, 0, 96 * i + 96, 84)), (IN, 0))
                strip.paste(step, (CW * i, 0))
            save(strip, f"hero-{kind}{state}")


# ---- A lamp on the roof throws the face of a computer onto the clouds ----------------------------------

def signal(name, w, h, left, up, cx, cy, r, lx):
    """The city from left and up on, w by h. The light lands at cx, cy with the radius r; the lamp stands at lx."""
    city = Image.open(IMG / "showcase/city-night.webp").convert("RGB")
    a = np.array(city.resize((480, 270), 0).crop((left, up, left + w, up + h))).astype(float)
    g = grain(w, h)
    ly = h - 30
    yy, xx = np.mgrid[0:h, 0:w]
    # the beam, from the lamp to the two edges of the light
    d = math.hypot(cx - lx, cy - ly)
    ux, uy = (cx - lx) / d, (cy - ly) / d
    along = (xx - lx) * ux + (yy - ly) * uy
    off = np.abs(-(xx - lx) * uy + (yy - ly) * ux)
    wide = 4 + np.clip(along / d, 0, 1) * (r * .93)
    beam = (along > 0) & (along < d) & (off < wide) & (np.hypot(xx - cx, yy - cy) > r)
    k = np.where(beam, (.62 - .22 * along / d) * (1.15 - off / wide * .6), 0)
    k = np.floor(k * 6 + g * .99) / 6
    a = a + (np.array([190, 255, 170]) - a) * (k * .62)[..., None]
    # where it lands on the clouds, and the glow around it
    q = np.hypot(xx - cx, yy - cy)
    halo = np.clip(1 - (q - r) / 17, 0, 1) * (q >= r)
    halo = np.floor(halo * 3.2 + g - .2) / 4
    a = a + (np.array([150, 255, 120]) - a) * (np.clip(halo, 0, 1) * .5)[..., None]
    lit = np.where((g + (r - q) / 14 > .75)[..., None], np.array([224, 255, 200]), np.array([170, 244, 140]))
    a = np.where((q < r)[..., None], lit, a)
    im = Image.fromarray(np.clip(a, 0, 255).astype(np.uint8))
    p = ImageDraw.Draw(im)
    # the computer in the light: a screen that smiles, and its cape
    dark = (16, 40, 60)
    x, y = cx - 23, cy - 24
    p.polygon([(x - 3, y + 14), (x - 12, y + 24), (x - 9, y + 30), (x - 14, y + 38), (x - 6, y + 40), (x + 4, y + 36)], fill=(196, 40, 70))
    p.rectangle((x, y, x + 46, y + 35), fill=dark)
    p.rectangle((x + 4, y + 4, x + 42, y + 29), fill=(190, 255, 160))
    for x0, y0, x1, y1 in ((12, 9, 15, 15), (30, 9, 33, 15), (12, 19, 14, 21), (31, 19, 33, 21), (14, 22, 31, 24), (18, 36, 28, 40), (9, 41, 37, 44)):
        p.rectangle((x + x0, y + y0, x + x1, y + y1), fill=dark)
    # the roof: a rail, the edge, its bricks
    top = h - 28
    for y0, y1, c in ((0, 28, (58, 48, 78)), (0, 1, (118, 104, 142)), (2, 6, (80, 68, 104)), (7, 7, (20, 14, 34))):
        p.rectangle((0, top + y0, w, top + y1), fill=c)
    dice = random.Random(4)
    for row, y0 in enumerate(range(top + 8, h, 6)):
        for x0 in range(-8 + (row % 2) * 8, w, 16):
            p.rectangle((x0, y0, x0 + 14, y0 + 4), fill=dice.choice([(62, 40, 58), (70, 44, 62), (54, 36, 54), (64, 42, 66)]))
            p.point((x0, y0), fill=(88, 60, 80))
        p.line((0, y0 + 5, w, y0 + 5), fill=(28, 18, 36))
    for x0 in range(6, w, 46):
        p.rectangle((x0, top - 17, x0 + 1, top), fill=(26, 20, 44))
    p.rectangle((0, top - 17, w, top - 16), fill=(44, 36, 66))

    # the lamp: a drum on a yoke, its glass towards the clouds
    def at(f, s):
        return lx + ux * f + uy * s, ly + uy * f - ux * s

    def drum(f, b, s0, s1):
        return [at(b, -s0), at(b, s0), at(f, s1), at(f, -s1)]

    p.polygon([(lx - 2, ly), (lx + 2, ly), (lx + 8, top), (lx - 8, top)], fill=(20, 16, 32))
    p.rectangle((lx - 11, top - 3, lx + 11, top), fill=(20, 16, 32))
    p.rectangle((lx - 10, top - 2, lx + 10, top - 2), fill=(120, 128, 150))
    p.polygon(drum(12, -14, 9, 13), fill=(20, 16, 32))
    p.polygon(drum(8, -12, 7, 10.5), fill=(120, 128, 150))
    p.polygon([at(-12, 7), at(-12, 2), at(8, 4), at(8, 10.5)], fill=(186, 194, 214))
    p.polygon(drum(11, 8.5, 11, 11.5), fill=(240, 255, 224))
    save(im, name)


# ---- The stone at the foot of the wall -----------------------------------------------------------------

def granite():
    w, h = 256, 96
    dice = random.Random(11)
    a = np.zeros((h, w, 3))
    g = grain(w, h)
    for r, y0 in enumerate(range(0, h, 32)):
        for x0 in range((-32 if r % 2 else 0), w, 64):
            t = dice.uniform(-9, 9)
            for y in range(y0, y0 + 32):
                for x in range(x0, x0 + 64):
                    at = x % w
                    c = np.array([112, 108, 134.]) + t
                    j, i = y - y0, x - x0
                    if j == 31 or i == 63:
                        c = np.array([38, 32, 54.])
                    elif j == 0 or i == 0:
                        c = c + 26
                    elif j >= 29 or i >= 61:
                        c = c - 26
                    else:
                        n = math.sin(at * .7 + y * 1.9 + t) + math.sin(y * .9 - at * .23)
                        c = c + (7 if n + g[y, at] > 1.7 else -7 if n + g[y, at] < -.9 else 0)
                    a[y, at] = c
    save(Image.fromarray(np.clip(a, 0, 255).astype(np.uint8)), "granite")


if __name__ == "__main__":
    caped()
    signal("signal", 380, 180, 40, 12, 158, 47, 39, 40)
    signal("signal-phone", 191, 142, 70, 26, 62, 42, 34, 17)
    granite()
