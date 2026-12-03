#!/usr/bin/env python3
"""Checks /metrics against a live server: 401 without a token, 200 with one,
and the series the README promises. Exits non-zero on the first surprise."""
import json
import os
import sys
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600").rstrip("/")
PASS = os.environ.get("KANJIA_PASS", "")

REQUIRED = [
    "kanjia_build_info{version=",
    "kanjia_uptime_seconds ",
    "kanjia_camera_status{camera=",
    "kanjia_motion_frames_total{lens=",
    "kanjia_motion_score{lens=",
    "kanjia_ai_frames_total{lens=",
    "kanjia_ai_skipped_still_total{lens=",
    "kanjia_recorder_open{lens=",
    "kanjia_storage_free_bytes{path=\"recordings\"}",
    "kanjia_recordings_segments ",
    "kanjia_alerts_open ",
]


def main():
    if not PASS:
        print("KANJIA_PASS is empty")
        return 2
    fails = []

    def check(name, cond, detail=""):
        print(("  ok   " if cond else "  FAIL ") + name + (f" - {detail}" if detail else ""))
        if not cond:
            fails.append(name)

    try:
        urllib.request.urlopen(BASE + "/metrics", timeout=10)
        check("unauthenticated scrape is refused", False, "got 200")
    except urllib.error.HTTPError as e:
        check("unauthenticated scrape is refused", e.code == 401, e.code)

    req = urllib.request.Request(
        BASE + "/api/auth/login",
        data=json.dumps({"username": "admin", "password": PASS}).encode(),
        headers={"Content-Type": "application/json"},
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=15) as r:
        token = json.loads(r.read().decode()).get("token", "")
    check("login", bool(token), len(token))

    req = urllib.request.Request(BASE + "/metrics", headers={"Authorization": "Bearer " + token})
    with urllib.request.urlopen(req, timeout=20) as r:
        body = r.read().decode()
        ctype = r.headers.get("Content-Type", "")
        status = r.status
    check("scrape returns 200", status == 200, status)
    check("content type is prometheus text", "version=0.0.4" in ctype, ctype)

    for name in REQUIRED:
        check("series present: " + name.strip(), name in body)

    # Every sample line must end in a number; a label-only line means a format bug.
    bad = [l for l in body.splitlines() if l and not l.startswith("#") and not l.rsplit(" ", 1)[-1].replace(".", "").replace("-", "").isdigit()]
    check("every sample line has a numeric value", not bad, bad[:2])

    for line in body.splitlines():
        if line.startswith(("kanjia_camera_status", "kanjia_alerts_open", "kanjia_storage_free_bytes")):
            print("    " + line)

    print("METRICS OK" if not fails else "METRICS FAILED: " + ", ".join(fails))
    return 0 if not fails else 1


if __name__ == "__main__":
    sys.exit(main())
