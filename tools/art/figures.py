#!/usr/bin/env python3
"""Draws warden's horned knight, the scene behind him and the smiling computers.

    python3 figures.py OUT_DIR             the pictures, lossless WebP and PNG
    python3 figures.py OUT_DIR --review    and a GIF of each loop and sheet-4x.png, for a reviewer

A figure is eight steps of 96 by 84 pixels side by side, as the cast of the Showcase has them. Its feet
stand on row 82, its light comes from the upper right, and its first step is also its still picture.
Needs Pillow and numpy. The same code gives the same bytes on each run.
"""
import argparse
import math
import pathlib

import numpy as np
from PIL import Image, ImageDraw

STEPS, W, H = 8, 96, 84
FLOOR = 82      # the row of the lowest outline
STEP_MS = 400   # the Showcase plays eight steps in 3.2 s
TURN = 2 * math.pi

BAYER = (np.array([[0, 8, 2, 10], [12, 4, 14, 6], [3, 11, 1, 9], [15, 7, 13, 5]]) + .5) / 16


def rgb(c):
    return tuple(int(c[i:i + 2], 16) for i in (1, 3, 5))


def bayer(x, y):
    return BAYER[int(y) & 3, int(x) & 3]


class Art:
    """A picture with holes: each pixel is there or it is clear. With wrap, what leaves on one side comes in on the other."""

    def __init__(self, w=W, h=H, wrap=False):
        self.w, self.h, self.wrap = w, h, wrap
        self.a = np.zeros((h, w, 4), np.uint8)

    def rect(self, c, x, y, w=1, h=1):
        x, y, w, h = (math.floor(v + .5) for v in (x, y, w, h))
        rows = slice(max(0, y), max(0, y + h))
        if self.wrap:
            self.a[rows, np.arange(x, x + w) % self.w] = (*rgb(c), 255)
        else:
            self.a[rows, max(0, x):max(0, x + w)] = (*rgb(c), 255)

    def mask(self, pts):
        m = np.zeros((self.h, self.w), bool)
        for dx in (-self.w, 0, self.w) if self.wrap else (0,):
            im = Image.new("1", (self.w, self.h))
            ImageDraw.Draw(im).polygon([(x + dx, y) for x, y in pts], fill=1, outline=1)
            m |= np.array(im)
        return m

    def disc(self, cx, cy, rx, ry=None):
        yy, xx = np.mgrid[0:self.h, 0:self.w]
        return ((xx - cx) / (rx + .3)) ** 2 + ((yy - cy) / ((ry or rx) + .3)) ** 2 <= 1

    def paint(self, m, c):
        """c is a colour, or a function of x and y that gives one or None."""
        if isinstance(c, str):
            self.a[m] = (*rgb(c), 255)
            return
        for y, x in zip(*np.nonzero(m)):
            v = c(int(x), int(y))
            if v:
                self.a[y, x] = (*rgb(v), 255)

    def poly(self, c, pts):
        m = self.mask(pts)
        self.paint(m, c)
        return m

    def line(self, c, x0, y0, x1, y1, w=1):
        im = Image.new("1", (self.w, self.h))
        ImageDraw.Draw(im).line([(x0, y0), (x1, y1)], fill=1, width=w)
        self.paint(np.array(im), c)

    def rows(self, rows, key, x, y):
        for j, row in enumerate(rows):
            for i, ch in enumerate(row):
                if ch in key:
                    self.rect(key[ch], x + i, y + j)

    def ink(self, c):
        """An outline round whatever is drawn."""
        on = self.a[..., 3] > 0
        p = np.pad(on, 1)
        near = p[:-2, 1:-1] | p[2:, 1:-1] | p[1:-1, :-2] | p[1:-1, 2:]
        self.a[near & ~on] = (*rgb(c), 255)
        return self

    def put(self, other):
        m = other.a[..., 3] > 0
        self.a[m] = other.a[m]

    def image(self):
        return Image.fromarray(self.a, "RGBA")


def at(ox, oy, *pts):
    return [(ox + x, oy + y) for x, y in pts]


def strip(draw):
    """Eight steps side by side. draw(i) gives step i."""
    out = Image.new("RGBA", (W * STEPS, H), (0, 0, 0, 0))
    for i in range(STEPS):
        out.paste(draw(i).image(), (W * i, 0))
    return out


# ---- The horned knight -----------------------------------------------------------------------------------
# After the cover "Warden" on the bookshelf: a wide helmet in facets, short thick horns, red eyes in a dark
# visor, a torn red cape in the wind, the sword's point on the ground, the star on the shield. Coordinates
# run from the middle of the helmet's top.

INK = "#0c0a24"
STEEL = {"1": "#1c181e", "2": "#352e34", "3": "#544a4d", "4": "#7b6c69", "5": "#ab998b", "6": "#f0dfc4"}
S1, S2, S3, S4, S5, S6 = STEEL.values()
CAPE = ("#560a18", "#8a1222", "#c4202f", "#f04a42")
CAPE_INK = "#26040c"
VISOR, EMBER = "#0a0408", "#3e0810"
KNIGHT_X, KNIGHT_Y = 50, 25

BREATH = (0, 0, -1, -1, -1, 0, 0, 0)     # head and shoulders
SHIELD = (0, 0, 0, -1, -1, -1, 0, 0)     # the arm follows a step later
GLANCE = (0, 0, 0, 0, 2, 3, 1, 0)        # how far the face is turned to the right
GLOW = (1, 1, 2, 2, 1, 1, 1, 0)          # the eyes: 0 a slit, 1 awake, 2 bright

