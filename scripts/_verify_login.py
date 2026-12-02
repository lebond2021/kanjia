"""Verify the kanjia-owned Xiaomi credential chain: status -> force refresh -> status."""
import json
import sys
import urllib.error
import urllib.request

BASE = "http://192.168.50.20:8600"
PW = sys.argv[1] if len(sys.argv) > 1 else ""


def call(path, method="GET", body=None, token=None):
    data = json.dumps(body).encode() if body is not None else None
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=120) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw or b"{}")
        except Exception:
            return e.code, {"raw": raw[:300].decode("utf-8", "replace")}


st, out = call("/api/auth/login", "POST", {"username": "admin", "password": PW})
if st != 200:
    print("login failed:", st, out)
    sys.exit(1)
tok = out["token"]
print("login: 200")

st, before = call("/api/system/xiaomi", token=tok)
print("before:", st, json.dumps(before, ensure_ascii=False))

st, refreshed = call("/api/system/xiaomi/refresh", "POST", {}, tok)
print("refresh:", st, json.dumps(refreshed, ensure_ascii=False))

st, after = call("/api/system/xiaomi", token=tok)
print("after:", st, json.dumps(after, ensure_ascii=False))

st, info = call("/api/system/info", token=tok)
live = info.get("live") or []
print("counts:", info.get("counts"))
for s in live:
    print("  live:", s.get("id"), "running=", s.get("running"), "subs=", s.get("subs"),
          "frames=", s.get("frames"), "reconnects=", s.get("reconnects"), "drops=", s.get("drops"))
