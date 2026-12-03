#!/usr/bin/env python3
"""Check whether recorded detections sit inside the lens exclusion zones.

Prints, per recent vehicle/person event, the box centre and how much of the box
overlaps an excluded rectangle. Anything with a high overlap should not have
produced an event.

Usage: KANJIA_PASS_FILE=/tmp/kj_pass python3 scripts/_zones_check.py [--types vehicle,person] [--limit 40]
"""
from __future__ import annotations

import argparse
import json
import os
import pathlib
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")


def password() -> str:
    pw = os.environ.get("KANJIA_PASS", "")
    if pw:
        return pw
    f = os.environ.get("KANJIA_PASS_FILE", "")
    if f and pathlib.Path(f).exists():
        return pathlib.Path(f).read_text(encoding="utf-8").strip()
    return ""


def call(path: str, token: str = "", body: dict | None = None):
    headers = {"Accept": "application/json"}
    data = None
    if token:
        headers["Authorization"] = "Bearer " + token
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(BASE + path, data=data, headers=headers,
                                 method="POST" if body is not None else "GET")
    with urllib.request.urlopen(req, timeout=30) as r:
        return json.loads(r.read().decode())


def overlap(box: dict, zone: list[float]) -> float:
    """Share of the box area that falls inside one [x, y, w, h] zone."""
    bx, by, bw, bh = box["x"], box["y"], box["w"], box["h"]
    zx, zy, zw, zh = zone
    x0 = max(bx, zx)
    y0 = max(by, zy)
    x1 = min(bx + bw, zx + zw)
    y1 = min(by + bh, zy + zh)
    if x1 <= x0 or y1 <= y0:
        return 0.0
    area = bw * bh
    if area <= 0:
        return 0.0
    return (x1 - x0) * (y1 - y0) / area


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--types", default="vehicle,person")
    ap.add_argument("--limit", type=int, default=40)
    args = ap.parse_args()

    tok = call("/api/auth/login", body={"username": "admin", "password": password()})
    token = tok.get("token", "")

    cams = call("/api/cameras", token)
    zones: dict[str, list] = {}
    for c in cams.get("cameras", []):
        for l in c.get("lenses", []):
            z = call("/api/lenses/" + urllib.parse.quote(l["id"], safe="") + "/zones", token)
            zones[l["id"]] = z.get("exclude") or []
            print("lens %-24s enabled=%s detect=%s zones=%s" % (
                l["id"], l.get("enabled"), l.get("detect"), json.dumps(zones[l["id"]])))

    ev = call("/api/events?limit=%d&types=%s" % (args.limit, args.types), token)
    rows = ev.get("events", [])
    print("\n%d events" % len(rows))
    bad = 0
    for e in rows:
        lens = e.get("lens_id", "")
        zs = zones.get(lens, [])
        try:
            dets = json.loads(e.get("detections") or "[]")
        except Exception:
            dets = []
        for d in dets:
            box = d.get("box") or {}
            if not box:
                continue
            kind = d.get("class") or d.get("kind") or "?"
            best = max((overlap(box, z) for z in zs), default=0.0)
            flag = "ZONE" if best >= 0.5 else ("part" if best > 0.05 else "")
            if flag:
                bad += 1
            print("ev %-5s %-8s %-9s box=%.3f,%.3f %.3fx%.3f zone_overlap=%.2f %s" % (
                e.get("id"), lens.split("#")[-1], kind, box.get("x", 0), box.get("y", 0),
                box.get("w", 0), box.get("h", 0), best, flag))
    print("\n%d detections overlapping a zone" % bad)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
