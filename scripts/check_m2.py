#!/usr/bin/env python3
"""Read-only M2 status probe: hub stats, recordings, timeline, media, ffprobe."""
from __future__ import annotations

import argparse
import json
import sys
import urllib.error
import urllib.request

import paramiko

BASE = "http://192.168.50.20:8600"


def call(method: str, path: str, token: str | None = None, body=None):
    data = json.dumps(body).encode() if body is not None else None
    headers = {"Content-Type": "application/json"} if data else {}
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read() or b"{}")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--password", required=True)
    ap.add_argument("--ssh-password", required=True)
    args = ap.parse_args()

    st, body = call("POST", "/api/auth/login", None, {"username": "admin", "password": args.password})
    if st != 200:
        print("login failed", st, body)
        return 1
    tok = body["token"]

    st, info = call("GET", "/api/system/info", tok)
    print("== info", st, "counts", info.get("counts"), "storage", info.get("storage"))
    for live in info.get("live") or []:
        print("   live", {k: live[k] for k in ("id", "running", "subs", "generation", "frames", "drops", "resets", "reconnects", "lenses")})

    st, rec = call("GET", "/api/recordings?limit=10", tok)
    segs = rec.get("segments") or []
    print("== recordings", st, len(segs))
    for s in segs[:6]:
        print("  ", s["lens_id"], s["path"].split("/")[-1], s["bytes"], s["codec"], s["width"], s["height"], "keys", len(s.get("keyframes") or []))

    st, tl = call("GET", "/api/timeline", tok)
    print("== timeline", st, json.dumps(tl)[:300])

    if segs:
        sid = segs[0]["id"]
        req = urllib.request.Request(f"{BASE}/media/{sid}?t={tok}", headers={"Range": "bytes=0-31"})
        with urllib.request.urlopen(req, timeout=30) as r:
            head = r.read()
        print("== media", head[:20])

    c = paramiko.SSHClient()
    c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    c.connect("192.168.50.20", username="nick", password=args.ssh_password, timeout=20)
    cmd = "find /vol5/1000/kanjia/data/recordings -name '*.mp4' -newermt '-20 minutes' -printf '%p %s\\n' | head -6"
    _, out, err = c.exec_command(f"echo {args.ssh_password} | sudo -S bash -lc \"{cmd}\"", timeout=120)
    print("== files\n" + out.read().decode(errors="replace"))
    c.close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
