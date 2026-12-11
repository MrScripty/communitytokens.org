"""Assembles the live walk's screenshots and terminal output into one GIF.

Usage: python3 walk_gif.py DIR

DIR holds the frames and frames.tsv, which the live walk (test/browser/live_test.go) writes: one
line per frame, "<file>\t<milliseconds>\t<caption>". A .png is a screenshot, scaled to fit; a .txt
is the producer's terminal, drawn as one. Each frame sits on a 1280x800 canvas above a caption
bar. The GIF is written to DIR/walk.gif. Needs Pillow.
"""

import sys
import textwrap
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

WIDTH, HEIGHT, BAR = 1280, 800, 56
BACKGROUND = (28, 28, 30)
CAPTION = (245, 245, 245)
TERMINAL_BG = (12, 12, 12)
TERMINAL_FG = (210, 230, 210)


def mono(size: int) -> ImageFont.ImageFont:
    for name in ("Menlo.ttc", "/System/Library/Fonts/Menlo.ttc", "DejaVuSansMono.ttf"):
        try:
            return ImageFont.truetype(name, size)
        except OSError:
            continue
    return ImageFont.load_default(size=size)


def terminal(path: Path, room: tuple[int, int]) -> Image.Image:
    """Draws the end of a terminal transcript, as much as fits, wrapped at the window's width."""
    font = mono(18)
    pad, step = 24, 24
    cols = (room[0] - 2 * pad) // max(1, round(font.getlength("M")))
    rows = (room[1] - 2 * pad) // step
    lines = []
    for raw in path.read_text(encoding="utf-8", errors="replace").splitlines():
        lines.extend(textwrap.wrap(raw, cols) or [""])
    lines = lines[-rows:]
    img = Image.new("RGB", room, TERMINAL_BG)
    draw = ImageDraw.Draw(img)
    for i, line in enumerate(lines):
        draw.text((pad, pad + i * step), line, fill=TERMINAL_FG, font=font)
    return img


def frame(path: Path, caption: str, font: ImageFont.ImageFont) -> Image.Image:
    room_w, room_h = WIDTH, HEIGHT - BAR
    if path.suffix == ".txt":
        shot = terminal(path, (room_w, room_h))
    else:
        shot = Image.open(path).convert("RGB")
    scale = min(room_w / shot.width, room_h / shot.height)
    size = (max(1, round(shot.width * scale)), max(1, round(shot.height * scale)))
    if size != shot.size:
        shot = shot.resize(size, Image.Resampling.LANCZOS)
    canvas = Image.new("RGB", (WIDTH, HEIGHT), BACKGROUND)
    canvas.paste(shot, ((room_w - size[0]) // 2, (room_h - size[1]) // 2))
    draw = ImageDraw.Draw(canvas)
    box = draw.textbbox((0, 0), caption, font=font)
    draw.text(((WIDTH - (box[2] - box[0])) // 2, HEIGHT - BAR + (BAR - (box[3] - box[1])) // 2 - box[1]),
              caption, fill=CAPTION, font=font)
    return canvas


def main() -> int:
    if len(sys.argv) != 2:
        print("usage: python3 walk_gif.py DIR", file=sys.stderr)
        return 2
    folder = Path(sys.argv[1])
    font = ImageFont.load_default(size=24)
    frames, durations = [], []
    for line in (folder / "frames.tsv").read_text(encoding="utf-8").splitlines():
        if not line.strip():
            continue
        name, ms, caption = line.split("\t", 2)
        frames.append(frame(folder / name, caption, font).quantize(colors=256, method=Image.Quantize.MEDIANCUT))
        durations.append(int(ms))
    if not frames:
        print("walk_gif: frames.tsv lists no frames", file=sys.stderr)
        return 1
    out = folder / "walk.gif"
    frames[0].save(out, save_all=True, append_images=frames[1:], duration=durations, loop=0, optimize=True)
    print(f"{out}: {len(frames)} frames, {sum(durations) / 1000:.1f} s, {out.stat().st_size // 1024} KiB")
    return 0


if __name__ == "__main__":
    sys.exit(main())
