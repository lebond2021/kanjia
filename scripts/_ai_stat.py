#!/usr/bin/env python3
"""Print the per-lens AI counters so a deploy's effect can be read off directly.

Usage: KANJIA_PASS_FILE=/tmp/kj_pass python3 scripts/_ai_stat.py [--base URL]
"""
from __future__ import annotations

import argparse
import json
import os
import pathlib
import urllib.request


def password() -> str:
    pw = os.environ.get("KANJIA_PASS", "")
    if pw:
        return pw
    f = os.environ.get("KANJIA_PASS_FILE", "")
    if f and pathlib.Path(f).exists():
        return pathlib.Path(f).read_text(encoding="utf-8").strip()
    return ""


def call(base: str, path: str, token: str = "", body: dict | None = None) -> dict:
    data = None
    headers = {"Accept": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(base + path, data=data, headers=headers,
                                 method="POST" if body is not None else "GET")
    with urllib.request.urlopen(req, timeout=20) as r:
        return json.loads(r.read().decode())


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default=os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600"))
    args = ap.parse_args()

    tok = call(args.base, "/api/auth/login", body={"username": "admin", "password": password()})
    token = tok.get("token", "")
    st = call(args.base, "/api/ai/status", token)
    print("ready=%s infer_ms=%s fps=%s" % (st.get("ready"), st.get("last_infer_ms"), st.get("fps")))
    for l in st.get("lenses", []):
        print("%-24s frames=%-6s events=%-4s skipped=%-6s still=%-5s static=%-5s lat=%sms"
              % (l.get("lens"), l.get("frames"), l.get("events"), l.get("skipped_still"),
                 l.get("dropped_still"), l.get("dropped_static"), l.get("latency_ms")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
