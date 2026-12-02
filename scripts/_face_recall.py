"""Try face detection over the newest person/vehicle events; report per-event counts."""
import json
import os
import sys
import urllib.request
import uuid

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")


def req(method, path, body=None, tok="", raw=False):
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(BASE + path, data=data, method=method)
    if data:
        r.add_header("Content-Type", "application/json")
    if tok:
        r.add_header("Authorization", "Bearer " + tok)
    try:
        with urllib.request.urlopen(r, timeout=30) as resp:
            b = resp.read()
            return resp.status, (b if raw else json.loads(b or b"{}"))
    except urllib.error.HTTPError as e:
        return e.code, {}


def post_file(tok, path, blob):
    b = "----kj" + uuid.uuid4().hex
    body = b"".join([
        ("--" + b + "\r\n").encode(),
        b'Content-Disposition: form-data; name="file"; filename="p.jpg"\r\n',
        b"Content-Type: image/jpeg\r\n\r\n",
        blob,
        ("\r\n--" + b + "--\r\n").encode(),
    ])
    r = urllib.request.Request(BASE + path, data=body, method="POST")
    r.add_header("Content-Type", "multipart/form-data; boundary=" + b)
    r.add_header("Authorization", "Bearer " + tok)
    try:
        with urllib.request.urlopen(r, timeout=60) as resp:
            return resp.status, json.loads(resp.read() or b"{}")
    except urllib.error.HTTPError as e:
        return e.code, {}


st, r = req("POST", "/api/auth/login", {"username": "admin", "password": PASS})
tok = r.get("token", "")
st, ev = req("GET", "/api/events?limit=60", tok=tok)
events = ev.get("events") or []
print("events", len(events))
hits = 0
for e in events[:25]:
    st, blob = req("GET", f"/api/events/{e['id']}/thumb", tok=tok, raw=True)
    if st != 200 or len(blob) < 1000:
        print(e["id"], e["type"], "thumb-missing", st)
        continue
    st, t = post_file(tok, "/api/faces/test", blob)
    n = t.get("count", 0)
    if n:
        hits += 1
    print(f"{e['id']} {e['type']:<8} score={e.get('score', 0):.2f} bytes={len(blob):<7} faces={n}",
          [round(f["score"], 2) for f in (t.get("faces") or [])][:4])
print("events with faces:", hits)
