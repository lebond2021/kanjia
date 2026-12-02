"""M15 clip backfill: dry run, then cut a small batch and verify the slice.

Password comes from KANJIA_PASS (never argv: PowerShell eats the braces).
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


def req(path, method="GET", body=None, raw=False, timeout=300):
    url = BASE + path
    data = None
    headers = {}
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if TOKEN:
        headers["Authorization"] = "Bearer " + TOKEN
    r = urllib.request.Request(url, data=data, headers=headers, method=method)
    with urllib.request.urlopen(r, timeout=timeout) as resp:
        payload = resp.read()
        if raw:
            return resp.status, payload, dict(resp.headers)
        return resp.status, json.loads(payload or b"{}")


def login():
    global TOKEN
    st, d = req("/api/auth/login", "POST", {"username": "admin", "password": PASS})
    TOKEN = d["token"]
    print("login", st)


def check(name, cond, detail=""):
    print(("PASS " if cond else "FAIL ") + name + (("  " + str(detail)) if detail else ""))
    if not cond:
        raise SystemExit(1)


def main():
    login()
    st, d = req("/api/maintenance/clips", "POST", {"dry_run": True})
    rep = d["result"]
    print("dry", json.dumps(rep, ensure_ascii=False))
    check("dry run reports candidates", rep["candidates"] >= rep["made"])

    st, d = req("/api/maintenance/clips", "POST", {"dry_run": False, "limit": 3})
    rep = d["result"]
    print("apply", json.dumps(rep, ensure_ascii=False))

    # Find an event that has a clip now.
    st, d = req("/api/events?limit=200&clip=1") if False else req("/api/events?limit=200")
    events = d.get("events") or d.get("items") or []
    with_clip = [e for e in events if e.get("clip_path")]
    check("some events have clips", len(with_clip) > 0, len(with_clip))
    ev = with_clip[0]
    body = urllib.request.Request(
        BASE + "/api/events/%d/clip" % ev["id"],
        headers={"Authorization": "Bearer " + TOKEN, "Range": "bytes=0-63"},
    )
    with urllib.request.urlopen(body, timeout=60) as resp:
        chunk = resp.read()
        code = resp.status
    check("clip streams bytes", code in (200, 206) and len(chunk) > 0, "%d %dB" % (code, len(chunk)))
    check("clip looks like mp4", b"ftyp" in chunk[:32], chunk[:16].hex())

    if rep["made"] == 0:
        print("NOTE nothing to cut right now (no events missing clips)\n")


if __name__ == "__main__":
    main()
    print("all clip checks passed")
