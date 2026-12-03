"""Confirms continuous mode keeps writing segments: samples recorder counters."""
import json
import os
import time
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600").rstrip("/")
PASS = os.environ.get("KANJIA_PASS", "")


def call(method, path, token=None, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=30) as r:
        return json.loads(r.read() or b"{}")


tok = call("POST", "/api/auth/login", body={"username": "admin", "password": PASS})["token"]
before = {r["lens"]: r for r in call("GET", "/api/system/info", tok).get("recorders", [])}
time.sleep(75)
after = {r["lens"]: r for r in call("GET", "/api/system/info", tok).get("recorders", [])}
for lens, row in after.items():
    b = before.get(lens, {})
    print("%-18s mode=%-10s segments %d -> %d  frames %d -> %d  idle %d -> %d" % (
        lens, row.get("mode"),
        b.get("segments", 0), row.get("segments", 0),
        b.get("frames", 0), row.get("frames", 0),
        b.get("idle_frames", 0), row.get("idle_frames", 0)))
