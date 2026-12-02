import os
"""Start a QR login session, verify the handshake, cancel it."""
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
        with urllib.request.urlopen(req, timeout=60) as r:
            b = r.read()
            return r.status, (b if raw else b.decode("utf-8", "replace"))
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")


def main():
    st, b = api("/api/auth/login", "POST", {"username": "admin", "password": ADMIN_PASSWORD})
    tok = json.loads(b)["token"]

    st, b = api("/api/system/xiaomi/login", "POST", {}, tok)
    print("start ", st, b, flush=True)

    st, png = api("/api/system/xiaomi/login/qr", "GET", None, tok, raw=True)
    if isinstance(png, str):
        print("qr    ", st, png[:200], flush=True)
    else:
        print("qr    ", st, len(png), "magic=", png[:4].hex(), flush=True)

    st, b = api("/api/system/xiaomi/login", "GET", None, tok)
    print("poll  ", st, b, flush=True)

    st, b = api("/api/system/xiaomi/login", "DELETE", None, tok)
    print("cancel", st, b, flush=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
