#!/usr/bin/env python3
"""When were the exclusion zones saved, and when did the suspect events fire?

Usage: KANJIA_PASS_FILE=/tmp/kj_pass python3 scripts/_zones_timeline.py
"""
from __future__ import annotations

import json
import os
import pathlib
import urllib.request
from datetime import datetime

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")


def password() -> str:
    f = os.environ.get("KANJIA_PASS_FILE", "")
    if f and pathlib.Path(f).exists():
        return pathlib.Path(f).read_text(encoding="utf-8").strip()
    return os.environ.get("KANJIA_PASS", "")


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


def ts(ms: int) -> str:
    return datetime.fromtimestamp(ms / 1000).strftime("%m-%d %H:%M:%S")


def main() -> int:
    token = call("/api/auth/login", body={"username": "admin", "password": password()})["token"]

    # audit rows are the only record of when a zone set was written
    try:
        au = call("/api/audit?limit=200", token)
        rows = au.get("entries") or au.get("items") or []
        hits = [r for r in rows if "zone" in str(r.get("action", ""))]
        print("zone audit rows: %d" % len(hits))
        for r in hits[:10]:
            print("  %s %s %s" % (ts(r.get("ts", 0)), r.get("action"), r.get("target")))
    except Exception as exc:  # noqa: BLE001
        print("audit read failed:", exc)

    ev = call("/api/events?limit=12&types=vehicle,person", token)
    print("\nrecent events:")
    for e in ev.get("events", []):
        print("  %s ev %-5s %-22s %s score=%.2f" % (
            ts(e["start_ms"]), e["id"], e["lens_id"], e["type"], e.get("score") or 0))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
