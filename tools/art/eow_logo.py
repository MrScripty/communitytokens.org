#!/usr/bin/env python3
"""Cut the Economy of Wisdom logo from the supplied Member banner and write the library's eow-logo.

Usage: eow_logo.py [--check]

Reads tools/art/src/eow-member.png (cut by eow_badges.py). The banner's logo, the white figure
holding the globe inside its open ring, sits at the left of the banner; its white is kept and
everything else, the blue face and the frame, is dropped. The mark is white on clear with a
black outline (OUTLINE_LARGE px at the large size, one pixel on the master) so it reads on light
grounds as well as dark ones. It writes:

* web/img/icons/eow-logo.png and .webp: the large source, 256 x 256, soft edges.
* web/img/icons/eow-logo-24.png: the 24 x 24 master, drawn by hand (MASTER_ROWS): its pixels are clear, white or black.

master.py lists the icon in icons.json as supplied art (prompts.json: "supplied").

With --check the script writes nothing and exits 1 unless every file on disk equals what it would
write, byte for byte.

Needs Python 3 with Pillow, numpy and scipy (built with Pillow 11.2.1, numpy 2.2.5, scipy 1.15.3).
"""
import io
import pathlib
import sys

import numpy as np
from PIL import Image
from scipy.ndimage import binary_dilation, center_of_mass, distance_transform_edt, label

HERE = pathlib.Path(__file__).resolve().parent
MEMBER = HERE / "src" / "eow-member.png"
ICONS = HERE.parent.parent / "web" / "img" / "icons"

LOGO = (36, 32, 334, 324)  # left, top, right, bottom of the banner's logo, inside its frame
SLIVER_X = 12  # a white part whose centre is nearer the crop's left edge than this is frame
SIZE = 256  # the large source's side
MARGIN = 14  # clear space round the mark at the large size, room for its outline
OUTLINE_LARGE = 5  # outline width at the large size
N = 24  # the master's side
MASTER_ROWS = [
    "...............####...",
    ".......#####..######..",
    "....###......###.####.",
    "...##........###.####.",
    "..##.....###.#......#.",
    ".##......###.###.####.",
    "##.......###..##.###..",
    "##........##.######...",
    "##......#######.......",
    "##......######......##",
    "##.....######.......##",
    "##....#######.......##",
    "##...########.......##",
    "##.....#######......##",
    "##....#########....###",
    ".##..###########...##.",
    "..##..##########..##..",
    "...##..########.###...",
    "....###........###....",
    ".....############.....",
    "......##########......",
    "........######........",
]  # the master's white, drawn by hand on a 22 x 22 grid inside the outline's one-pixel border


def logo_mask():
    """The logo's white as a 0 to 1 mask, cropped to its ink."""
    a = np.asarray(Image.open(MEMBER).convert("RGBA")).astype(float)
    l, t, r, b = LOGO
    crop = a[t:b, l:r]
    mask = np.clip((crop[:, :, :3].min(axis=2) - 90) / 110, 0, 1) * (crop[:, :, 3] > 0)
    # Slivers of the frame's inner bevel stand at the crop's left edge; the logo's own parts start
    # further in.
    parts, n = label(mask > 0.5, structure=np.ones((3, 3)))
    for i in range(1, n + 1):
        if center_of_mass(parts == i)[1] < SLIVER_X:
            mask[parts == i] = 0
    ys, xs = np.where(mask > 0.5)
    return mask[ys.min():ys.max() + 1, xs.min():xs.max() + 1]


def fit(mask, side):
    """The mask scaled to fit a side x side square, centred on it."""
    h, w = mask.shape
    k = side / max(h, w)
    size = (max(1, round(w * k)), max(1, round(h * k)))
    im = Image.fromarray(np.rint(mask * 255).astype(np.uint8), "L").resize(size, Image.BOX if k < 1 else Image.LANCZOS)
    return im


def large(mask):
    side = SIZE - 2 * MARGIN
    im = fit(mask, side)
    canvas = np.zeros((SIZE, SIZE))
    ox, oy = (SIZE - im.width) // 2, (SIZE - im.height) // 2
    canvas[oy:oy + im.height, ox:ox + im.width] = np.asarray(im) / 255.0
    # The outline is the distance to the white: full inside OUTLINE_LARGE, fading over one pixel.
    dist = distance_transform_edt(canvas < 0.5)
    ring = np.clip(OUTLINE_LARGE + 0.5 - dist, 0, 1)
    alpha = np.maximum(canvas, ring)
    # Black under, white over: where the white covers, the pixel is white.
    white = canvas
    out = np.zeros((SIZE, SIZE, 4))
    out[:, :, :3] = white[:, :, None] * 255
    out[:, :, 3] = alpha * 255
    return Image.fromarray(np.rint(out).clip(0, 255).astype(np.uint8), "RGBA")


def master():
    """The 24 x 24 master: the hand-drawn white, a one-pixel black outline round it.

    Downsampling the 256 px source leaves a noisy mass at this size, so the figure, the globe and
    the ring are drawn on the pixel grid with strokes two or more pixels wide.
    """
    white = np.zeros((N, N), bool)
    for y, row in enumerate(MASTER_ROWS):
        for x, c in enumerate(row):
            white[y + 1, x + 1] = c == "#"
    around = binary_dilation(white, structure=np.ones((3, 3), bool)) & ~white
    out = np.zeros((N, N, 4), dtype=np.uint8)
    out[white] = (255, 255, 255, 255)
    out[around] = (0, 0, 0, 255)
    return Image.fromarray(out, "RGBA")


def encode(im, **kw):
    buf = io.BytesIO()
    im.save(buf, **kw)
    return buf.getvalue()


def files():
    mask = logo_mask()
    big = large(mask)
    return {
        ICONS / "eow-logo.png": encode(big, format="PNG", optimize=True),
        ICONS / "eow-logo.webp": encode(big, format="WEBP", lossless=True, quality=100, method=6),
        ICONS / "eow-logo-24.png": encode(master(), format="PNG", optimize=True),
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
