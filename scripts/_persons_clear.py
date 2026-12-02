"""Delete demo persons left over by screenshot/UI scripts."""
import json
import os
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ["KANJIA_PASS"]


def req(path, body=None, token="", method=None):
    r = urllib.request.Request(BASE + path, data=json.dumps(body).encode() if body else None, method=method)
    if body:
        r.add_header("Content-Type", "application/json")
    if token:
        r.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(r, timeout=20) as res:
        return json.loads(res.read() or b"{}")


token = req("/api/auth/login", {"username": "admin", "password": PASS})["token"]
for p in req("/api/persons", token=token)["persons"]:
    if p["name"] in ("奶奶", "示例人物", "张三") or p.get("face_count", 0) == 0:
        req("/api/persons/%d" % p["id"], token=token, method="DELETE")
        print("deleted", p["name"], p.get("face_count"))
