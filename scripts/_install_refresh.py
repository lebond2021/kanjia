#!/usr/bin/env python3
"""Install the freshest known refresh token (rotation-aware) and verify renewal."""
import json
import os
import sys
import time
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:8600"
PASSWORD = sys.argv[1] if len(sys.argv) > 1 else ""


def call(path, data=None, token=None):
    body = json.dumps(data).encode() if data is not None else None
    req = urllib.request.Request(BASE + path, data=body, method="POST" if body else "GET")
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=40) as r:
        return json.loads(r.read().decode())


def candidate_tokens():
    out = []
    for path in ("/tmp/kj_new_token.json", "/vol3/@appconf/minvr/miloco/auth_info.json"):
        try:
            d = json.load(open(path))
        except Exception:
            continue
        rt = d.get("refresh_token") or ""
        if rt:
            out.append((path, rt))
    return out


login = call("/api/auth/login", {"username": "admin", "password": PASSWORD})
tok = login["token"]
print("login ok")

for path, rt in candidate_tokens():
    print(f"trying {path} (len {len(rt)})")
    try:
        res = call("/api/system/xiaomi", {"refresh_token": rt}, token=tok)
        print("  ->", res)
        break
    except urllib.error.HTTPError as exc:
        print("  -> FAILED", exc.code, exc.read().decode()[:200])
else:
    print("no usable refresh token")
    sys.exit(1)

for _ in range(25):
    time.sleep(1)
    st = call("/api/system/xiaomi", token=tok)
    if st.get("has_refresh") and st.get("expires_at_ms"):
        break
print("status:", st)
print("counts:", call("/api/system/info", token=tok)["counts"])
