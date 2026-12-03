import json, os, sys, urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")


def call(path, body=None, method=None, token=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method or ("POST" if data else "GET"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=60) as r:
        return json.loads(r.read().decode() or "{}")


tok = call("/api/auth/login", {"username": "admin", "password": PASS})["token"]
for eid in [int(x) for x in sys.argv[1:]] or [2213, 489]:
    try:
        r = call("/api/faces/candidates/scan", {"event_id": eid}, token=tok)
        print(eid, json.dumps(r, ensure_ascii=False))
    except Exception as e:
        print(eid, "ERR", e)
print("candidates:", json.dumps(call("/api/faces/candidates?limit=5&scope=all", token=tok), ensure_ascii=False)[:400])
