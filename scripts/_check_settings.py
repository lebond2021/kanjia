import json
import sys
import time
import urllib.error
import urllib.request

BASE = "http://192.168.50.20:8600"
PW = sys.argv[1] if len(sys.argv) > 1 else ""


def call(path, method="GET", body=None, token=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=15) as r:
            return r.status, json.loads(r.read().decode() or "{}")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read().decode() or "{}")


st, body = call("/api/auth/login", "POST", {"username": "admin", "password": PW})
print("login", st, body.get("must_change_password"))
tok = body.get("token")
if not tok:
    raise SystemExit("no token")

st, cfg = call("/api/settings", token=tok)
print("settings GET", st, json.dumps(cfg, ensure_ascii=False))

payload = dict(cfg)
payload["webhook_url"] = cfg.get("webhook_url", "")
st, r = call("/api/settings", "PUT", payload, token=tok)
print("settings PUT", st, json.dumps(r, ensure_ascii=False)[:300])

time.sleep(6)
st, info = call("/api/system/info", token=tok)
print("info", st, "counts", info.get("counts"))
for s in info.get("live", []):
    print("  live", s["id"], "running", s["running"], "frames", s["frames"], "drops", s["drops"], "lenses", s.get("lenses"))
print("ai", json.dumps(call("/api/ai/status", token=tok)[1], ensure_ascii=False)[:200])
