"""Probe the new endpoints: /api/xiaomi/devices and the thumbnail width param."""

import json
import os
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
USER = os.environ.get("KANJIA_USER", "admin")
PASS = os.environ["KANJIA_PASS"]


def call(path, method="GET", body=None, token=None):
    data = None
    headers = {"Accept": "application/json"}
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=40) as r:
            return r.status, r.read(), dict(r.headers)
    except urllib.error.HTTPError as e:
        return e.code, e.read(), dict(e.headers)


status, raw, _ = call("/api/auth/login", "POST", {"username": USER, "password": PASS})
tok = json.loads(raw)["token"]
print("login", status)

status, raw, _ = call("/api/xiaomi/devices", token=tok)
print("devices", status)
try:
    d = json.loads(raw)
    print("count", d.get("count"), "error", d.get("error"))
    for dev in (d.get("devices") or [])[:10]:
        print("  ", dev.get("did"), "|", dev.get("name"), "|", dev.get("model"),
              "| camera", dev.get("camera"), "| added", dev.get("added"),
              "| online", dev.get("online"), "|", dev.get("room"))
except Exception as e:
    print("body", raw[:400], e)

# thumbnail width
status, raw, _ = call("/api/events?limit=3", token=tok)
evs = json.loads(raw)["events"]
for e in evs[:2]:
    if not e.get("thumb_path"):
        continue
    s1, b1, h1 = call("/api/events/%d/thumb" % e["id"], token=tok)
    s2, b2, h2 = call("/api/events/%d/thumb?w=480" % e["id"], token=tok)
    print("thumb", e["id"], "full", s1, len(b1), h1.get("Content-Type"),
          "| w480", s2, len(b2), "ratio %.2f" % (len(b2) / max(1, len(b1))))