# The right half of the helmet, from the ridge outward; the left half is the same a shade darker.
HELMET = (
    "66555",
    "66555555",
    "6655555554",
    "665555555544",
    "6645555555444",
    "66455555554444",
    "66455555554444",
    "664455555544443",
    "664455555544443",
    "664445555544443",
    "6644445554444" "6666",
    "664444444" "6666" "5555",
    "66444" "6666" "5555" "3333",
    "66" "666" "5555" "3333" "5443",
    "66555" "3333" "oooo" "5443",
    "65333" "ooooo" "eee" "5443",
    "653oo" "ooeeEEEe" "5443",
    "65ooe" "eEEHHEEe" "5443",
    "6oooe" "EEEEEEeo" "5443",
    "ooooe" "eeeeoooo" "5443",
    "oooooooo" "66666" "6443",
    "ooo" "66666" "44444" "5443",
    "ooo" "6444444443" "5443",
    "ooo" "64oo44oo43" "5443",
    "ooo" "64oo44oo43" "5443",
    "ooo" "64oo44oo43" "4433",
    "ooo" "6433333333" "333",
    "ooo" "54333332",
    "ooo" "5333",
)
DARKER = {"6": "5", "5": "4", "4": "3", "3": "2", "2": "1"}
EYES = {0: {"e": VISOR, "E": VISOR, "H": VISOR},
        1: {"e": "#9c1218", "E": "#ff3a2c", "H": "#ffd8a8"},
        2: {"e": "#e02a22", "E": "#ff6a4a", "H": "#fff4dc"}}


def layer(draw, *args, ink=INK):
    a = Art()
    draw(a, *args)
    return a.ink(ink)


def cape(a, ox, oy, i):
    """Blown to the left and torn at its end. A wave runs along it, one length in eight steps."""
    def sway(x):
        loose = max(0, -x - 13) / 24
        return 2.4 * loose * math.sin(x * .2 + TURN * i / STEPS)
    edge = [(8, 27), (-9, 27), (-16, 28), (-23, 31), (-30, 33), (-37, 33),
            (-34, 37), (-38, 41), (-33, 42), (-36, 47), (-30, 47), (-31, 52), (-26, 50), (-24, 55), (-20, 51), (-15, 56), (-11, 53), (8, 53)]
    m = a.mask([(ox + x, oy + y + sway(x)) for x, y in edge])

    def fold(x, y):
        x, y = x - ox, y - oy
        u = y - sway(x) - 26 - max(0, -x - 9) * .26
        if x > -9:                              # behind the legs: in shadow, and still
            return CAPE[0]
        v = math.sin(u * .74 + .5 + x * .04) + .2 * math.sin(x * .2 + TURN * i / STEPS)
        return CAPE[3 if v > .84 else 2 if v > .1 else 1 if v > -.62 else 0]
    a.paint(m, fold)


def hood(a, ox, oy):
    """The red cloth behind the helmet."""
    a.poly(CAPE[1], at(ox, oy, (-8, -2), (7, -2), (14, 0), (18, 6), (15, 16), (-18, 28), (-20, 17), (-18, 6), (-14, 0)))
    a.poly(CAPE[2], at(ox, oy, (0, -2), (7, -2), (14, 0), (18, 6), (18, 9), (12, 2)))


def horn(a, ox, oy, side):
    """A thick crescent in rings on a riveted collar."""
    f = lambda *pts: [(ox + side * x, oy + y) for x, y in pts]
    out = ((18, 14), (22, 13), (26, 11), (28, 8), (30, 4), (30, -1), (28, -6), (25, -9))
    inn = ((18, 5), (20, 5), (22, 4), (23, 2), (24, 0), (24, -3), (25, -6), (24, -9))
    mid = [((p + r) / 2, (q + s) / 2) for (p, q), (r, s) in zip(out, inn)]
    lit = side > 0
    for i in range(7):
        base, shade = ((S6, S5) if i > 4 else (S5, S4)) if lit else ((S5, S4) if i > 4 else (S4, S3))
        a.poly(base, f(out[i], out[i + 1], inn[i + 1], inn[i]))
        a.poly(shade, f(mid[i], mid[i + 1], inn[i + 1], inn[i]) if lit else f(out[i], out[i + 1], mid[i + 1], mid[i]))
        if lit and i:
            a.line(S6, *f(out[i])[0], *f(out[i + 1])[0])
    for i in (1, 2, 3, 4):
        a.line(S3 if lit else S2, *f(out[i])[0], *f(inn[i])[0])
    a.poly(S3 if lit else S2, f((16, 4), (19, 4), (19, 14), (16, 14)))
    for y in (6, 9, 12):
        a.rect(S6 if lit else S5, ox + side * 18, oy + y)


def helmet(a, ox, oy, turn=0, glow=1):
    """turn moves the ridge, the eyes and the visor to the side while the outline stays."""
    key = {**STEEL, "o": VISOR, **EYES[glow]}
    for j, row in enumerate(HELMET):
        half = len(row) - 1
        for x in range(-half, half + 1):
            u = (x - turn) * half / (half - turn if x > turn else half + turn) if half else 0
            ch = row[min(half, abs(round(u)))]
            if u < -.5:
                ch = DARKER.get(ch, ch)
            a.rect(key[ch], ox + x, oy + j)
    if glow == 0:       # lids almost shut: a line of ember
        for s in (-1, 1):
            for x in range(5, 12):
                a.rect("#9c1218", ox + turn + s * x, oy + 18 - (x > 7))
    if glow == 2:       # the light falls on the visor and on the edges round it
        lit = {rgb(VISOR): EMBER, rgb(S6): "#ffc49a", rgb(S5): "#d08a70", rgb(S3): "#7a3e40"}
        old = a.a.copy()
        for s in (-1, 1):
            for y in range(12, 23):
                for x in range(1, 15):
                    p = tuple(int(v) for v in old[oy + y, ox + s * x][:3])
                    near = math.hypot((x - 8) / 1.6, y - 17.5)
                    if p in lit and near < 3.7:
                        a.rect(lit[p], ox + s * x, oy + y)


