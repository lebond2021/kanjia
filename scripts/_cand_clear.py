"""Delete every stored face candidate (cleanup after tests / bad crops)."""
import json
import os
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ["KANJIA_PASS"]


def req(path, body=None, token="", method=None):
    r = urllib.request.Request(BASE + path, data=json.dumps(body).encode() if body else None,
                               method=method)
    if body:
        r.add_header("Content-Type", "application/json")
    if token:
        r.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(r, timeout=30) as res:
        return json.loads(res.read() or b"{}")


token = req("/api/auth/login", {"username": "admin", "password": PASS})["token"]
items = req("/api/faces/candidates?scope=all&limit=200", token=token)["candidates"]
for c in items:
    req("/api/faces/candidates/%d" % c["id"], token=token, method="DELETE")
print("deleted", len(items), "candidates")
