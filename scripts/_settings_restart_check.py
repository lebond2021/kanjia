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
    except Exception as e:  # noqa: BLE001 - connection reset while restarting
        return 0, f"{type(e).__name__}: {e}"


pw = sys.argv[1] if len(sys.argv) > 1 else ""
st, body = call("POST", "/api/auth/login", body={"username": "admin", "password": pw})
tok = json.loads(body)["token"]

st, body = call("PUT", "/api/settings", tok, {"webhook_url": ""})
print("PUT settings ->", st, body.strip()[:90])

# the daemon restarts ~0.8s later; wait for it to come back and for the camera
# sessions to re-handshake
for i in range(20):
    time.sleep(1.5)
    st, body = call("GET", "/api/health", timeout=5)
    if st == 200 and "ok" in body:
        print(f"health back after ~{(i + 1) * 1.5:.0f}s")
        break
else:
    print("health never came back")

st, body = call("GET", "/api/system/info", tok)
if st == 200:
    info = json.loads(body)
    print("cameras:", info["counts"]["cameras"], "lenses:", info["counts"]["lenses"])
    for s in info.get("live", []):
        print(f"  {s['id'][:8]} running={s['running']} gen={s['generation']} frames={s['frames']} drops={s['drops']}")
else:
    print("info ->", st, body[:80])
