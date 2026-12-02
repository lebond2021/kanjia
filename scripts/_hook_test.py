import json
import sys
import urllib.error
import urllib.request

BASE = "http://192.168.50.20:8600"
HOOK = "http://127.0.0.1:8899/hook"


def call(method, path, token=None, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=25) as r:
            return r.status, r.read().decode()
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode()


pw = sys.argv[1] if len(sys.argv) > 1 else ""
st, body = call("POST", "/api/auth/login", body={"username": "admin", "password": pw})
tok = json.loads(body)["token"]

st, body = call("PUT", "/api/settings", tok, {"webhook_url": HOOK})
print("set webhook:", st, body.strip()[:100])

st, body = call("POST", "/api/notify/test", tok, {"target": "webhook"})
print("test webhook:", st, body.strip()[:160])

st, body = call("PUT", "/api/settings", tok, {"webhook_url": ""})
print("revert:", st, body.strip()[:60])
