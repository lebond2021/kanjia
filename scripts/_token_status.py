#!/usr/bin/env python3
"""Check kanjia token status and try a manual refresh round-trip."""
import json
import sys
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:8600"
PW = sys.argv[1] if len(sys.argv) > 1 else ""


def call(path, data=None, token=None):
    body = json.dumps(data).encode() if data is not None else None
    req = urllib.request.Request(BASE + path, data=body, method="POST" if body else "GET")
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=40) as r:
        return json.loads(r.read().decode())


tok = call("/api/auth/login", {"username": "admin", "password": PW})["token"]
print("token status:", json.dumps(call("/api/system/xiaomi", token=tok), ensure_ascii=False))
print("counts:", call("/api/system/info", token=tok)["counts"])
