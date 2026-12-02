#!/usr/bin/env python3
"""Print the live detection state: pipelines, frames, last scores, lens flags."""
import json
import os
import sys
import urllib.parse
import urllib.request

BASE = os.environ.get("KANJIA_URL", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")
TOKEN = ""


def call(path, method="GET", body=None):
    data = json.dumps(body).encode() if body is not None else None
    h = {"Content-Type": "application/json"} if data else {}
    if TOKEN:
        h["Authorization"] = "Bearer " + TOKEN
    req = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    with urllib.request.urlopen(req, timeout=20) as r:
        return json.loads(r.read())


def main():
    global TOKEN
    TOKEN = call("/api/auth/login", "POST", {"username": "admin", "password": PASS})["token"]
    info = call("/api/system/info")
    print("uptime_s", info.get("uptime_s"))
    for m in info.get("motion") or []:
        print("motion", m)
    for l in info.get("live") or []:
        print("live", l)
    cams = call("/api/cameras")
    for c in cams.get("cameras") or []:
        for l in c.get("lenses") or []:
            print("lens", l.get("id"), "enabled", l.get("enabled"), "record", l.get("record"),
                  "detect", l.get("detect"), "camera", c.get("name"))
    codes = {}
    for l in (info.get("motion") or []):
        codes[l.get("lens")] = l.get("last_score")
    print("scores", codes)


if __name__ == "__main__":
    if not PASS:
        sys.exit("set KANJIA_PASS")
    main()
