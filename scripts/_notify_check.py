import json
import urllib.error
import urllib.request

BASE = "http://192.168.50.20:8600"


def call(method, path, token=None, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, r.read().decode()
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode()


import sys

pw = sys.argv[1] if len(sys.argv) > 1 else ""
st, body = call("POST", "/api/auth/login", body={"username": "admin", "password": pw})
tok = json.loads(body)["token"]

for target in ("webhook", "mqtt", "bogus"):
    st, body = call("POST", "/api/notify/test", tok, {"target": target})
    print(f"notify/test {target:8s} -> {st} {body.strip()[:120]}")

st, body = call("GET", "/api/settings", tok)
cfg = json.loads(body)
print("settings:", {k: cfg[k] for k in ("webhook_url", "mqtt_enabled", "mqtt_broker") if k in cfg})
