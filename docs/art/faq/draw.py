"""Writes every picture as a strip of its frames: python3 draw.py <folder> [sheet.png]"""
import io, os, sys
from PIL import Image
from scenes import SCENES, W, H

out = sys.argv[1]
total = 0
names = list(SCENES)
tiles = []
for name in names:
    fn, n, _ = SCENES[name]
    strip = Image.new('RGB', (W * n, H))
    for t in range(n):
        strip.paste(fn(t).im, (W * t, 0))
    tiles.append(strip)
    path = os.path.join(out, name + '.webp')
    strip.save(path, lossless=True, quality=100, method=6)
    total += os.path.getsize(path)
print(len(names), 'pictures,', total, 'bytes')
if len(sys.argv) > 2:
    at = int(sys.argv[3]) if len(sys.argv) > 3 else 0
    k, cols = 3, 4
    pick = names if len(sys.argv) < 5 else sys.argv[4].split(',')
    rows = -(-len(pick) // cols)
    S = Image.new('RGB', (cols * (W * k + 8), rows * (H * k + 8)), (255, 255, 255))
    for i, name in enumerate(pick):
        t = tiles[names.index(name)]
        f = min(at, t.size[0] // W - 1)
        S.paste(t.crop((f * W, 0, f * W + W, H)).resize((W * k, H * k), 0), (i % cols * (W * k + 8), i // cols * (H * k + 8)))
    S.save(sys.argv[2])
