"""A small box of tools for pixel art: a canvas of 160 by 90, the colours of the site, ordered dither, and the
cast of the city (web/img) at one pixel to a pixel."""
import math
import pathlib

from PIL import Image, ImageDraw

IMG = str(pathlib.Path(__file__).resolve().parents[3] / 'web/img') + '/'
W, H = 160, 90

INK, NIGHT, NAVY = '#0b0b1e', '#05062a', '#000080'
LIME, LIMED, LIMEL = '#39ff14', '#178a00', '#b9ff9e'
CREAM, PAPER, WHITE = '#fff3d6', '#fffbea', '#ffffff'
AMBER, AMBERD, GOLD = '#ffb84a', '#b8651f', '#ffe66b'
GREY, GREYL, GREYD, GREYDD = '#c0c0c0', '#dfdfdf', '#808080', '#404040'
WOOD, WOODL, WOODD, WOODDD = '#7a4422', '#c98a3f', '#4a2614', '#2c150c'
RED, REDD, PINK, BLUE, SKY = '#d8344a', '#8c1a33', '#ff9bb0', '#1c4fd8', '#46b0ff'
BEIGE, BEIGED, BEIGEL = '#d9d0b4', '#a2987a', '#f3ecd6'

# Letters of five by seven dots, a byte for each column with its lowest bit on top.
LETTERS = {c: bytes.fromhex(h) for c, h in (row.split('=') for row in '''
!=00005f0000 ,=0080703000 -=0808080808 .=0060600000 /=2010080402 :=0000140000 >=0041221408 ?=0201590906
0=3e5149453e 1=00427f4000 2=7249494946 3=2141494d33 4=1814127f10 5=2745454539 6=3c4a494931 7=4121110907 8=3649494936
9=464949291e A=7c1211127c C=3e41414122 D=7f4141413e E=7f49494941 H=7f0808087f I=00417f4100 N=7f0408107f O=3e4141413e
S=2649494932 T=03017f0103 W=3f4038403f Y=0304780403 Z=6159494d43 a=2054547840 b=7f28444438 c=3844444428 d=384444287f
e=3854545418 g=18a4a49c78 h=7f08040478 i=00447d4000 k=7f10284400 l=00417f4000 m=7c04780478 n=7c08040478 o=3844444438
p=fc18242418 r=7c08040408 s=4854545424 t=04043f4424 u=3c4040207c v=1c2040201c w=3c4030403c y=4c9090907c'''.split())}
LETTERS[' '] = bytes(3)

BAYER = [[0, 8, 2, 10], [12, 4, 14, 6], [3, 11, 1, 9], [15, 7, 13, 5]]


def rgb(c):
    if isinstance(c, tuple):
        return c[:3]
    return tuple(int(c[i:i + 2], 16) for i in (1, 3, 5))


_cache = {}


def picture(name):
    if name not in _cache:
        _cache[name] = Image.open(IMG + name + '.webp').convert('RGBA')
    return _cache[name]