def legs(a, ox, oy):
    for s in (-1, 1):
        hi, mid, sole = (S5, S4, S3) if s > 0 else (S4, S3, S2)
        f = lambda *pts: [(ox + s * x, oy + y) for x, y in pts]
        a.poly(mid, f((2, 42), (9, 42), (9, 52), (2, 52)))
        a.rect(hi, ox + (6 if s > 0 else -4), oy + 46, 3, 4)
        a.poly(mid, f((2, 52), (10, 52), (12, 54), (12, 56), (2, 56)))
        a.poly(sole, f((2, 55), (12, 55), (12, 56), (2, 56)))
        a.rect(hi, ox + (5 if s > 0 else -9), oy + 52, 5, 1)
        a.rect(INK, ox + (2 if s > 0 else -10), oy + 51, 9, 1)


def chest(a, ox, oy):
    a.poly(S4, at(ox, oy, (-10, 26), (10, 26), (10, 35), (8, 39), (-8, 39), (-10, 35)))
    a.poly(S5, at(ox, oy, (2, 28), (10, 28), (10, 32), (7, 35), (2, 34)))
    a.poly(S3, at(ox, oy, (-10, 28), (-3, 28), (-3, 34), (-7, 36), (-10, 34)))
    a.rect(S6, ox + 5, oy + 30, 3, 1)


def belt(a, ox, oy):
    """The belt with the torn cloth under it."""
    hem = ((10, 38), (10, 46), (8, 44), (6, 49), (3, 45), (0, 50), (-3, 46), (-5, 49), (-7, 44), (-10, 47), (-10, 38))
    a.poly(CAPE[2], at(ox, oy, *hem))
    for x in (-9, -5, 0, 4):
        a.rect(CAPE[1], ox + x, oy + 40, 2, 5)
    for x in (2, 7):
        a.rect(CAPE[3], ox + x, oy + 40, 1, 5)
    a.rect("#5a3a24", ox - 9, oy + 36, 19, 3)
    a.rect("#94643a", ox - 9, oy + 36, 19, 1)
    a.rect(S6, ox - 2, oy + 35, 5, 5)
    a.rect("#3a2418", ox - 1, oy + 36, 3, 3)
    a.rect(S5, ox, oy + 37, 2, 1)


def shield(a, ox, oy):
    """Dark iron with what is left of its red paint, and a star of four long points in a ring."""
    m = a.mask(at(ox, oy, (-9, 2), (0, -1), (9, 2), (9, 13), (6, 20), (0, 25), (-6, 20), (-9, 13)))
    n = a.mask(at(ox, oy, (-6, 4), (0, 2), (6, 4), (6, 12), (4, 18), (0, 21), (-4, 18), (-6, 12)))
    a.paint(m & ~n, lambda x, y: S6 if x > ox + 7 + (y > oy + 9) and y < oy + 14 else S5 if x > ox or y < oy + 2 else S4)
    a.paint(n, lambda x, y: S2 if x > ox else S1)
    for c, pts in ((CAPE[2], ((6, 4), (2, 2), (3, 5), (4, 7), (6, 8))), (CAPE[1], ((-6, 4), (-3, 3), (-3, 6), (-5, 8), (-6, 8))),
                   (CAPE[2], ((6, 14), (4, 15), (2, 17), (2, 20), (4, 18))), (CAPE[1], ((-6, 13), (-4, 15), (-2, 17), (-2, 20), (-4, 18)))):
        a.paint(a.mask(at(ox, oy, *pts)) & n, c)
    y = oy + 11
    for q in range(-4, 5):
        for p in range(-4, 5):
            if 3.4 <= math.hypot(p, q) < 4.4:
                a.rect(S4, ox + p, y + q)
    a.rect(S6, ox, y - 8, 1, 17)
    a.rect(S6, ox - 5, y, 11, 1)
    a.rect(S6, ox - 1, y - 1, 3, 3)


def fist(a, x, y):
    """A gauntlet round the grip of the sword."""
    a.rect(S4, x - 3, y - 1, 7, 5)
    a.rect(S5, x - 2, y - 1, 6, 1)
    a.rect(S3, x - 3, y + 3, 7, 1)
    for i in (-2, 0, 2):
        a.rect(S2, x + i, y + 1, 1, 2)


def sword(a, ox, oy):
    """Its point stands on the ground. oy is the top of the guard."""
    a.rect("#c07a3a", ox - 1, oy - 4, 3, 4)          # the fist covers the grip
    a.rect(S5, ox - 2, oy + 2, 2, 12)
    a.rect(S6, ox + 1, oy + 2, 2, 12)
    a.rect(CAPE[3], ox, oy + 2, 1, 9)
    a.rect(S4, ox, oy + 11, 1, 3)
    a.rect(S5, ox - 1, oy + 14, 1, 1)
    a.rect(S6, ox, oy + 14, 2, 1)
    a.rect(S6, ox, oy + 15)
    a.rect(S4, ox - 5, oy, 11, 2)
    a.rect(S6, ox - 5, oy, 11, 1)


def shoulder(a, x, y, lit):
    hi, mid, lo = (S6, S5, S4) if lit else (S5, S4, S3)
    m = a.disc(x, y, 5, 4)
    a.paint(m, lo)
    a.paint(m & (np.mgrid[0:H, 0:W][0] < y), mid)
    a.rect(hi, x - 1, y - 4, 4, 1)


