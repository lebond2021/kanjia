"""Check the 16x16 motion grid on the live box: thresholds, zone masks, and a
short sample of last_score / last_changed per lens."""
import json
import os
import sys
import time
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")
if not PASS:
    sys.exit("set KANJIA_PASS")


def call(path, body=None, token=None, method=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method or ("GET" if body is None else "POST"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=20) as r:
        return r.status, json.loads(r.read().decode() or "{}")


_, tok = call("/api/auth/login", {"username": "admin", "password": PASS})
token = tok["token"]
_, cfg = call("/api/settings", token=token)
print("motion_threshold", cfg.get("motion_threshold"), "min_delta", cfg.get("motion_min_delta"))

_, cams = call("/api/cameras", token=token)
lens_ids = []
for c in cams.get("cameras", []):
    for l in c.get("lenses", []):
        lens_ids.append(l["id"])

for lid in lens_ids:
    _, z = call("/api/lenses/%s/zones" % urllib.parse.quote(lid, safe=""), token=token)
    print("zones", lid, "rects", len(z.get("exclude") or []), "masked_cells", z.get("masked_cells"), "bits", z.get("mask_bits"))

for i in range(6):
    _, info = call("/api/system/info", token=token)
    rows = []
    for m in info.get("motion") or []:
        rows.append("%s score=%.4f changed=%s frames=%s" % (m.get("lens"), m.get("last_score", 0), m.get("last_changed"), m.get("frames")))
    print("sample %d | %s" % (i, " ; ".join(rows)))
    time.sleep(10)
