"""Set the motion threshold on the live box and read it back."""
import json
import os
import sys
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")
WANT = float(os.environ.get("KANJIA_THRESHOLD", "0.008"))
if not PASS:
    sys.exit("set KANJIA_PASS")


def call(path, body=None, token=None, method=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method or ("GET" if body is None else "POST"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=30) as r:
        return r.status, json.loads(r.read().decode() or "{}")


def login():
    _, tok = call("/api/auth/login", {"username": "admin", "password": PASS})
    return tok["token"]


token = login()
_, cfg = call("/api/settings", token=token)
print("before", cfg.get("motion_threshold"))
if abs(float(cfg.get("motion_threshold") or 0) - WANT) > 1e-9:
    status, body = call("/api/settings", {"motion_threshold": WANT}, token=token, method="PUT")
    print("put", status, body)
    for _ in range(30):
        import time
        time.sleep(1)
        try:
            token = login()
            _, cfg = call("/api/settings", token=token)
            break
        except Exception:
            continue
print("after", cfg.get("motion_threshold"))
