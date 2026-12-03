#!/usr/bin/env python3
"""Watch for AI events whose box sits inside a lens exclusion zone.

Run on the NAS (loopback). Prints every new AI event with the fraction of its
8x8 cells that are masked, so a zone leak shows up as ratio >= 0.5.

  KANJIA_MINUTES=10 python3 _zones_live.py
"""
import json
import os
import pathlib
import time
import urllib.parse
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://127.0.0.1:8600")
PASS_FILE = os.environ.get("KANJIA_PASS_FILE", "/tmp/kj_pass")
MINUTES = float(os.environ.get("KANJIA_MINUTES", "10"))
AI_TYPES = {"person", "vehicle", "pet", "object"}


def call(path, token="", body=None):
    headers = {"Accept": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(
        BASE + path, data=data, headers=headers, method="POST" if body is not None else "GET"
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        return json.loads(resp.read())


def box_cells(box):
    x0 = max(0, min(7, int(box["x"] * 8)))
    x1 = max(0, min(7, int((box["x"] + box["w"]) * 8)))
    y0 = max(0, min(7, int(box["y"] * 8)))
    y1 = max(0, min(7, int((box["y"] + box["h"]) * 8)))
    return [y * 8 + x for y in range(y0, y1 + 1) for x in range(x0, x1 + 1)]


def main():
    pw = pathlib.Path(PASS_FILE).read_text().strip()
    token = call("/api/auth/login", body={"username": "admin", "password": pw})["token"]

    masks = {}
    for lens in call("/api/cameras", token).get("cameras", []):
        for l in lens.get("lenses", []):
            z = call("/api/lenses/" + urllib.parse.quote(l["id"], safe="") + "/zones", token)
            masks[l["id"]] = (int(z.get("mask_bits") or "0", 16), int(z.get("masked_cells") or 0))
    print("masks:", {k: v[1] for k, v in masks.items()})

    deadline = time.time() + MINUTES * 60
    seen = set()
    leaks = 0
    total = 0
    while time.time() < deadline:
        evs = call("/api/events?limit=50", token).get("events", [])
        for ev in evs:
            eid = ev.get("id")
            if eid in seen or ev.get("type") not in AI_TYPES:
                continue
            seen.add(eid)
            total += 1
            mask, _ = masks.get(ev.get("lens_id"), (0, 0))
            try:
                dets = json.loads(ev.get("detections") or "[]")
            except Exception:
                dets = []
            worst = 0.0
            for d in dets:
                cells = box_cells(d.get("box") or {})
                if not cells:
                    continue
                hit = sum(1 for c in cells if mask >> c & 1)
                worst = max(worst, hit / len(cells))
            flag = "LEAK" if worst >= 0.5 else "ok"
            if worst >= 0.5:
                leaks += 1
            print(
                f"  {flag} ev {eid} {ev.get('lens_id')} {ev.get('type')} "
                f"masked={worst:.0%} score={ev.get('score', 0):.2f}",
                flush=True,
            )
        time.sleep(15)

    print(f"done: {total} new AI events, {leaks} inside exclusion zones")


if __name__ == "__main__":
    main()
