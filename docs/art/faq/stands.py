"""The backs of the five stands in the booth, 128 by 90 each: python3 stands.py <folder> [sheet.png]"""
import os, sys
from kit import *


def back(dark, mid, light):
    s = Scene()
    s.r(0, 0, W, H, dark)
    s.glow(80, 20, 100, 92, mid, 1.7)
    s.glow(80, 14, 66, 62, light, 1.2)
    for x in range(20, W, 24):
        s.r(x, 0, 1, H, tuple(int(v * .82) for v in rgb(mid)))
    return s


def new():
    s = back('#123a4a', '#1f6a70', '#6cc0a0')
    # a string of flags, a sign that says hello, and a board with questions
    for i, x in enumerate(range(16, 144, 15)):
        y = 9 + (0, 2, 3, 4, 4, 4, 3, 2, 0)[i % 9]
        s.l(x, y, x + 15, 9 + (2, 3, 4, 4, 4, 3, 2, 0, 0)[i % 9], WHITE)
        s.poly([(x + 3, y + 1), (x + 12, y + 1), (x + 7, y + 10)], (RED, GOLD, LIME, SKY)[i % 4], INK)
    s.box(20, 26, 36, 22, BLUE, INK, SKY)
    s.text(26, 33, 'Hello', WHITE, NAVY)
    s.box(104, 24, 32, 32, WOOD, INK, WOODL)
    s.r(107, 27, 26, 26, '#b07a45')
    for x, y, c in ((109, 29, PAPER), (121, 33, GOLD), (110, 41, '#ffd9e0'), (122, 43, '#d9f0ff')):
        s.box(x, y, 10, 10, c, INK)
        s.art(['.bb.', 'b..b', '..b.', '....', '..b.'], {'b': NAVY}, x + 3, y + 3)
    return s


def share():
    s = back('#2b1c5a', '#5a3f9c', '#a87ad8')
    s.shelf(32, 16, 128, 5)
    s.computer(20, 32, 'smile')
    s.computer(114, 32, 'smile', 'mac', body='#c9ced9')
    s.r(16, 60, 128, 3, INK)
    for x in (28, 126):
        s.box(x, 46, 12, 14, PAPER, INK, WHITE, BEIGED)
        s.r(x + 3, 51, 1, 4, INK)
        s.r(x + 8, 51, 1, 4, INK)
    return s


def makers():
    s = back('#6b1f3a', '#b03a55', '#f08a70')
    for y in (28, 58):
        s.shelf(y, 16, 128, 5)
    n = 0
    for x, y, w, h, c in ((19, 28, 12, 20, SKY), (33, 28, 14, 24, '#8b2fc9'), (112, 28, 13, 22, '#3fbf3a'), (127, 28, 14, 18, GOLD), (19, 58, 15, 22, AMBER), (36, 58, 9, 18, '#d48bff'), (114, 58, 11, 20, RED), (127, 58, 14, 23, SKY)):
        s.box(x, y - h, w, h, c, INK, WHITE)
        s.r(x + 1, y - 4, w - 2, 2, LIME)
    return s


def code():
    s = back('#0f2f5a', '#1f5aa0', '#5ca8e0')
    s.box(20, 6, 120, 44, WOOD, INK, WOODL)
    s.box(23, 9, 114, 38, '#123526', INK)
    s.text(34, 14, '/v1', LIMEL, None, 2)
    s.r(28, 34, 26, 1, '#7fb09a')
    s.r(28, 38, 18, 1, '#7fb09a')
    for i, w in enumerate((18, 12, 20, 9)):
        s.r(112 + i % 2 * 3, 15 + i * 6, w, 1, '#7fb09a')
    return s


def careful():
    s = back('#1f4a2a', '#3a8a4a', '#a0d070')
    s.poly([(26, 10), (42, 6), (58, 10), (56, 34), (42, 46), (28, 34)], BLUE, INK)
    s.poly([(42, 6), (58, 10), (56, 34), (42, 46)], '#46b0ff', INK)
    s.heart(38, 20, RED, PINK, REDD)
    s.box(102, 8, 36, 34, WOOD, INK, WOODL)
    s.box(105, 11, 30, 28, '#2c150c', INK)
    s.key(108, 14)
    s.key(116, 23)
    s.key(108, 31)
    return s


out = sys.argv[1]
S = Image.new('RGB', (3 * 392, 2 * 278), (255, 255, 255))
for i, fn in enumerate((new, share, makers, code, careful)):
    im = fn().im.crop((16, 0, 144, 90))
    im.save(os.path.join(out, 'stand-' + fn.__name__ + '.webp'), lossless=True, quality=100, method=6)
    S.paste(im.resize((384, 270), 0), (i % 3 * 392, i // 3 * 278))
if len(sys.argv) > 2:
    S.save(sys.argv[2])