FUR = {"d": "#453c42", "m": "#6e6262", "l": "#94877f", "w": "#d6cabd"}
TUFTS = (
    ".....lwww......",
    "...lwwwwwwll...",
    "..lwwwwllwllml.",
    ".llwwlllmllmllm",
    ".lllllmlllmlmmm",
    "mllmllmllmmlmmd",
    "mlmmlmdlmmdmmdm",
    "mmd.mmd.mmd.md.",
    ".m...m...m..m..",
)


def fur(a, x, y):
    """The grey fur on his left shoulder: long hair that hangs in strands."""
    a.rows(TUFTS, FUR, x - 8, y - 4)


def knight(i):
    x, y, up = KNIGHT_X, KNIGHT_Y, KNIGHT_Y + BREATH[i]
    arm = lambda a, *p: (a.line(S3, *p, 6), a.line(S4, p[0] + 1, p[1], p[2] + 1, p[3], 2))
    parts = (
        layer(cape, x, y, i, ink=CAPE_INK),
        layer(hood, x, up, ink=CAPE_INK),
        layer(legs, x, y),
        layer(chest, x, up),
        layer(belt, x, y),
        layer(shoulder, x + 14, up + 30, True),
        layer(shield, x + 21, KNIGHT_Y + SHIELD[i] + 29),
        layer(sword, x - 19, y + 41),
        layer(arm, x - 14, up + 31, x - 18, y + 37),
        layer(fist, x - 19, y + 37),
        layer(shoulder, x - 14, up + 30, False),
        layer(fur, x - 16, up + 29),
        layer(lambda a: (horn(a, x, up, -1), horn(a, x, up, 1))),
        layer(helmet, x, up, GLANCE[i], GLOW[i]),
    )
    a = Art()
    for p in parts:
        a.put(p)
    return a


# ---- The smiling computers -------------------------------------------------------------------------------
# The faces are those of the map (web/network-map.js, FACES), four pixels to a cell: the same eyes, lids and
# mouth, the light on the top of the glass, the colours of web/network-map.css.

EDGE = "#05051a"
AWAKE = {"glass": "#39ff14", "light": "#b9ff9f", "deep": "#22cf0c", "ink": "#05230a", "lamp": "#39ff14"}
ASLEEP = {"glass": "#10143a", "light": "#1c2250", "deep": "#0b0e2c", "ink": "#7f86b8", "lamp": "#3a3e5c"}
BEIGE = {"lit": "#fbf5de", "case": "#d8cfb4", "mid": "#bfb598", "low": "#a0967a"}, {"lit": "#757a99", "case": "#5b5f7c", "mid": "#4f5370", "low": "#434764"}
SILVER = {"lit": "#ffffff", "case": "#e2e7ee", "mid": "#c8cfda", "low": "#a8b0be"}, {"lit": "#979cba", "case": "#777c9a", "mid": "#656a8a", "low": "#53587a"}
IRON = {"lit": "#c3cad6", "case": "#8f98a6", "mid": "#767f8d", "low": "#5c6472"}, {"lit": "#6e7392", "case": "#4f5371", "mid": "#434765", "low": "#373b59"}

HOP = (0, 1, 0, -1, -2, -1, 0, 0)        # the screen on its neck: it dips, rises and settles, one pixel a step
BLINK = 6                                # the step with closed eyes
REST = (0, 0, 0, 1, 1, 1, 1, 0)          # a slower breath for one that sleeps


def face(a, x, y, w, kind, look):
    """x, y and w: the glass. It is seven cells high."""
    c, e = look["ink"], x + w // 2 - 12
    if kind == "smile":
        a.rect(c, e, y + 4, 4, 8)
        a.rect(c, e + 20, y + 4, 4, 8)
    else:
        lids = y + (9 if kind == "blink" else 13)
        a.rect(c, e - 3, lids, 10, 3)
        a.rect(c, e + 17, lids, 10, 3)
    if kind != "asleep":
        a.rect(c, e, y + 15, 4, 4)
        a.rect(c, e + 20, y + 15, 4, 4)
        a.rect(c, e + 2, y + 18, 20, 3)
        a.rect(c, e + 4, y + 21, 16, 1)


def glass(a, x, y, w, h, look):
    a.rect(look["glass"], x, y, w, h)
    a.rect(look["light"], x, y, w, 3)
    for p in range(w):
        if p & 1:
            a.rect(look["light"], x + p, y + 3)
    a.rect(look["deep"], x, y + h - 1, w)
    a.rect(look["deep"], x, y + 3, 1, h - 3)


def case(a, x, y, w, h, m):
    """A box with the light on its top and its right side."""
    a.rect(m["case"], x, y, w, h)
    a.rect(m["low"], x, y + h - 2, w, 2)
    a.rect(m["low"], x, y + 1, 1, h - 1)
    a.rect(m["mid"], x + 1, y + h - 3, w - 1)
    a.rect(m["mid"], x + 1, y + 1, 1, h - 3)
    a.rect(m["lit"], x, y, w, 1)
    a.rect(m["lit"], x + w - 1, y, 1, h - 2)


def round_off(a, x, y, w, h):
    """Takes the four corner pixels away."""
    a.a[[y, y, y + h - 1, y + h - 1], [x, x + w - 1, x, x + w - 1]] = 0


def screen(a, x, dy, m, look, kind):
    """The screen of a PC and of a station, 50 wide with its outline, on a foot that stays where it is."""
    y = 31 + dy
    foot = Art()
    foot.rect(m["low"], x + 18, y + 40, 12, 76 - y - 40)
    foot.rect(m["case"], x + 22, y + 40, 8, 76 - y - 40)
    a.put(foot.ink(EDGE))
    foot = Art()
    case(foot, x + 10, 77, 28, 5, m)
    a.put(foot.ink(EDGE))
    box = Art()
    case(box, x, y, 48, 41, m)
    box.rect(EDGE, x + 5, y + 4, 38, 30)
    glass(box, x + 6, y + 5, 36, 28, look)
    face(box, x + 6, y + 5, 36, kind, look)
    box.rect(m["low"], x + 6, y + 36, 9, 1)
    box.rect(look["lamp"], x + 39, y + 36, 3, 1)
    round_off(box, x, y, 48, 41)
    a.put(box.ink(EDGE))


