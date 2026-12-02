"""Check PTZ capabilities for every lens."""
import json
import sys
import urllib.parse
import urllib.request

BASE = "http://192.168.50.20:8600"


def api(path, token=None, body=None, method=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method or ("POST" if data else "GET"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=40) as r:
        return json.loads(r.read().decode())


pw = sys.argv[1]
tok = api("/api/auth/login", body={"username": "admin", "password": pw})["token"]
cams = api("/api/cameras", tok)["cameras"]
for c in cams:
    for l in c["lenses"]:
        q = urllib.parse.quote(l["id"])
        try:
            caps = api("/api/ptz/" + q, tok)
            print(f"{l['id']:<26} model={c['model']:<24} caps={caps}")
        except urllib.error.HTTPError as e:
            print(f"{l['id']:<26} model={c['model']:<24} http={e.code} body={e.read().decode()[:200]}")
