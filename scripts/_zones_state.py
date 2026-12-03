#!/usr/bin/env python3
"""Show (and optionally restore) lens exclusion zones over HTTP."""
import json
import os
import pathlib
import sys
import urllib.parse
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://127.0.0.1:8600")
PASS_FILE = os.environ.get("KANJIA_PASS_FILE", "/tmp/kj_pass")

ORIGINAL = {
    "14e50f073c83a0d2#2": [
        [0, 0.25, 1, 0.125],
        [0, 0.375, 1, 0.125],
        [0, 0.5, 1, 0.125],
        [0.875, 0.625, 0.125, 0.125],
        [0.875, 0.75, 0.125, 0.125],
    ],
    "14e50f073c83a0d2#1": [
        [0, 0.25, 1, 0.125],
        [0, 0.375, 1, 0.125],
        [0.375, 0.5, 0.625, 0.125],
    ],
    "4f83d53103567a43#1": [],
}


def call(path, token="", body=None, method=None):
    headers = {"Accept": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(
        BASE + path, data=data, headers=headers, method=method or ("POST" if body is not None else "GET")
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        return json.loads(resp.read())


def main():
    restore = "--restore" in sys.argv
    pw = pathlib.Path(PASS_FILE).read_text().strip()
    token = call("/api/auth/login", body={"username": "admin", "password": pw})["token"]
    for lens, want in ORIGINAL.items():
        path = "/api/lenses/" + urllib.parse.quote(lens, safe="") + "/zones"
        cur = call(path, token)
        have = cur.get("exclude") or []
        state = "ok" if have == want else "DIFF"
        print(f"{lens}: rects={len(have)} cells={cur.get('masked_cells')} {state}")
        if restore and have != want:
            call(path, token, body={"exclude": want}, method="PUT")
            after = call(path, token)
            print(f"  restored -> rects={len(after.get('exclude') or [])} cells={after.get('masked_cells')}")


if __name__ == "__main__":
    main()
