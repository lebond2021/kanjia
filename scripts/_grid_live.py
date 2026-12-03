"""Watch the 16x16 grid on the live box: sample motion scores and new events.

Runs until KANJIA_MINUTES elapse, printing a line whenever a lens reports a
non-zero score or a new event shows up, then a summary with the peak values.
"""
import json
import os
import sys
import time
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")
MINUTES = float(os.environ.get("KANJIA_MINUTES", "8"))
if not PASS:
    sys.exit("set KANJIA_PASS")


def call(path, body=None, token=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method="GET" if body is None else "POST")
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=25) as r:
        return json.loads(r.read().decode() or "{}")


token = call("/api/auth/login", {"username": "admin", "password": PASS})["token"]
cams = call("/api/cameras", token=token)
names = {}
for c in cams.get("cameras", []):
    for l in c.get("lenses", []):
        names[l["id"]] = "%s · %s" % (c.get("name", "?"), l.get("name", l["id"]))

peak = {}
seen = set()
first = call("/api/events?limit=1", token=token)
for e in first.get("events") or []:
    seen.add(e.get("id"))

deadline = time.time() + MINUTES * 60
while time.time() < deadline:
    info = call("/api/system/info", token=token)
    for m in info.get("motion") or []:
        lid = m.get("lens") or m.get("lens_id")
        score = float(m.get("last_score") or 0)
        changed = int(m.get("last_changed") or 0)
        best = peak.get(lid) or (0.0, 0, 0)
        if score > best[0] or changed > best[1]:
            peak[lid] = (max(score, best[0]), max(changed, best[1]), best[2] + 1)
        if score > 0:
            print("%s  %s  score=%.4f changed=%d" % (time.strftime("%H:%M:%S"), names.get(lid, lid), score, changed), flush=True)
    ev = call("/api/events?limit=20", token=token)
    for e in ev.get("events") or []:
        if e.get("id") in seen:
            continue
        seen.add(e.get("id"))
        dets = e.get("detections") or []
        if isinstance(dets, str):
            try:
                dets = json.loads(dets or "[]")
            except ValueError:
                dets = []
        box = (dets[0].get("box") if dets and isinstance(dets[0], dict) else "-")
        print("%s  EVENT %s %s %s score=%.2f box=%s" % (
            time.strftime("%H:%M:%S"), e.get("id"), names.get(e.get("lens_id"), e.get("lens_id")),
            e.get("type"), float(e.get("score") or 0), box), flush=True)
    time.sleep(10)

print("--- summary over %.0f min ---" % MINUTES)
for lid, (score, changed, hits) in sorted(peak.items(), key=lambda kv: -kv[1][0]):
    print("%-28s peak_score=%.4f peak_changed=%d samples=%d" % (names.get(lid, lid), score, changed, hits))
print("events", len(seen) - len([e for e in first.get("events") or []]))
