"""Put the first lens back to "inherit global" (used after acceptance runs)."""
import json
import sys
import urllib.parse
import urllib.request

BASE = "http://192.168.50.20:8600"
PW = sys.argv[1]


def call(path, body=None, token=None, method=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method or ("POST" if data else "GET"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, json.loads(r.read().decode() or "{}")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode(errors="replace")


_, t = call("/api/auth/login", {"username": "admin", "password": PW})
tok = t["token"]
_, cams = call("/api/cameras", token=tok)
lens = cams["cameras"][0]["lenses"][0]["id"]
q = urllib.parse.quote(lens, safe="")
st, r = call(f"/api/lenses/{q}/settings", {"exclude": [], "motion": {}, "ai": {}}, tok, "PUT")
print("reset:", st, r)
st, r = call(f"/api/lenses/{q}/settings", token=tok)
print("now:", json.dumps({"settings": r.get("settings"), "effective": r.get("effective")}, ensure_ascii=False))
