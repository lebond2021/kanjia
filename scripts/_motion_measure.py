#!/usr/bin/env python3
"""Measure what the motion detector sees, straight from the preview frames.

The daemon reports last_score near 0.0156 (one cell of 64) on a yard with road
traffic, which should be impossible if the frames really differ. This pulls two
preview JPEGs a couple of seconds apart and computes the same 8x8 cell delta the
detector computes, so we can tell "the scene is static" apart from "the scoring
is wrong".
"""
import io
import json
import os
import sys
import time
import urllib.parse
import urllib.request

BASE = os.environ.get("KANJIA_URL", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")
TOKEN = ""

try:
    from PIL import Image
except ImportError:
    sys.exit("PIL is required")


def call(path, method="GET", body=None, raw=False):
    data = json.dumps(body).encode() if body is not None else None
    h = {"Content-Type": "application/json"} if data else {}
    if TOKEN:
        h["Authorization"] = "Bearer " + TOKEN
    req = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    with urllib.request.urlopen(req, timeout=20) as r:
        buf = r.read()
        return buf if raw else json.loads(buf)


def gray_cells(jpeg, w=160, h=90):
    im = Image.open(io.BytesIO(jpeg)).convert("L").resize((w, h))
    px = im.load()
    cells = [0] * 64
    counts = [0] * 64
    for y in range(h):
        for x in range(w):
            i = (y * 8 // h) * 8 + (x * 8 // w)
            cells[i] += px[x, y]
            counts[i] += 1
    return [c // n if n else 0 for c, n in zip(cells, counts)]


def compare(a, b, delta=10):
    diffs = [abs(x - y) for x, y in zip(a, b)]
    changed = sum(1 for d in diffs if d >= delta)
    return changed, max(diffs), round(changed / 64, 4)


def main():
    global TOKEN
    TOKEN = call("/api/auth/login", "POST", {"username": "admin", "password": PASS})["token"]
    cams = call("/api/cameras")
    lenses = []
    for c in cams.get("cameras") or []:
        for l in c.get("lenses") or []:
            if l.get("detect") and l.get("enabled"):
                lenses.append((l["id"], c.get("name")))
    print("watching", [x[0] for x in lenses])

    shots = {}
    for lid, name in lenses:
        q = urllib.parse.quote(lid, safe="")
        try:
            shots[lid] = [call(f"/api/preview?lens={q}", raw=True)]
        except Exception as e:  # noqa: BLE001 - diagnostic tool
            print("preview failed", lid, e)
    time.sleep(3)
    for lid, name in lenses:
        if lid not in shots:
            continue
        try:
            shots[lid].append(call(f"/api/preview?lens={urllib.parse.quote(lid, safe='')}", raw=True))
        except Exception as e:  # noqa: BLE001
            print("second preview failed", lid, e)

    for lid, name in lenses:
        pair = shots.get(lid) or []
        if len(pair) != 2:
            continue
        size = Image.open(io.BytesIO(pair[0])).size
        a, b = gray_cells(pair[0]), gray_cells(pair[1])
        changed, peak, frac = compare(a, b)
        print(f"{name}/{lid}: jpeg {size[0]}x{size[1]} bytes {len(pair[0])}/{len(pair[1])} "
              f"cells changed {changed}/64 ({frac}) peak delta {peak}")
        top = sorted(range(64), key=lambda i: -abs(a[i] - b[i]))[:6]
        print("   hottest cells", [(i, a[i], b[i]) for i in top])


if __name__ == "__main__":
    if not PASS:
        sys.exit("set KANJIA_PASS")
    main()
