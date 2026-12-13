"""Single post-processor for production screenshots.

Every image that leaves this machine goes through `mask_shot()`: media areas are
painted opaque on the saved PNG, and the labels that must stay readable are
re-drawn on a solid plate from the DOM text we captured (never pasted back from
the original pixels, which would carry the real background with them).

Inputs come from the capture script:
  {"rects": [{"x":..,"y":..,"w":..,"h":..,"kind":"video|img|canvas|bg|iframe"}],
   "labels": [{"x":..,"y":..,"w":..,"h":..,"text":"...","fg":[r,g,b],"bg":[r,g,b]}]}

Coordinates are in *image* pixels (the capture scales document rects itself).

Verification runs after the last drawing step: a grid is sampled inside every
media rect, skipping the label plates, and each sample must sit within
TOLERANCE of the mask colour on all three channels. A shot whose mask cannot be
verified is reported as a problem and must not be packaged.
"""
import io
import json
import os

from PIL import Image, ImageDraw, ImageFont

MASK_RGB = (24, 24, 24)
TOLERANCE = 2
LABEL_PAD = 3
FONT_CANDIDATES = [
    r'C:\Windows\Fonts\msyh.ttc',
    r'C:\Windows\Fonts\simhei.ttf',
    r'C:\Windows\Fonts\arial.ttf',
    '/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf',
]


def _font(size):
    for path in FONT_CANDIDATES:
        if os.path.exists(path):
            try:
                return ImageFont.truetype(path, size)
            except Exception:
                continue
    return ImageFont.load_default()


def _clip(rect, width, height):
    x = max(0, int(rect['x']))
    y = max(0, int(rect['y']))
    w = min(width - x, int(rect['w']))
    h = min(height - y, int(rect['h']))
    return x, y, max(0, w), max(0, h)


def mask_shot(src, out, geometry, note=None):
    """Mask one PNG. Returns the statistics dict that goes into the index."""
    img = Image.open(src).convert('RGB')
    width, height = img.size
    draw = ImageDraw.Draw(img)
    media = geometry.get('rects') or []
    labels = geometry.get('labels') or []

    masked_px = 0
    masked_rects = []
    for rect in media:
        x, y, w, h = _clip(rect, width, height)
        if w <= 0 or h <= 0:
            continue
        draw.rectangle([x, y, x + w - 1, y + h - 1], fill=MASK_RGB)
        masked_px += w * h
        masked_rects.append({'x': x, 'y': y, 'w': w, 'h': h,
                             'kind': rect.get('kind') or 'media'})

    # Labels are re-drawn, never copied: a solid plate plus anonymised text.
    label_boxes = []
    drawn = 0
    for label in labels:
        x, y, w, h = _clip(label, width, height)
        if w <= 0 or h <= 0:
            continue
        bg = tuple(label.get('bg') or (12, 12, 12))[:3]
        fg = tuple(label.get('fg') or (235, 235, 235))[:3]
        draw.rectangle([x, y, x + w - 1, y + h - 1], fill=bg)
        text = (label.get('text') or '').strip()
        if text:
            size = max(10, int(h * 0.55))
            font = _font(size)
            try:
                tw = draw.textlength(text, font=font)
            except Exception:
                tw = len(text) * size * 0.6
            while tw > w - 2 * LABEL_PAD and size > 8:
                size -= 1
                font = _font(size)
                try:
                    tw = draw.textlength(text, font=font)
                except Exception:
                    tw = len(text) * size * 0.6
            tx = x + max(LABEL_PAD, int((w - tw) / 2))
            ty = y + max(1, int((h - size) / 2) - 1)
            draw.text((tx, ty), text, fill=fg, font=font)
            drawn += 1
        label_boxes.append((x, y, w, h))

    img.save(out, 'PNG', optimize=True)

    # Verify on the pixels that were actually written.
    check = Image.open(out).convert('RGB')
    px = check.load()
    samples = 0
    bad = 0
    worst = 0
    step = 12
    for rect in masked_rects:
        for sx in range(rect['x'] + 2, rect['x'] + rect['w'] - 1, step):
            for sy in range(rect['y'] + 2, rect['y'] + rect['h'] - 1, step):
                if any(bx - 1 <= sx <= bx + bw and by - 1 <= sy <= by + bh
                       for bx, by, bw, bh in label_boxes):
                    continue
                r, g, b = px[sx, sy]
                spread = max(abs(r - MASK_RGB[0]), abs(g - MASK_RGB[1]),
                             abs(b - MASK_RGB[2]))
                samples += 1
                worst = max(worst, spread)
                if spread > TOLERANCE:
                    bad += 1

    return {
        'masked_rects': len(masked_rects),
        'masked_rect_list': masked_rects,
        'masked_px': masked_px,
        'masked_ratio': round(masked_px / float(width * height), 4),
        'labels_drawn': drawn,
        'label_boxes': label_boxes,
        'mask_verify': {
            'ok': (bad == 0 and samples > 0) if masked_rects else True,
            'noop': not masked_rects,
            'samples': samples,
            'bad_samples': bad,
            'max_channel_spread': worst,
            'tolerance': TOLERANCE,
            'method': 'post-write grid sampling, labels excluded',
        },
        'note': note or '',
        'bytes': os.path.getsize(out),
        'image_w': width,
        'image_h': height,
    }


def main():
    import sys
    if len(sys.argv) < 4:
        raise SystemExit('usage: mask_shots.py <src.png> <rects.json> <out.png>')
    geometry = json.load(io.open(sys.argv[2], encoding='utf-8'))
    stats = mask_shot(sys.argv[1], sys.argv[3], geometry)
    print(json.dumps(stats, ensure_ascii=False))


if __name__ == '__main__':
    main()