def mac(a, i, m, look, kind, dy):
    """A wide screen with a dark frame, a chin and a slim foot."""
    x, y = 21, 32 + dy
    foot = Art()
    foot.poly(m["low"], [(x + 19, y + 40), (x + 34, y + 40), (x + 36, 79), (x + 17, 79)])
    foot.poly(m["case"], [(x + 25, y + 40), (x + 34, y + 40), (x + 36, 79), (x + 25, 79)])
    a.put(foot.ink(EDGE))
    foot = Art()
    foot.rect(m["case"], x + 12, 80, 30, 2)
    foot.rect(m["lit"], x + 12, 80, 30, 1)
    a.put(foot.ink(EDGE))
    box = Art()
    case(box, x, y, 54, 42, m)
    box.rect(EDGE, x + 2, y + 2, 50, 32)
    glass(box, x + 5, y + 4, 44, 28, look)
    face(box, x + 5, y + 4, 44, kind, look)
    round_off(box, x, y, 54, 42)
    a.put(box.ink(EDGE))


def pc(a, i, m, look, kind, dy):
    """The screen and its tower."""
    t = Art()
    x, y = 65, 34
    case(t, x, y, 18, 48, m)
    for q in (4, 11):
        t.rect(EDGE, x + 3, y + q, 12, 5)
        t.rect(m["low"], x + 4, y + q + 1, 10, 3)
        t.rect(m["lit"], x + 11, y + q + 2, 2, 1)
    t.rect(look["lamp"], x + 3, y + 20, 2, 2)
    if look is AWAKE and i in (2, 3, 6):
        t.rect("#ffb450", x + 7, y + 20, 2, 2)
    else:
        t.rect(m["low"], x + 7, y + 20, 2, 2)
    for q in range(27, 42, 3):
        t.rect(m["low"], x + 3, y + q, 12, 1)
        t.rect(m["lit"], x + 3, y + q + 1, 12, 1)
    round_off(t, x, y, 18, 48)
    a.put(t.ink(EDGE))
    screen(a, 13, dy, m, look, kind)


def fan(a, x, y, turn, look):
    """Three bent blades in a ring. Four turns make a third of a circle, where they look the same again."""
    a.paint(a.disc(x, y, 4), "#0a0e1c")
    for q in range(-4, 5):
        for p in range(-4, 5):
            r = math.hypot(p, q)
            if 1 <= r < 4 and math.sin(3 * math.atan2(q, p) - r * .7 - TURN * turn / 4 + .3) > .1:
                a.rect("#a3aec4" if look is AWAKE else "#3d4260", x + p, y + q)
    a.rect(look["lamp"], x, y)


def station(a, i, m, look, kind, dy):
    """The screen and a wide tower with a window. Two graphics cards run behind it."""
    t = Art()
    x, y, on = 57, 29, look is AWAKE
    case(t, x, y, 34, 53, m)
    t.rect(m["low"], x + 3, y + 3, 28, 1)
    t.rect(look["lamp"], x + 28, y + 5, 2, 2)
    t.rect(EDGE, x + 3, y + 9, 28, 38)
    t.rect("#151a38" if on else "#10132e", x + 4, y + 10, 26, 36)
    for n, q in enumerate((13, 30)):
        t.rect("#1f8a44" if on else "#23294a", x + 5, y + q + 11, 23, 2)
        t.rect("#f0c040" if on else "#4b4f6c", x + 9, y + q + 12, 12, 1)
        t.rect("#4a5468" if on else "#2b3052", x + 5, y + q, 24, 11)
        t.rect("#8a96ac" if on else "#3b4066", x + 5, y + q, 24, 1)
        t.rect("#dce2ec" if on else "#565c80", x + 29, y + q - 1, 1, 14)
        for r, p in enumerate((11, 23)):
            fan(t, x + p, y + q + 6, (i if on else 0) + n + 2 * r, look)
    round_off(t, x, y, 34, 53)
    a.put(t.ink(EDGE))
    screen(a, 5, dy, m, look, kind)


BIG_Z = ("zzzzzz", "....zz", "...zz.", "..zz..", ".zz...", "zzzzzz")
LITTLE_Z = ("zzzzz", "...z.", "..z..", ".z...", "zzzzz")


def snore(a, x, i):
    """Two letters that rise in turn from the corner of the screen."""
    for start, sway in ((0, 0), (4, 3)):
        t = (i + start) % STEPS
        if t > 5:
            continue
        z = Art()
        z.rows(BIG_Z if t > 1 else LITTLE_Z, {"z": ASLEEP["ink"]}, x + sway + t, 23 - 3 * t)
        a.put(z.ink(EDGE))


# what draws it, its metal awake and asleep, and where its snore begins
MACHINES = {"mac": (mac, SILVER, 62), "pc": (pc, BEIGE, 50), "station": (station, IRON, 40)}


def computer(name, awake):
    draw, metal, corner = MACHINES[name]

    def step(i):
        a = Art()
        if awake:
            draw(a, i, metal[0], AWAKE, "blink" if i == BLINK else "smile", HOP[i])
        else:
            draw(a, i, metal[1], ASLEEP, "asleep", REST[i])
            snore(a, corner, i)
        return a
    return step