class Scene:
    def __init__(s, bg=NIGHT):
        s.im = Image.new('RGB', (W, H), rgb(bg))
        s.d = ImageDraw.Draw(s.im)
        s.d.fontmode = '1'

    # ---- plain shapes ----
    def r(s, x, y, w, h, c):
        if w > 0 and h > 0:
            s.d.rectangle((x, y, x + w - 1, y + h - 1), fill=rgb(c))

    def box(s, x, y, w, h, c, out=INK, hi=None, lo=None):
        s.r(x, y, w, h, out)
        s.r(x + 1, y + 1, w - 2, h - 2, c)
        if hi:
            s.r(x + 1, y + 1, w - 2, 1, hi)
            s.r(x + 1, y + 1, 1, h - 2, hi)
        if lo:
            s.r(x + 1, y + h - 2, w - 2, 1, lo)
            s.r(x + w - 2, y + 1, 1, h - 2, lo)

    def soft(s, x, y, w, h, c, out=INK, hi=None, lo=None):
        """a box with its corners cut"""
        s.r(x + 1, y, w - 2, h, out)
        s.r(x, y + 1, w, h - 2, out)
        s.r(x + 1, y + 1, w - 2, h - 2, c)
        if hi:
            s.r(x + 2, y + 1, w - 4, 1, hi)
        if lo:
            s.r(x + 2, y + h - 2, w - 4, 1, lo)

    def p(s, c, *at):
        for x, y in at:
            if 0 <= x < W and 0 <= y < H:
                s.im.putpixel((x, y), rgb(c))

    def l(s, x0, y0, x1, y1, c, w=1):
        s.d.line((x0, y0, x1, y1), fill=rgb(c), width=w)

    def disc(s, cx, cy, rad, c, out=None):
        for y in range(-rad - 1, rad + 2):
            for x in range(-rad - 1, rad + 2):
                q = x * x + y * y
                if q <= (rad + .35) ** 2:
                    edge = out and q > (rad - .75) ** 2
                    s.p(out if edge else c, (cx + x, cy + y))

    def poly(s, pts, c, out=None):
        s.d.polygon(pts, fill=rgb(c), outline=rgb(out or c))

    # ---- light ----
    def fade(s, x, y, w, h, a, b, sideways=False):
        """from colour a to colour b in ordered dots"""
        a, b = rgb(a), rgb(b)
        for j in range(h):
            for i in range(w):
                k = (i / w if sideways else j / h) * 17 - .5
                if 0 <= x + i < W and 0 <= y + j < H:
                    s.im.putpixel((x + i, y + j), b if k > BAYER[j % 4][i % 4] else a)

    def glow(s, cx, cy, rx, ry, c, k=1.0, inside=None):
        c = rgb(c)
        x0, y0, x1, y1 = inside or (0, 0, W, H)
        for y in range(max(y0, cy - ry), min(y1, cy + ry + 1)):
            for x in range(max(x0, cx - rx), min(x1, cx + rx + 1)):
                q = 1 - math.hypot((x - cx) / rx, (y - cy) / ry)
                if q > 0 and q * k * 17 - .5 > BAYER[y % 4][x % 4]:
                    s.im.putpixel((x, y), c)

    # ---- drawings and letters ----
    def art(s, rows, pal, x, y, flip=False):
        for j, row in enumerate(rows):
            if flip:
                row = row[::-1]
            for i, ch in enumerate(row):
                if ch in pal:
                    s.p(pal[ch], (x + i, y + j))

    def put(s, im, x, y):
        s.im.paste(im, (x, y), im)

    def cast(s, name, x, feet, f=0, flip=False, wide=96):
        """somebody of the cast: x is the left edge of the body, feet the line it stands on"""
        im = picture(name).crop((f * wide, 0, f * wide + wide, 84))
        still = picture(name).crop((0, 0, wide, 84)).getbbox()
        if flip:
            im = im.transpose(Image.Transpose.FLIP_LEFT_RIGHT)
            left = wide - still[2]
        else:
            left = still[0]
        s.put(im, x - left, feet - still[3])

    def text(s, x, y, words, c, shade=None, k=1):
        """the top of the letters stands at y; they are 7 k high and 5 k wide"""
        if shade:
            s.text(x + 1, y + 1, words, shade, None, k)
        for ch in words:
            cols = LETTERS[ch] if ch == ' ' else LETTERS[ch].strip(b'\0')
            for i, bits in enumerate(cols):
                for j in range(8):
                    if bits >> j & 1:
                        s.r(x + i * k, y + j * k, k, k, c)
            x += (len(cols) + 1) * k

    def wide(s, words, k=1):
        return sum((3 if ch == ' ' else len(LETTERS[ch].strip(b'\0'))) + 1 for ch in words) * k - k

    # ---- places ----
    def night(s, ground=72, seed=3, moon=None):
        s.r(0, 0, W, 26, '#0a0b36')
        s.fade(0, 14, W, 26, '#0a0b36', '#161a55')
        s.fade(0, 40, W, ground - 40, '#161a55', '#33307a')
        n = seed
        for _ in range(26):
            n = (n * 1103515245 + 12345) & 0x7fffffff
            s.p(('#8f94d8', '#fff3d6', '#5c63b8')[n % 3], ((n >> 8) % W, (n >> 16) % 40))
        if moon:
            s.disc(moon[0], moon[1], 7, '#fff3d6')
            s.disc(moon[0] + 3, moon[1] - 2, 6, '#0a0b36')
        for layer, c, lo, hi in ((0, '#12143f', 18, 34), (1, '#0a0b2c', 8, 22)):
            x = -4
            while x < W:
                n = (n * 1103515245 + 12345) & 0x7fffffff
                w, h = 9 + (n >> 5) % 13, lo + (n >> 11) % (hi - lo)
                s.r(x, ground - h, w, h, c)
                if (n >> 3) % 4 == 0:
                    s.r(x + w // 2, ground - h - 4, 1, 4, c)
                for wy in range(ground - h + 3, ground - 2, 4):
                    for wx in range(x + 2, x + w - 2, 3):
                        n = (n * 1103515245 + 12345) & 0x7fffffff
                        if (n >> 9) % 5 == 0:
                            s.r(wx, wy, 1, 2, ('#ffb84a', '#c9803a', '#6d74c9')[(n >> 13) % 3])
                x += w + (n >> 17) % 3
        s.pavement(ground)

    def pavement(s, y):
        s.r(0, y, W, H - y, '#453a63')
        s.r(0, y, W, 1, '#7d6d9c')
        s.r(0, y + 1, W, 1, '#5a4c7c')
        for x in range(-10, W, 26):
            s.l(x + 8, y + 2, x, H, '#372d52')
        s.r(0, y + 9, W, 1, '#372d52')

    def room(s, dark, mid, light, floor=70, dots='diamond', lamp=80):
        """a wall lit from its lamp, and boards"""
        s.r(0, 0, W, floor, dark)
        s.glow(lamp, 16, 112, 78, mid, 1.9, (0, 0, W, floor))
        s.glow(lamp, 12, 62, 44, light, 1.25, (0, 0, W, floor))
        d = tuple(int(v * .86) for v in rgb(mid))
        for y in range(4, floor - 3, 8):
            for x in range(2 + (y // 8 % 2) * 6, W, 12):
                if dots == 'diamond':
                    s.p(d, (x, y), (x - 1, y + 1), (x + 1, y + 1), (x, y + 2))
                elif dots == 'stripe':
                    s.r(x - x % 12, y - 4, 1, 8, d)
        s.r(0, floor - 4, W, 4, WOODD)
        s.r(0, floor - 4, W, 1, WOOD)
        s.r(0, floor, W, H - floor, '#8a4f26')
        s.r(0, floor, W, 1, WOODDD)
        for i, y in enumerate(range(floor + 5, H, 6)):
            s.r(0, y, W, 1, '#6b3a1b')
            for x in range(12 + i * 17 % 40, W, 40):
                s.r(x, y - 5, 1, 5, '#6b3a1b')

    def lampshade(s, x=80):
        s.r(x, 0, 1, 4, INK)
        s.poly([(x - 7, 9), (x - 3, 4), (x + 4, 4), (x + 8, 9)], GOLD, INK)
        s.r(x - 5, 9, 12, 1, WHITE)

    def rug(s, cx, y, w, c, c2):
        s.r(cx - w // 2 + 3, y, w - 6, 8, c)
        s.r(cx - w // 2, y + 1, w, 6, c)
        s.r(cx - w // 2 + 4, y + 2, w - 8, 1, c2)
        s.r(cx - w // 2 + 4, y + 5, w - 8, 1, c2)

    # ---- things ----
    def computer(s, x, y, face='smile', kind='mac', body=BEIGE, screen=None, w=26):
        """a small computer whose desk line is y; x is its left edge"""
        hi, lo = (BEIGEL, BEIGED) if body == BEIGE else (GREYL, GREYD)
        h = 20
        top = y - h - 5
        asleep = face in ('sleep', 'off')
        sc = screen or ('#1c2147' if asleep else LIME)
        fc = '#7078b8' if asleep else '#0d3a06'
        s.soft(x, top, w, h, body, INK, hi, lo)
        s.box(x + 3, top + 3, w - 6, h - 7, sc)
        if not asleep and not screen:
            s.r(x + 4, top + 4, w - 8, 1, LIMEL)
        cx, cy = x + w // 2, top + 8
        if face in ('smile', 'laugh', 'busy'):
            s.r(cx - 5, cy - 1, 2, 3, fc)
            s.r(cx + 3, cy - 1, 2, 3, fc)
        if face == 'smile':
            s.r(cx - 3, cy + 4, 6, 1, fc)
            s.p(fc, (cx - 4, cy + 3), (cx + 3, cy + 3))
        elif face == 'laugh':
            s.r(cx - 3, cy + 3, 6, 2, fc)
            s.r(cx - 1, cy + 4, 3, 1, RED)
        elif face == 'busy':
            s.r(cx - 2, cy + 4, 4, 1, fc)
        elif face == 'blink':
            s.r(cx - 6, cy, 3, 1, fc)
            s.r(cx + 3, cy, 3, 1, fc)
            s.r(cx - 3, cy + 4, 6, 1, fc)
        elif face == 'sleep':
            s.r(cx - 6, cy + 1, 4, 1, fc)
            s.r(cx + 2, cy + 1, 4, 1, fc)
        s.r(x + w - 6, top + h - 3, 2, 1, LIMED if not asleep else GREYDD)
        s.r(cx - 3, y - 5, 6, 3, lo)
        s.r(cx - 3, y - 5, 1, 3, INK)
        s.r(cx + 2, y - 5, 1, 3, INK)
        s.soft(cx - 8, y - 3, 16, 3, hi, INK)
        if kind == 'pc':
            s.box(x + w + 1, top + 2, 11, h + 3, body, INK, hi, lo)
            s.r(x + w + 3, top + 5, 7, 1, INK)
            s.r(x + w + 3, top + 8, 7, 1, INK)
            s.r(x + w + 6, top + 18, 2, 2, LIMED if asleep else LIME)
        elif kind == 'game':
            s.box(x + w + 1, top, 12, h + 5, '#26243f', INK, '#4b4872')
            s.disc(x + w + 6, top + 8, 3, '#0b0b1e', '#ff4fd0')
            s.disc(x + w + 6, top + 17, 3, '#0b0b1e', SKY)
        elif kind == 'station':
            s.box(x + w + 1, top - 5, 13, h + 10, '#54577a', INK, '#8f94b8')
            for i in range(5):
                s.r(x + w + 3, top - 2 + i * 5, 9, 3, '#23253f')
                s.r(x + w + 10, top - 1 + i * 5, 1, 1, LIME)

    def bubble(s, x, y, w, h, c=WHITE, tail='left', out=INK):
        s.soft(x, y, w, h, c, out)
        s.p(out, (x + 1, y + 1), (x + w - 2, y + 1), (x + 1, y + h - 2), (x + w - 2, y + h - 2))
        if tail == 'left':
            s.r(x + 4, y + h - 1, 4, 1, c)
            s.p(out, (x + 3, y + h), (x + 3, y + h + 1), (x + 4, y + h + 2), (x + 5, y + h + 1), (x + 6, y + h), (x + 7, y + h))
            s.p(c, (x + 4, y + h), (x + 5, y + h), (x + 4, y + h + 1))
        elif tail == 'right':
            e = x + w - 1
            s.r(e - 7, y + h - 1, 4, 1, c)
            s.p(out, (e - 3, y + h), (e - 3, y + h + 1), (e - 4, y + h + 2), (e - 5, y + h + 1), (e - 6, y + h), (e - 7, y + h))
            s.p(c, (e - 4, y + h), (e - 5, y + h), (e - 4, y + h + 1))

    def wire(s, pts):
        for w, c in ((4, INK), (2, LIME)):
            for (x0, y0), (x1, y1) in zip(pts, pts[1:]):
                x, y = min(x0, x1), min(y0, y1)
                o = 1 if w == 4 else 0
                s.r(x - o, y - o, abs(x1 - x0) + 2 + 2 * o, abs(y1 - y0) + 2 + 2 * o, c)

    def heart(s, x, y, c=RED, hi=PINK, out=INK):
        s.art(['.oo...oo.', 'oXXo.oXXo', 'oXhXoXXXo', 'oXXXXXXXo', '.oXXXXXo.', '..oXXXo..', '...oXo...', '....o....'],
              {'o': out, 'X': c, 'h': hi}, x, y)

    def key(s, x, y, flip=False):
        s.art(['.ooooo.........', 'oYYYYYo........', 'oYoooYoooooooo.', 'oYo.oYYYYYYYYYo', 'oYoooYooooYoYo.', 'oyyyyyo..oyoyo.', '.ooooo....o.o..'],
              {'o': INK, 'Y': '#ffd23c', 'y': '#c98a1f'}, x, y, flip)

    def zed(s, x, y, c='#b8bdf0', big=False):
        s.art(['zzzz', '..z.', '.z..', 'zzzz'] if big else ['zzz', '.z.', 'zzz'], {'z': c}, x, y)

    def spark(s, x, y, c=GOLD, size=2):
        s.r(x - size, y, 2 * size + 1, 1, c)
        s.r(x, y - size, 1, 2 * size + 1, c)
        s.p(WHITE, (x, y))

    def letter(s, x, y, w=18, h=12, c=PAPER, seal=RED):
        s.box(x, y, w, h, c, INK)
        s.l(x + 1, y + 1, x + w // 2 - 1, y + h // 2, BEIGED)
        s.l(x + w - 2, y + 1, x + w // 2, y + h // 2, BEIGED)
        s.r(x + w // 2 - 1, y + h // 2 - 1, 3, 3, seal)

    def shelf(s, y, x=0, w=W, h=6):
        s.r(x, y, w, h, WOOD)
        s.r(x, y, w, 2, WOODL)
        s.r(x, y + h - 1, w, 1, WOODDD)
        for i in range(x + 7, x + w - 6, 23):
            s.r(i, y + 3, 9, 1, WOODD)

    def panels(s):
        """the blue boards behind the shelf of the Showcase"""
        s.r(0, 0, W, H, '#0b1a70')
        for i, y in enumerate(range(0, H, 15)):
            s.r(0, y, W, 1, '#081358')
            s.r(0, y + 1, W, 1, '#13268c')
            for x in range(20 + i * 37 % 60, W, 60):
                s.r(x, y, 1, 15, '#081358')

    def cursor(s, x, y):
        s.art(['...oo.......', '..oWWo......', '..oWWo......', '..oWWo......', '..oWWooo....', '..oWWoWWooo.', 'ooXWWoWWoWWo', 'oWoWWWWWoWWo',
               'oWWWWWWWWWWo', '.oWWWWWWWWWo', '.oWWWWWWWWWo', '..oWWWWWWWo.', '...oWWWWWo..', '...ooooooo..'],
              {'o': INK, 'W': WHITE, 'X': INK}, x, y)
