"""Rotate the administrator password and verify the new one works."""
import json
import os
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
OLD = os.environ["KANJIA_OLD"]
NEW = os.environ["KANJIA_NEW"]


def call(path, payload=None, token=None, method="POST"):
    data = None if payload is None else json.dumps(payload).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read() or b"{}")


status, body = call("/api/auth/login", {"username": "admin", "password": OLD})
print("login(old)", status)
if status != 200:
    raise SystemExit("old password rejected: %s" % body)
token = body["token"]

status, body = call("/api/auth/password", {"old": OLD, "new": NEW}, token=token)
print("change", status, body)

status, body = call("/api/auth/login", {"username": "admin", "password": NEW})
print("login(new)", status)
status, body = call("/api/auth/login", {"username": "admin", "password": OLD})
print("login(old again, expect 401)", status)
