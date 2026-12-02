import os
"""Post-deploy check: service state, token status, UI marker, live stats."""
import json
import urllib.error
import urllib.request

KANJIA = "http://127.0.0.1:8600"
ADMIN_PASSWORD = os.environ.get("KANJIA_PASS", "")


def api(path, method="GET", body=None, token=None, raw=False):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(KANJIA + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            b = r.read()
            return r.status, (b if raw else b.decode("utf-8", "replace"))
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")


def main():
    st, b = api("/api/auth/login", "POST", {"username": "admin", "password": ADMIN_PASSWORD})
    tok = json.loads(b)["token"]
    print("login", st, flush=True)

    st, b = api("/api/system/xiaomi", None if False else "GET", None, tok)
    print("token", st, b, flush=True)

    st, b = api("/api/system/info", "GET", None, tok)
    info = json.loads(b)
    print("info ", st, json.dumps(info["counts"]), flush=True)
    for s in info.get("live") or []:
        print("  live", s["id"], "running=", s["running"], "frames=", s["frames"], "drops=", s["drops"], flush=True)

    st, b = api("/", "GET", None, None, raw=True)
    body = b if isinstance(b, bytes) else b.encode()
    print("page ", st, len(body), "savePassToken=", b"savePassToken" in body, "tok-pass=", b'tok-pass' in body, flush=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