# ---- The scene behind the knight -------------------------------------------------------------------------
# The rampart of the cover at dusk, 480 by 270. Its right edge meets its left one, so it repeats.

SCENE_W, SCENE_H = 480, 270
SKY = ("#120a2c", "#1e1040", "#381a58", "#5e2860", "#8e3a5c", "#c25a50")
STONE = ("#241c3a", "#352a4e", "#463962", "#5e4e7a")
WARM = ("#2a1c38", "#4e3044", "#75444a", "#a8604c")
HOT = ("#3a1c30", "#7a3e38", "#b0603c", "#f0a058")
WALL_Y, WALK_Y = 164, 212
FIRES = ((172, 150), (412, 150))


class Dice:
    """The same throws on each run."""

    def __init__(self, seed):
        self.s = seed

    def __call__(self):
        self.s = self.s * 16807 % 2147483647
        return self.s / 2147483647


def ripple(x, *waves):
    """A line that ends where it began: each wave is height, count and shift."""
    return sum(h * math.sin(TURN * n * x / SCENE_W + s) for h, n, s in waves)


def firelight(x, y):
    near = 0
    for fx, fy in FIRES:
        dx = abs(x - fx)
        dx = min(dx, SCENE_W - dx)
        near = max(near, 1.1 - math.hypot(dx / 1.5, y - fy - 14) / 27)
    return near


def stones(a, x0, y0, w, rows, dice, tall=7, wide=(11, 6), fire=True):
    """Courses of cut stone; each stone takes the fire as a whole. rows: how many courses."""
    a.rect(STONE[0], x0, y0, w, rows * tall)
    for n in range(rows):
        y, x = y0 + n * tall, x0
        first = True
        while x < x0 + w:
            ww = wide[0] + int(dice() * wide[1])
            if first and n & 1:
                ww = ww // 2 + 1
            first = False
            if x0 + w - (x + ww) < 6:
                ww = x0 + w - x
            v = firelight(x + ww / 2, y + tall / 2) if fire else 0
            ramp = HOT if v > .62 else WARM if v > .28 else STONE
            front, edge = (2, 3) if dice() > .3 else (1, 2)
            a.rect(ramp[front], x, y, ww - 1, tall - 1)
            a.rect(ramp[edge], x, y, ww - 1, 1)
            a.rect(ramp[edge], x + ww - 2, y, 1, tall - 1)
            a.rect(ramp[1], x, y + tall - 2, ww - 2, 1)
            x += ww


def sky(a, dice):
    for y in range(WALL_Y + 20):
        t = min(.999, y / (WALL_Y + 6)) * (len(SKY) - 1)
        k = int(t)
        for x in range(SCENE_W):
            a.rect(SKY[k + (t - k > bayer(x, y))], x, y)
    for n in range(110):
        a.rect(("#d8c8ff", "#8a78c8", "#5e4e98")[n % 3], int(dice() * SCENE_W), int(dice() ** 1.5 * 96))
    mx, my, r = 128, 98, 37
    for y in range(my - r - 14, my + r + 15):
        for x in range(mx - r - 14, mx + r + 15):
            d = math.hypot(x - mx, y - my)
            if d <= r:
                v = (y - my + r) / (2 * r) * 3
                k = int(v)
                a.rect(("#fff0b8", "#ffd27a", "#ffa850", "#f07a3c")[min(3, k + (v - k > bayer(x, y)))], x, y)
            elif (r + 14 - d) / 14 * .8 > bayer(x, y):
                a.rect("#8a3a62", x, y)
    for x, y, s in ((112, 78, 4), (142, 84, 6), (120, 104, 3), (150, 108, 4), (133, 70, 2)):
        a.paint(a.disc(x, y, s), lambda p, q: "#f0a050" if bayer(p, q) < .5 else None)
    for x0, y, w in ((76, 117, 66), (124, 107, 56), (-22, 98, 60), (206, 84, 74), (232, 88, 60), (330, 112, 84), (400, 60, 46), (40, 48, 34)):
        for x in range(w):
            t = math.sin((x + .5) / w * math.pi)
            for q in range(4):
                if t * 1.3 - q * .24 > bayer(x0 + x, y + q) * .8:
                    a.rect("#6e3060" if q == 0 else "#4a2258", x0 + x, y + q)


