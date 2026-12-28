#!/usr/bin/env python3
"""Makes the two scenes that the gateway draws link previews on, from the site's own art.

    python3 tools/art/previews.py

It writes internal/preview/art/roof.png, a roof over Vancouver at night with a smiling computer and an
empty sign, for a Hero Profile; and shelf.png and shelf-lit.png, a lamp over an empty place on the shelf
of the showcase, for a maker's game or app. The lit one has the lime light that a box played by community
computers throws. The Go code in internal/preview knows the places in them.

Each file is a palette PNG and comes out the same on each run (Pillow 11.2.1).
"""
from pathlib import Path

from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parents[2]
SHOP = ROOT / "web/img/showcase"
OUT = ROOT / "internal/preview/art"
W, H = 1200, 630
NEAR = Image.Resampling.NEAREST
INK = (5, 5, 26, 255)


def art(name):
    return Image.open(SHOP / (name + ".webp")).convert("RGBA")


def shade(im, colour, part):
    return Image.blend(im, Image.new("RGBA", im.size, (*colour, 255)), part)


def tile(im, piece, box):
    x0, y0, x1, y1 = box
    layer = Image.new("RGBA", (x1 - x0, y1 - y0))
    for y in range(0, y1 - y0, piece.height):
        for x in range(0, x1 - x0, piece.width):
            layer.paste(piece, (x, y))
    im.alpha_composite(layer, (x0, y0))


def fade(im, by):
    im = im.copy()
    im.putalpha(im.getchannel("A").point(lambda a: round(a * by)))
    return im


