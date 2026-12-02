"""Dump candidate crops locally for eyeballing."""
import json
import os
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ["KANJIA_PASS"]
OUT = os.path.join(os.path.dirname(__file__), "..", "runs", "face")
os.makedirs(OUT, exist_ok=True)


def req(path, body=None, token=""):
    r = urllib.request.Request(BASE + path, data=json.dumps(body).encode() if body else None)
    if body:
        r.add_header("Content-Type", "application/json")
    if token:
        r.add_header("Authorization", "Bearer " + token)
    return urllib.request.urlopen(r, timeout=30).read()


token = json.loads(req("/api/auth/login", {"username": "admin", "password": PASS}))["token"]
cands = json.loads(req("/api/faces/candidates?scope=all", token=token))["candidates"]
print([(c["id"], c["score"]) for c in cands])
for c in cands:
    blob = req(c["thumb"], token=token)
    path = os.path.join(OUT, "cand-%d.jpg" % c["id"])
    open(path, "wb").write(blob)
    print(path, len(blob))
