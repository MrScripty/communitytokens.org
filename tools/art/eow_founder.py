#!/usr/bin/env python3
"""Make the EoW Founder banner from the EoW Member banner's own art.

Usage: eow_founder.py [--check]

Reads tools/art/src/eow-member.png (cut by eow_badges.py) and writes
tools/art/src/eow-founder-banner.png, which the badge composer (tools/cmd/badges) scales to the
88x31 EoW Founder at 1x, 2x and 4x with the filter it uses for Member. The banner keeps Member's
logo, its "EoW" and its frame shape, so the two badges match, and recolours them to the Founder's
gold and black: the frame's light and blue rings become a gold ramp, the face becomes black, and
"Member" is replaced by "Founder" set in Pixelify Sans Bold (web/fonts) at the height of Member's
capitals, drawn at 4x and scaled down, in the column and baseline Member's word occupies.

With --check the script writes nothing and exits 1 unless the file on disk equals what it would
write, byte for byte.

Needs Python 3 with Pillow, numpy and scipy (built with Pillow 11.2.1, numpy 2.2.5, scipy 1.15.3).
"""
import io
import pathlib
import sys

import numpy as np
from PIL import Image, ImageDraw, ImageFont
from scipy.ndimage import distance_transform_edt

HERE = pathlib.Path(__file__).resolve().parent
SRC = HERE / "src"
FONT = HERE.parent.parent / "web" / "fonts" / "PixelifySans.ttf"
OUT = SRC / "eow-founder-banner.png"

FRAME_REACH = 36  # pixels in from the banner's edge that the frame can reach
WORD_ROWS = (160, 262)  # the rows Member's second word sits in
WORD_COLS = (340, 729)  # the columns it may use, inside the frame
CAPS = (168, 251)  # first and last row of Member's capital M
WORD_X = (352, 719)  # first and last column of Member's word
STROKE = 1 # pixels added to each side of every stroke, to match Member's lettering
SUPER = 4  # the text is drawn at this multiple and scaled down

# Gold ramp by luminance of the Member frame pixel: (luminance, colour). The site's --gold is the
# middle stop.
RAMP = [(0, (90, 55, 0)), (100, (176, 120, 0)), (150, (240, 192, 0)), (240, (255, 235, 140))]


def gold(lum):
    xs = [s[0] for s in RAMP]
    return np.stack([np.interp(lum, xs, [s[1][k] for s in RAMP]) for k in range(3)], axis=-1)


def recolour(member):
    rgb = member[:, :, :3].astype(float)
    alpha = member[:, :, 3]
    lum = 0.299 * rgb[:, :, 0] + 0.587 * rgb[:, :, 1] + 0.114 * rgb[:, :, 2]
    # Distance to the nearest clear pixel, counting the space past the array's border as clear.
    edge = distance_transform_edt(np.pad(alpha > 0, 1))[1:-1, 1:-1]
    # How much of the pixel is frame: bright blue or light, within reach of the edge.
    frame = np.clip((rgb[:, :, 1] - 40) / 60, 0, 1) * (edge <= FRAME_REACH)
    # The face is black; the logo's white and near-white stay white.
    white = np.clip((rgb.min(axis=2) - 40) / 150, 0, 1)
    face = np.repeat(white[:, :, None] * 255, 3, axis=2)
    out = frame[:, :, None] * gold(lum) + (1 - frame[:, :, None]) * face
    return np.dstack([np.rint(out).clip(0, 255).astype(np.uint8), alpha])


def word(text, height, width):
    """White text on black, `width` x `height` wide at 1x: capitals `height` rows tall."""
    font = ImageFont.truetype(str(FONT), 100)
    font.set_variation_by_axes([700])
    cap = font.getbbox("F")
    size = round(100 * (height - 2 * STROKE) * SUPER / (cap[3] - cap[1]))
    font = ImageFont.truetype(str(FONT), size)
    font.set_variation_by_axes([700])
    box = font.getbbox(text, stroke_width=STROKE * SUPER)
    ink = Image.new("L", (box[2] - box[0], box[3] - box[1]), 0)
    ImageDraw.Draw(ink).text((-box[0], -box[1]), text, font=font, fill=255, stroke_width=STROKE * SUPER, stroke_fill=255)
    # Fit the word to the column Member's word fills, squeezing across when it is wider.
    ink = ink.resize((width, ink.height // SUPER), Image.LANCZOS)
    return np.asarray(ink).astype(float) / 255, box


def build(member_path):
    member = np.asarray(Image.open(member_path).convert("RGBA"))
    out = recolour(member)
    r0, r1 = WORD_ROWS
    c0, c1 = WORD_COLS
    out[r0:r1, c0:c1, :3] = 0
    height = CAPS[1] - CAPS[0] + 1
    width = WORD_X[1] - WORD_X[0] + 1
    ink, _ = word("Founder", height, width)
    # Set the word with the first capital's top on Member's capital row.
    top = CAPS[0]
    rows = min(ink.shape[0], out.shape[0] - top)
    region = out[top:top + rows, WORD_X[0]:WORD_X[0] + width, :3].astype(float)
    mix = ink[:rows, :, None]
    out[top:top + rows, WORD_X[0]:WORD_X[0] + width, :3] = np.rint(region * (1 - mix) + 255 * mix).astype(np.uint8)
    buf = io.BytesIO()
    Image.fromarray(out, "RGBA").save(buf, "PNG", optimize=True)
    return buf.getvalue()


def main():
    check = sys.argv[1:] == ["--check"]
    if sys.argv[1:] and not check:
        sys.exit(__doc__)
    body = build(SRC / "eow-member.png")
    if check:
        if not OUT.exists() or OUT.read_bytes() != body:
            sys.exit("%s differs from what eow_founder.py makes" % OUT)
        print("%s matches" % OUT.name)
        return
    OUT.write_bytes(body)
    print("%s: %d bytes" % (OUT.name, len(body)))


main()