def checker(im, corners, colour=(2, 4, 28, 255)):
    """A shadow in a pattern of dots, as the shelf of the showcase has it."""
    mask = Image.new("1", im.size)
    ImageDraw.Draw(mask).polygon(corners, fill=1)
    px, on = im.load(), mask.load()
    x0, y0, x1, y1 = mask.getbbox()
    for y in range(y0, y1):
        for x in range(x0, x1):
            if on[x, y] and (x // 2 + y // 2) % 2 == 0:
                px[x, y] = colour


def save(im, name, colours):
    out = im.convert("RGB").quantize(colours, method=Image.Quantize.MEDIANCUT, kmeans=4, dither=Image.Dither.NONE)
    out.save(OUT / (name + ".png"), optimize=True)
    print(name, (OUT / (name + ".png")).stat().st_size)


# ---- The shelf ----

FRONT = (150, 76, 470, 510)  # the front of the box, as internal/preview/maker.go places it


def shelf(lit):
    x0, y0, x1, y1 = FRONT
    mid = 287  # under the lamp
    im = Image.new("RGBA", (W, H))
    tile(im, shade(art("wall"), (2, 3, 26), 0.5), (0, 0, W, H))
    im.alpha_composite(art("cone").crop((0, 0, 480, 54)), (mid - 240, 26))  # the box hides the rest
    im.alpha_composite(art("spot"), (mid - 39, 0))
    top = y1 - 48
    tile(im, shade(art("board").resize((774, 92), NEAR), (10, 3, 20), 0.5), (0, top, W, top + 92))
    under = Image.new("RGBA", im.size)
    d = ImageDraw.Draw(under)
    d.rectangle((0, top + 92, W, top + 101), fill=(2, 4, 28, 196))
    d.rectangle((0, top + 102, W, top + 113), fill=(2, 4, 28, 90))
    im.alpha_composite(under)
    im.alpha_composite(art("woodlight").resize((540, 90), NEAR), (mid - 259, y1 - 48))
    if lit:
        im.alpha_composite(art("strip-glow").resize((480, 124), NEAR), (mid - 232, y1 + 44 - 124))
    checker(im, [(x0 + 16, y0 + 30), (x1 + 26, y0 + 30), (x1 + 26, y1 - 14), (x0 + 16, y1 - 14)])
    checker(im, [(x0 - 3, y1 - 17), (x1 + 19, y1 - 17), (x1 + 34, y1 + 9), (x0 + 8, y1 + 9)])
    return im


# ---- The roof ----

DOT = 4  # the computer is drawn in dots of four


def computer():
    """The smiling computer of the front page's map, large, with a hero's mask and cape."""
    im = Image.new("RGBA", (97, 88))
    d = ImageDraw.Draw(im)

    def r(x, y, w, h, c):
        d.rectangle((x, y, x + w - 1, y + h - 1), fill=c)

    # The cape hangs from behind the case, down to the roof, and the wind lifts it to the left.
    red, deep, light = "#e8364f", "#96142e", "#ff8a96"
    cape = [(31, 5), (24, 13), (19, 25), (11, 34), (0, 37), (5, 45), (2, 52), (9, 57), (8, 65), (16, 69), (17, 77), (25, 78), (29, 85),
            (38, 81), (48, 85), (78, 85), (84, 80), (91, 83), (95, 72), (95, 52), (90, 20)]
    d.polygon(cape, fill=red)
    for fold in ([(24, 18), (20, 34), (9, 44)], [(25, 34), (20, 50), (13, 61)], [(27, 50), (26, 64), (21, 73)], [(36, 60), (35, 72), (31, 80)],
                 [(82, 60), (84, 70), (82, 77)]):
        d.line(fold, fill=deep, width=3)
    for shine in ([(24, 14), (20, 27), (12, 36), (4, 39)], [(26, 58), (31, 66), (32, 76)], [(90, 60), (91, 74)]):
        d.line(shine, fill=light, width=2)
    d.line([*cape, cape[0]], fill=INK, width=2)

    x, w, h = 26, 70, 57  # the case
    d.rounded_rectangle((x, 0, x + w - 1, h - 1), 2, fill=INK)
    r(x + 1, 1, w - 2, h - 2, "#d8cfb4")
    r(x + 1, 1, w - 2, 2, "#fbf5de")
    r(x + 1, 1, 2, h - 2, "#fbf5de")
    r(x + w - 3, 3, 2, h - 4, "#a0967a")
    r(x + 3, h - 3, w - 4, 2, "#a0967a")
    sx, sy, sw, sh = x + 6, 5, w - 12, h - 15  # the screen in its rim
    r(sx, sy, sw, sh, "#8a8068")
    r(sx + 1, sy + 1, sw - 1, sh - 1, "#fbf5de")
    r(sx + 1, sy + 1, sw - 2, sh - 2, INK)
    r(sx + 3, sy + 3, sw - 6, sh - 6, "#39ff14")
    r(sx + 3, sy + 3, sw - 6, 2, "#b9ff9f")
    r(sx + 3, sy + 3, 2, sh - 6, "#8dff6c")
    r(sx + 3, sy + sh - 5, sw - 6, 2, "#22c20a")
    r(sx + sw - 5, sy + 5, 2, sh - 8, "#22c20a")
    mid = x + w // 2
    r(mid - 21, 13, 42, 10, INK)  # the mask
    r(mid - 19, 12, 38, 12, INK)
    r(mid - 18, 24, 13, 2, INK)
    r(mid + 5, 24, 13, 2, INK)
    for ex in (mid - 15, mid + 6):  # the eyes, which look at whoever opens the link
        r(ex, 15, 9, 7, "#ffffff")
        r(ex + 3, 16, 4, 5, INK)
        r(ex + 5, 17, 1, 1, "#ffffff")
    for a, y, long in ((-15, 30, 3), (12, 30, 3), (-13, 32, 4), (9, 32, 4), (-10, 34, 20)):  # the smile
        r(mid + a, y, long, 3, INK)
    for i in range(5):  # the slots and the lamps
        r(x + 8 + 3 * i, h - 7, 1, 3, "#5d5644")
    for lx, c in ((x + w - 20, "#ff9a1f"), (x + w - 13, "#39ff14")):
        r(lx, h - 7, 4, 3, INK)
        r(lx + 1, h - 6, 2, 1, c)

    r(mid - 12, h, 24, 18, INK)  # the neck, the belt and the foot
    r(mid - 11, h, 22, 17, "#a0967a")
    r(mid - 11, h, 22, 2, "#5d5644")
    r(mid - 13, 63, 26, 8, INK)
    r(mid - 12, 64, 24, 6, "#ffd21f")
    r(mid - 12, 68, 24, 2, "#b97a00")
    r(mid - 5, 62, 10, 10, INK)
    r(mid - 4, 63, 8, 8, "#39ff14")
    r(mid - 4, 63, 8, 1, "#d8ffc8")
    r(mid - 1, 64, 2, 2, INK)  # the mark of the community's token
    r(mid - 3, 68, 2, 2, INK)
    r(mid + 1, 68, 2, 2, INK)
    d.rounded_rectangle((mid - 25, 75, mid + 24, 86), 1, fill=INK)
    r(mid - 24, 76, 48, 9, "#d8cfb4")
    r(mid - 24, 76, 48, 2, "#fbf5de")
    r(mid - 24, 83, 48, 2, "#a0967a")
    return im.resize((im.width * DOT, im.height * DOT), NEAR)


SIGN = (416, 28, 1176, 478)  # the sign's edge; internal/preview/hero.go writes inside it
ROOF = 566


def roof():
    # The city stands in dots of two, since the finished picture has to stay small as a PNG.
    city = Image.open(SHOP / "city-night-large.webp").convert("RGB")
    city = city.crop((0, 120, 1140, 718)).resize((W // 2, H // 2), Image.Resampling.LANCZOS)
    city = city.quantize(80, method=Image.Quantize.MEDIANCUT, kmeans=4, dither=Image.Dither.NONE)
    im = city.convert("RGBA").resize((W, H), NEAR)
    x0, y0, x1, y1 = SIGN
    im.alpha_composite(fade(art("neon").resize((1200, 780), NEAR), 0.6).crop((0, 0, W - 200, H)), (200, 0))
    im.alpha_composite(fade(art("neon").resize((600, 520), NEAR), 0.7).crop((60, 0, 600, 520)), (0, 90))

    d = ImageDraw.Draw(im)
    for px in (x0 + 60, x0 + 290, x1 - 306, x1 - 76):  # the posts
        d.rectangle((px, y1, px + 15, ROOF), fill="#14101f")
        d.rectangle((px + 4, y1, px + 11, ROOF), fill="#3b3150")
        d.rectangle((px + 4, y1, px + 5, ROOF), fill="#5c4d78")
    d.rectangle((x0 + 60, y1 + 40, x1 - 61, y1 + 51), fill="#14101f")
    d.rectangle((x0 + 60, y1 + 42, x1 - 61, y1 + 47), fill="#3b3150")

    tile(im, art("cornice").resize((64, 96), NEAR), (0, ROOF, W, H))
    im.alpha_composite(art("strip-glow").resize((520, 96), NEAR), (0, ROOF - 40))
    pc = computer()
    im.alpha_composite(pc, (8, ROOF + 12 - pc.height))
    cat = art("cast-cat")
    cat = cat.crop((cat.width // 2, 0, cat.width, cat.height))
    cat = cat.resize((cat.width * 2, cat.height * 2), NEAR)
    im.alpha_composite(cat, (x1 - 210, ROOF - cat.height + 6))

    d.rectangle((x0 - 6, y0 - 6, x1 + 5, y1 + 5), fill="#14101f")  # the sign
    d.rectangle((x0 - 2, y0 - 2, x1 + 1, y1 + 1), fill="#3b3150")
    d.rectangle((x0 + 2, y0 + 2, x1 - 3, y1 - 3), fill="#05071f")
    for i, c in enumerate(("#0c5a10", "#1f9c12", "#39ff14", "#d8ffc8", "#39ff14", "#1f9c12", "#0c5a10")):
        g = 6 + 2 * i
        d.rectangle((x0 + g, y0 + g, x1 - 1 - g, y1 - 1 - g), outline=c, width=2)
    return im


if __name__ == "__main__":
    OUT.mkdir(parents=True, exist_ok=True)
    save(shelf(False), "shelf", 128)
    save(shelf(True), "shelf-lit", 160)
    save(roof(), "roof", 144)
