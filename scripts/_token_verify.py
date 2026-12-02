import os
"""Verify the freshly minted chain: status, force refresh, status again."""
import json
import sys
import urllib.error
import urllib.request

KANJIA = "http://127.0.0.1:8600"
ADMIN_PASSWORD = os.environ.get("KANJIA_PASS", "")


def api(path, method="GET", body=None, token=None, timeout=90):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(KANJIA + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()
    except Exception as e:  # connection refused while the daemon restarts
        return 0, str(e).encode()


def main():
    st, b = api("/api/auth/login", "POST", {"username": "admin", "password": ADMIN_PASSWORD})
    print("login", st, flush=True)
    if st != 200:
        print(b[:200].decode("utf-8", "replace"), flush=True)
        return 1
    tok = json.loads(b)["token"]

    st, b = api("/api/system/xiaomi", "GET", None, tok)
    print("status ", st, b.decode("utf-8", "replace"), flush=True)

    st, b = api("/api/system/xiaomi/refresh", "POST", {}, tok)
    print("refresh", st, b[:200].decode("utf-8", "replace"), flush=True)

    st, b = api("/api/system/xiaomi", "GET", None, tok)
    print("after  ", st, b.decode("utf-8", "replace"), flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
