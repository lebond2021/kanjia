#!/usr/bin/env python3
"""Force a token refresh through the API and report the new expiry."""
import json
import sys
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:8600"
PW = sys.argv[1] if len(sys.argv) > 1 else ""


def call(path, data=None, token=None, method=None):
    body = json.dumps(data).encode() if data is not None else None
    req = urllib.request.Request(BASE + path, data=body, method=method or ("POST" if body is not None else "GET"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=45) as r:
            return r.status, json.loads(r.read().decode())
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read().decode()[:300]


st, body = call("/api/auth/login", {"username": "admin", "password": PW})
tok = body["token"]
print("before:", json.dumps(call("/api/system/xiaomi", token=tok)[1], ensure_ascii=False))
code, res = call("/api/system/xiaomi/refresh", {}, token=tok, method="POST")
print("refresh:", code, json.dumps(res, ensure_ascii=False)[:400])
