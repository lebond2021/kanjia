import json
import sys
import time
import urllib.error
import urllib.request

BASE = "http://192.168.50.20:8600"


def call(method, path, token=None, body=None, timeout=20):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read().decode()
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode()
    except Exception as e:  # noqa: BLE001
        return 0, f"{type(e).__name__}: {e}"


def wait_back(label):
    for i in range(25):
        time.sleep(1.2)
        st, body = call("GET", "/api/health", timeout=4)
        if st == 200:
            print(f"{label}: back after ~{(i + 1) * 1.2:.0f}s")
            return True
    print(f"{label}: never came back")
    return False


pw = sys.argv[1] if len(sys.argv) > 1 else ""
st, body = call("POST", "/api/auth/login", body={"username": "admin", "password": pw})
tok = json.loads(body)["token"]

st, body = call("GET", "/api/settings", tok)
print("before:", {k: json.loads(body)[k] for k in ("retain_days", "event_retain_days", "webhook_url")})

st, body = call("PUT", "/api/settings", tok, {"retain_days": 10, "event_retain_days": 30})
print("set retention ->", st)
wait_back("retention")

st, body = call("POST", "/api/auth/login", body={"username": "admin", "password": pw})
tok = json.loads(body)["token"]
st, body = call("PUT", "/api/settings", tok, {"webhook_url": ""})
print("clear webhook ->", st)
wait_back("webhook")

st, body = call("POST", "/api/auth/login", body={"username": "admin", "password": pw})
tok = json.loads(body)["token"]
st, body = call("GET", "/api/settings", tok)
cfg = json.loads(body)
print("after:", {k: cfg[k] for k in ("retain_days", "event_retain_days", "webhook_url", "segment_sec")})

time.sleep(4)
st, body = call("GET", "/api/system/info", tok)
info = json.loads(body)
print("live:", [(s["id"][:8], s["running"], s["frames"]) for s in info.get("live", [])])
