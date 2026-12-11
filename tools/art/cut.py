#!/usr/bin/env python3
"""Cut the white background out of drawn icons and write their large sources.

Usage: cut.py RAW_DIR [ID ...]

For each RAW_DIR/<id>.png that gen_icons.py drew: remove only the white connected to the image
border, keeping interior whites opaque, with a 2-pixel band beside the background taken from
white to alpha for smooth edges (the flood fill the site's existing art used, alpha2.py). The art
is then cropped to what is left, centred on a square with a margin of 1/32 of its side, and
scaled to SIZE pixels and reduced to at most 256 colours with alpha. It is written to
web/img/icons/<id>.png as a palette PNG, and the same pixels to <id>.webp as a lossless WebP, as
the site's other pixel art is.
"""
import json
import pathlib
import sys

import numpy as np
from PIL import Image, ImageDraw, ImageFilter

HERE = pathlib.Path(__file__).resolve().parent
ICONS = HERE.parent.parent / "web" / "img" / "icons"
SIZE = 256


def cut(im, white_is_background=False):
    """The border flood fill: white that touches the border goes clear, interior white stays. An
    icon whose design has no white (white_is_background in prompts.json) loses every white, so
    no pocket of background stays trapped between its parts."""
    a = np.asarray(im.convert("RGB")).astype(np.float64) / 255.0
    near_white = a.min(axis=2) >= 0.94
    mask = Image.fromarray((near_white * 255).astype(np.uint8)).copy()
    w, h = mask.size
    for seed in [(0, 0), (w - 1, 0), (0, h - 1), (w - 1, h - 1), (w // 2, 0), (w // 2, h - 1), (0, h // 2), (w - 1, h // 2)]:
        if mask.getpixel(seed) == 255:
            ImageDraw.floodfill(mask, seed, 128)
    bg = near_white if white_is_background else np.asarray(mask) == 128
    band = (np.asarray(Image.fromarray((bg * 255).astype(np.uint8), "L").filter(ImageFilter.MaxFilter(5))) > 0) & ~bg
    alpha = np.ones(bg.shape)
    alpha[bg] = 0.0
    c2a = np.clip((np.max(1.0 - a, axis=2) - 0.02) / 0.98, 0, 1)
    alpha[band] = c2a[band]
    safe = np.where(alpha[..., None] > 0, alpha[..., None], 1)
    rgb = np.where(band[..., None], np.clip((a - (1 - alpha[..., None])) / safe, 0, 1), a)
    return Image.fromarray(np.round(np.dstack([rgb, alpha]) * 255).astype(np.uint8), "RGBA"), bg.mean()


def square(im):
    """Crop to the opaque art and centre it on a clear square with a margin of 1/32 of the side."""
    box = im.getchannel("A").point(lambda v: 255 if v >= 16 else 0).getbbox()
    art = im.crop(box)
    side = max(art.size)
    side += 2 * max(1, side // 32)
    canvas = Image.new("RGBA", (side, side), (0, 0, 0, 0))
    canvas.paste(art, ((side - art.width) // 2, (side - art.height) // 2))
    return canvas


def main():
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    raw = pathlib.Path(sys.argv[1])
    spec = json.loads((HERE / "prompts.json").read_text(encoding="utf-8"))
    drawn = {ic["id"]: ic for ic in spec["icons"] if ic.get("subject")}
    ids = sys.argv[2:] or list(drawn)
    ICONS.mkdir(parents=True, exist_ok=True)
    for icon_id in ids:
        im, bg = cut(Image.open(raw / (icon_id + ".png")), drawn[icon_id].get("white_is_background", False))
        big = square(im).resize((SIZE, SIZE), Image.Resampling.LANCZOS)
        small = big.quantize(colors=256, method=Image.Quantize.FASTOCTREE)
        small.save(ICONS / (icon_id + ".png"), optimize=True)
        small.convert("RGBA").save(ICONS / (icon_id + ".webp"), "WEBP", lossless=True, quality=100, method=6)
        print(f"cut {icon_id}: background {bg:.2f}, source {SIZE}x{SIZE}")


if __name__ == "__main__":
    main()
