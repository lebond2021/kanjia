import os
import json
import urllib.parse
import urllib.request

BASE = "http://127.0.0.1:8600"


def call(path, method="GET", body=None, token=None, headers=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    with urllib.request.urlopen(req, timeout=30) as r:
        return r.status, r.read(), dict(r.headers)


pw = open("/vol5/1000/kanjia/.pw").read().strip() if False else os.environ.get("KANJIA_PASS", "")
st, raw, _ = call("/api/auth/login", "POST", {"username": "admin", "password": pw})
tok = json.loads(raw)["token"]

st, raw, _ = call("/api/recordings?limit=2", token=tok)
rec = json.loads(raw)
seg = rec["segments"][0]
print("segment", seg["id"], seg["bytes"], seg["path"])

sid = seg["id"]
st, raw, h = call(f"/media/{sid}?t={tok}", headers={"Range": "bytes=0-1023"})
print("media range", st, len(raw), h.get("Content-Type"), h.get("Content-Range"))

st, raw, h = call(f"/media/{sid}?t={tok}")
print("media full", st, len(raw), h.get("Content-Length"))

lens = seg["lens_id"]
q = urllib.parse.urlencode({"lens": lens})
st, raw, _ = call("/api/timeline?" + q, token=tok)
tl = json.loads(raw)
print("timeline", lens, "spans", len(tl.get("spans", [])))

st, raw, h = call("/hls/" + urllib.parse.quote(lens, safe="") + "/index.m3u8?t=" + tok)
print("hls", st, raw[:60], h.get("Content-Type"))