def tower(a, x, y, w, dark, lit, roof=0, windows=(), flag=0):
    """A tower of the far keep. y is its top."""
    a.rect(dark, x, y, w, SCENE_H)
    a.rect(lit, x + w - 3, y + 6, 2, 60)
    a.rect(dark, x - 2, y, w + 4, 4)
    a.rect(lit, x - 2, y, w + 4, 1)
    for p in range(x - 2, x + w + 2, 4):
        a.rect(dark, p, y - 3, 2, 3)
    if roof:
        m = a.mask([(x - 3, y - 1), (x + w // 2, y - roof), (x + w + 2, y - 1)])
        a.paint(m, lambda p, q: "#7a2440" if p > x + w // 2 + 1 else "#521a3a")
    for p, q in windows:
        a.rect("#ffc65a", x + p, y + q, 2, 4)
        a.rect("#fff0b8", x + p + 1, y + q, 1, 2)
    if flag:
        top = y - roof - 11
        a.rect("#1a0e2a", x + w // 2, top, 1, 12)
        a.poly(CAPE[2], at(x + w // 2 + 1, top, (0, 0), (flag, 2), (0, 5)))
        a.rect(CAPE[3], x + w // 2 + 1, top + 1, 3, 1)


def keep(a, x):
    d, l = "#2a1640", "#4a2660"
    tower(a, x + 44, 96, 16, d, l, 0, ((5, 18), (9, 34)))
    tower(a, x + 2, 104, 14, d, l, 15, ((4, 12), (8, 28)))
    a.rect(d, x, 126, 62, 60)
    a.rect(l, x + 14, 126, 32, 1)
    tower(a, x + 20, 76, 20, d, l, 22, ((5, 12), (12, 22), (6, 36)), 12)
    tower(a, x + 62, 112, 12, d, l, 13, ((4, 12),))


def outpost(a, x):
    """Two towers and a wall, farther off."""
    d, l = "#331a4c", "#4e2a64"
    a.rect(d, x, 134, 74, 50)
    a.rect(l, x, 134, 74, 1)
    for p in range(x, x + 74, 6):
        a.rect(d, p, 131, 3, 3)
    tower(a, x + 6, 114, 11, d, l, 12, ((4, 10),))
    tower(a, x + 52, 104, 13, d, l, 0, ((4, 12), (7, 24)), 9)


def rampart(a, dice):
    stones(a, 0, WALL_Y, SCENE_W, 7, dice)
    for x in range(0, SCENE_W, 24):
        stones(a, x, WALL_Y - 14, 15, 2, dice, wide=(8, 3))
        cap(a, x - 1, WALL_Y - 15, 17)
        a.rect("#140a20", x + 15, WALL_Y - 13, 1, 13)
        cap(a, x + 16, WALL_Y, 7)
    a.rect("#1a1230", 0, WALK_Y - 3, SCENE_W, 3)


def cap(a, x0, y, w):
    for x in range(x0, x0 + w):
        a.rect("#ffb866" if firelight(x, y) > bayer(x, 1) * 1.1 else "#8a749e", x, y)


def turret(a, x, y, w, rows, dice, banner=False):
    """A round tower at the wall. y is its top."""
    a.rect("#140a20", x - 1, y, w + 2, WALK_Y - y)
    stones(a, x, y + 7, w, rows, dice, fire=False)
    ramp = [rgb(c) for c in STONE]
    for p in range(w):                                          # round: a shade darker towards both sides
        dark = max(1.5 - p / w * 5, 1.1 - (w - 1 - p) / w * 9)
        for q in range(y + 7, WALK_Y - 1):
            c = tuple(int(v) for v in a.a[q, x + p, :3])
            if dark > bayer(p, q) and c in ramp:
                a.rect(STONE[max(0, ramp.index(c) - 1)], x + p, q)
    a.rect("#140a20", x - 4, y - 1, w + 8, 9)
    stones(a, x - 3, y, w + 6, 1, dice, fire=False)
    a.rect("#8a749e", x - 3, y - 1, w + 6)
    for p in range(x - 3, x + w, 14):
        a.rect("#140a20", p - 1, y - 11, 11, 10)
        a.rect(STONE[2], p, y - 10, 9, 9)
        a.rect(STONE[3], p + 7, y - 10, 2, 9)
        a.rect("#8a749e", p, y - 10, 9)
    if banner:
        a.put(flag_of_the_star(x + w // 2, y + 16))
        return
    for q in (y + 20, y + 48):                                  # two slits with a lamp behind them
        a.rect("#140a20", x + w // 2 - 2, q, 6, 13)
        a.rect("#ffc65a", x + w // 2 - 1, q + 1, 4, 11)
        a.rect("#fff0b8", x + w // 2 + 1, q + 1, 2, 5)
        a.rect(STONE[3], x + w // 2 - 3, q + 13, 8, 1)


def flag_of_the_star(x, y):
    """The knight's banner: his red, and the star of his shield in gold."""
    b = Art(SCENE_W, SCENE_H)
    b.poly(CAPE[1], at(x, y, (-12, 0), (12, 0), (12, 46), (8, 42), (4, 50), (0, 44), (-5, 51), (-8, 43), (-12, 47)))
    b.rect(CAPE[2], x - 6, y, 7, 43)
    b.rect(CAPE[2], x + 6, y, 5, 41)
    b.rect("#d89a2c", x - 12, y, 25, 2)
    b.rect("#ffd870", x - 12, y, 25, 1)
    for q in range(-6, 7):
        for p in range(-6, 7):
            if 4.6 <= math.hypot(p, q) < 5.7:
                b.rect("#d89a2c", x + p, y + 20 + q)
    b.rect("#ffe0a0", x, y + 10, 1, 21)
    b.rect("#ffe0a0", x - 8, y + 20, 17, 1)
    b.rect("#ffe0a0", x - 1, y + 18, 3, 5)
    b.rect("#ffe0a0", x - 2, y + 19, 5, 3)
    return b.ink("#140a20")


def brazier(a, x, y):
    """Fire in an iron bowl on the wall. y is the rim."""
    f = Art(SCENE_W, SCENE_H)
    f.poly("#d83a18", at(x, y, (-7, 0), (-8, -6), (-5, -11), (-5, -15), (-1, -12), (1, -20), (4, -13), (7, -14), (8, -6), (7, 0)))
    f.poly("#ff8a24", at(x, y, (-5, 0), (-6, -5), (-3, -9), (0, -9), (1, -14), (4, -9), (6, -5), (5, 0)))
    f.poly("#ffd650", at(x, y, (-3, 0), (-3, -4), (0, -7), (1, -9), (3, -5), (3, 0)))
    f.rect("#fff6c8", x - 1, y - 4, 3, 4)
    a.put(f)
    b = Art(SCENE_W, SCENE_H)
    b.poly("#3a2a30", at(x, y, (-8, 1), (8, 1), (5, 8), (-5, 8)))
    b.rect("#a07a5a", x - 8, y + 1, 17, 1)
    b.rect("#3a2a30", x - 1, y + 8, 3, 6)
    b.rect("#8a6a50", x + 1, y + 8, 1, 6)
    for p, q, w in ((-5, 3, 2), (0, 4, 2), (4, 3, 2)):
        b.rect("#e07a30", x + p, y + q, w, 2)
    a.put(b.ink("#140a1c"))
    for p, q in ((-4, -24), (6, -28), (-8, -33), (10, -19), (1, -39)):
        a.rect("#ffb450", x + p, y + q)


def walk(a, dice):
    """The flagstones he stands on: the nearer the course, the taller."""
    y = WALK_Y
    a.rect("#8a749e", 0, y, SCENE_W)
    a.rect(STONE[3], 0, y + 1, SCENE_W, 2)
    y += 3
    for n, (tall, wide) in enumerate(((7, 26), (9, 34), (12, 44), (15, 56), (18, 70))):
        a.rect(STONE[0], 0, y, SCENE_W, tall)
        x = start = int(dice() * wide)
        while x < start + SCENE_W:
            ww = wide + int(dice() * wide * .5)
            if start + SCENE_W - (x + ww) < wide * .6:
                ww = start + SCENE_W - x
            a.rect(STONE[1], x, y + 1, ww - 1, tall - 1)
            a.rect(STONE[2], x, y + 1, ww - 1, 1)
            for p in range(x, x + ww - 1):                       # the fires shine on the first courses
                for q in range(y + 1, y + tall):
                    v = max(0, 1 - min(abs((p - fx + SCENE_W / 2) % SCENE_W - SCENE_W / 2) for fx, _ in FIRES) / 62) * max(0, 1 - (q - WALK_Y) / 34)
                    if v * .9 > bayer(p, q):
                        a.rect("#75444a" if q == y + 1 else "#4e3044", p, q)
            for _ in range(2):
                a.rect(STONE[2], x + 4 + dice() * (ww * .5), y + 3 + dice() * (tall - 5), 4 + dice() * ww * .25)
            x += ww
        y += tall


def scene():
    a, dice = Art(SCENE_W, SCENE_H, wrap=True), Dice(11)
    sky(a, dice)
    for c, y, waves in (("#4a2050", 134, ((7, 2, .4), (3, 5, 1), (1.2, 13, 0))), ("#321844", 146, ((6, 3, 2), (2, 7, .3), (1, 17, 1)))):
        if y == 146:
            outpost(a, 236)
            keep(a, 14)
        for x in range(SCENE_W):
            a.rect(c, x, y + ripple(x, *waves), 1, 60)
    rampart(a, dice)
    turret(a, 9, 126, 59, 11, dice, banner=True)
    turret(a, 330, 139, 45, 9, dice)
    for x, y in FIRES:
        brazier(a, x, y - 1)
    walk(a, dice)
    return a.image().convert("RGB")


# ---- Files -----------------------------------------------------------------------------------------------

def figures():
    yield "character-warden", strip(knight)
    for name in MACHINES:
        yield f"computer-{name}", strip(computer(name, True))
        yield f"computer-{name}-asleep", strip(computer(name, False))


def step_of(im, i):
    return im.crop((W * i, 0, W * (i + 1), H))


def big(im, k):
    return im.resize((im.width * k, im.height * k), Image.NEAREST)


def gif(im, path, k=4, ground="#2b2d42"):
    """One loop on a ground of one colour."""
    steps = []
    for i in range(STEPS):
        f = Image.new("RGBA", (W, H), ground)
        f.alpha_composite(step_of(im, i))
        steps.append(big(f.convert("RGB"), k).quantize(128, dither=Image.Dither.NONE))
    steps[0].save(path, save_all=True, append_images=steps[1:], duration=STEP_MS, loop=0, disposal=1)


def sheet(done, back, path):
    """Each loop at four times its size, first steps at 1x and 2x on four grounds, and the scene with its figures."""
    top, grounds = len(done) * H * 4, 490
    out = Image.new("RGBA", (W * STEPS * 4, top + grounds + SCENE_H * 4), "#2b2d42")
    for n, im in enumerate(done.values()):
        out.alpha_composite(big(im, 4), (0, n * H * 4))
    for n, ground in enumerate(("#000020", "#c0c0c0", "#ffffff", "#8a3a62")):
        x = n * W * 8
        out.paste(ground, (x, top, x + W * 8, top + grounds))
        for j, im in enumerate(done.values()):
            out.alpha_composite(step_of(im, 0), (x + 20 + j * 104, top + 12))
            out.alpha_composite(big(step_of(im, 0), 2), (x + (j % 4) * 192, top + 116 + (j // 4) * 184))
    view = Image.new("RGBA", (W * STEPS, SCENE_H))
    for x in (0, SCENE_W):                                       # the scene beside itself, to show that it repeats
        view.paste(back, (x, 0))
    for name, x, y in (("computer-station", 12, 172), ("character-warden", 84, 180), ("computer-mac", 210, 172), ("computer-pc-asleep", 520, 172)):
        view.alpha_composite(step_of(done[name], 0), (x, y))
    out.alpha_composite(big(view, 4), (0, top + grounds))
    out.convert("RGB").save(path)


def main():
    args = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    args.add_argument("out", type=pathlib.Path, help="the folder for the pictures")
    args.add_argument("--review", action="store_true", help="also write a GIF of each loop and sheet-4x.png")
    args = args.parse_args()
    args.out.mkdir(parents=True, exist_ok=True)
    done, back = dict(figures()), scene()
    for name, im in {**done, "scene-warden": back}.items():
        im.save(args.out / f"{name}.png", optimize=True)
        im.save(args.out / f"{name}.webp", lossless=True, quality=100, method=6)
    if args.review:
        for name, im in done.items():
            gif(im, args.out / f"{name}.gif")
        sheet(done, back, args.out / "sheet-4x.png")


if __name__ == "__main__":
    main()
