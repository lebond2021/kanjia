#!/usr/bin/env python3
"""Apply the motion fix on the live box and prove events start appearing.

  * lowers `motion_threshold` to the new default (0.03 - two moving cells);
  * re-enables detection on the lens that was switched off by an earlier test;
  * waits for `motion` events and prints them.

Idempotent: run it again and it will say everything is already in place.
"""
import json
import os
import sys
import time
import urllib.parse
import urllib.request

BASE = os.environ.get("KANJIA_URL", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")
TOKEN = ""
WANT = float(os.environ.get("KANJIA_THRESHOLD", "0.03"))
LENS = os.environ.get("KANJIA_LENS", "14e50f073c83a0d2#2")
WAIT = int(os.environ.get("KANJIA_WAIT", "180"))


def call(path, method="GET", body=None):
    data = json.dumps(body).encode() if body is not None else None
    h = {"Content-Type": "application/json"} if data else {}
    if TOKEN:
        h["Authorization"] = "Bearer " + TOKEN
    req = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(req, timeout=40) as r:
            raw = r.read()
            return r.status, (json.loads(raw) if raw[:1] in (b"{", b"[") else raw)
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw)
        except Exception:  # noqa: BLE001
            return e.code, raw.decode("utf-8", "replace")


def login():
    global TOKEN
    code, body = call("/api/auth/login", "POST", {"username": "admin", "password": PASS})
    if code != 200:
        sys.exit(f"login failed: {code} {body}")
    TOKEN = body["token"]


def main():
    if not PASS:
        sys.exit("set KANJIA_PASS")
    login()
    code, cfg = call("/api/settings")
    if code != 200:
        sys.exit(f"settings: {code} {cfg}")
    cur = float(cfg.get("motion_threshold") or 0)
    print("threshold now", cur, "interval", cfg.get("motion_interval_ms"),
          "confirm", cfg.get("motion_confirm_frames"), "cooldown", cfg.get("motion_cooldown_sec"))
    if abs(cur - WANT) > 1e-6:
        code, body = call("/api/settings", "PUT", {"motion_threshold": WANT})
        print("set threshold", WANT, "->", code, (body or {}).get("changed") if isinstance(body, dict) else body)
        time.sleep(10)
        login()
    code, body = call("/api/lenses/" + urllib.parse.quote(LENS, safe=""), "PATCH", {"detect": True})
    print("detect on", LENS, "->", code, body)
    time.sleep(6)
    code, info = call("/api/system/info")
    for m in (info or {}).get("motion") or []:
        print("pipeline", m.get("lens"), "frames", m.get("frames"),
              "events", m.get("events"), "last_score", round(m.get("last_score") or 0, 4))

    start = int(time.time() * 1000)
    print(f"waiting {WAIT}s for motion events ...")
    deadline = time.time() + WAIT
    while time.time() < deadline:
        time.sleep(20)
        code, ev = call(f"/api/events?from={start}&limit=50&types=motion")
        items = (ev or {}).get("events") or []
        fired = [e for e in items if e.get("type") == "motion"]
        if fired:
            print("motion events:", [(e["id"], e["lens_id"], round(e.get("score") or 0, 3), e["start_ms"]) for e in fired[:8]])
            print("MOTION OK")
            return
        code, info = call("/api/system/info")
        scores = [(m.get("lens"), round(m.get("last_score") or 0, 4)) for m in (info or {}).get("motion") or []]
        print("no event yet, scores", scores)
    sys.exit("MOTION NOT FIRING")


if __name__ == "__main__":
    main()
