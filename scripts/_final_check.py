import json
import sys
import urllib.error
import urllib.request

BASE = "http://192.168.50.20:8600"
PW = sys.argv[1]


def call(path, method="GET", body=None, token=None, raw=False):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            payload = r.read()
            if raw:
                return r.status, payload, dict(r.headers)
            return r.status, json.loads(payload.decode() or "{}")
    except urllib.error.HTTPError as e:
        return e.code, e.read()[:200]


st, body = call("/api/auth/login", "POST", {"username": "admin", "password": PW})
tok = body.get("token")
print("login", st)

st, info = call("/api/system/info", token=tok)
print("counts", info["counts"], "storage", info["storage"])
print("motion", [(m["lens"], m["frames"], m["events"]) for m in info.get("motion", [])])

st, ev = call("/api/events?limit=5", token=tok)
print("events", st, "count", ev.get("count"))
for e in ev.get("events", [])[:3]:
    print("  ", e["id"], e["lens_id"], e["type"], round(e["score"], 3), "person", e["has_person"],
          "clip", bool(e.get("clip_path")), "thumb", bool(e.get("thumb_path")))

first = (ev.get("events") or [{}])[0]
if first.get("id"):
    st, raw, hdrs = call(f"/api/events/{first['id']}/thumb?t={tok}", raw=True)
    print("thumb", st, len(raw) if isinstance(raw, bytes) else raw, hdrs.get("Content-Type"))

st, tl = call("/api/timeline?lens=" + (first.get("lens_id") or ""), token=tok)
print("timeline spans", len(tl.get("spans", [])))

st, rec = call("/api/recordings?limit=3", token=tok)
print("recordings", st, rec.get("count"))
if rec.get("segments"):
    sid = rec["segments"][0]["id"]
    st, raw, hdrs = call(f"/media/{sid}?t={tok}", raw=True)
    print("media", st, len(raw) if isinstance(raw, bytes) else raw, hdrs.get("Content-Type"))

lens = first.get("lens_id") or ""
st, raw, hdrs = call(f"/hls/{lens}/index.m3u8?t={tok}", raw=True)
print("hls", st, (raw[:80] if isinstance(raw, bytes) else raw), hdrs.get("Content-Type"))

st, ai = call("/api/ai/status", token=tok)
print("ai", ai["enabled"], ai["runtime"], ai["min_score"], "lenses", len(ai.get("lenses", [])))
