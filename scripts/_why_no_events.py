import json, os, sys, time, urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")


def call(path, data=None, token=None, method=None):
    body = json.dumps(data).encode() if data is not None else None
    req = urllib.request.Request(BASE + path, data=body, method=method or ("POST" if body else "GET"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=20) as r:
        return json.loads(r.read().decode())


tok = call("/api/auth/login", {"username": "admin", "password": PASS})["token"]

ai = call("/api/ai/status", token=tok)
print("== ai status ==")
print(json.dumps(ai, ensure_ascii=False)[:1400])

info = call("/api/system/info", token=tok)
print("== motion ==")
for m in info.get("motion", []):
    print(json.dumps(m, ensure_ascii=False))
print("== live ==")
for l in info.get("live", []):
    print(json.dumps(l, ensure_ascii=False)[:300])

now = int(time.time() * 1000)
day = now - 24 * 3600 * 1000
ev = call(f"/api/events?from={day}&limit=500&order=desc", token=tok)
items = ev.get("events") or ev.get("items") or []
print("== events last 24h:", len(items))
for e in items[:12]:
    print(e["id"], e["type"], e["start_ms"], e.get("score"), e.get("lens_id"))
if items:
    print("newest", items[0]["start_ms"], "age_min", round((now - items[0]["start_ms"]) / 60000, 1))
