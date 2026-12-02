import os
"""Install /tmp/kj_pass_token.json into kanjia and verify the refresh chain."""
import json
import sys
import urllib.error
import urllib.request

KANJIA = "http://127.0.0.1:8600"
ADMIN_PASSWORD = os.environ.get("KANJIA_PASS", "")


def api(path, method="GET", body=None, token=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(KANJIA + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        r = urllib.request.urlopen(req, timeout=90)
        return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()


def main():
    out = json.load(open("/tmp/kj_pass_token.json"))
    res = out["result"]
    print("token: access", len(res["access_token"]), "refresh", len(res["refresh_token"]),
          "expires_in", res.get("expires_in"), flush=True)

    st, b = api("/api/auth/login", "POST", {"username": "admin", "password": ADMIN_PASSWORD})
    if st != 200:
        print("login failed", st, b[:200].decode("utf-8", "replace"), flush=True)
        return 1
    tok = json.loads(b)["token"]

    st, b = api("/api/system/xiaomi", "POST", {
        "token": res["access_token"],
        "refresh_token": res["refresh_token"],
        "expires_in": res.get("expires_in", 0),
    }, tok)
    print("install", st, b[:200].decode("utf-8", "replace"), flush=True)

    st, b = api("/api/system/xiaomi", "GET", None, tok)
    print("status", st, b.decode("utf-8", "replace"), flush=True)

    st, b = api("/api/system/xiaomi/refresh", "POST", {}, tok)
    print("refresh", st, b[:300].decode("utf-8", "replace"), flush=True)

    st, b = api("/api/system/xiaomi", "GET", None, tok)
    print("status2", st, b.decode("utf-8", "replace"), flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
