#!/usr/bin/env python3
"""Wait for /tmp/kj_own_token.json, install it into kanjia, prove a refresh works."""
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:8600"
TOKEN_FILE = "/tmp/kj_own_token.json"
RESULT = "/tmp/kj_install_result.txt"


def log(msg):
    with open(RESULT, "a") as fh:
        fh.write(f"{time.strftime('%H:%M:%S')} {msg}\n")


def call(path, data=None, token=None, method=None):
    body = json.dumps(data).encode() if data is not None else None
    req = urllib.request.Request(BASE + path, data=body,
                                 method=method or ("POST" if body is not None else "GET"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=45) as r:
            return r.status, json.loads(r.read().decode())
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read().decode()[:300]


def main():
    open(RESULT, "w").close()
    pw = sys.argv[1] if len(sys.argv) > 1 else ""
    start = time.time()
    while time.time() - start < 1800:
        if os.path.exists(TOKEN_FILE):
            try:
                tok = json.load(open(TOKEN_FILE))
            except Exception as exc:  # noqa: BLE001
                log(f"unreadable token file: {exc}")
                time.sleep(5)
                continue
            if tok.get("access_token") and tok.get("refresh_token"):
                break
        time.sleep(3)
    else:
        log("timeout waiting for token")
        return 1

    st, body = call("/api/auth/login", {"username": "admin", "password": pw})
    if st != 200:
        log(f"login failed {st} {body}")
        return 2
    session = body["token"]
    log("login ok")

    st, body = call("/api/system/xiaomi", {
        "token": tok["access_token"],
        "refresh_token": tok["refresh_token"],
        "expires_in": tok.get("expires_in", 0),
    }, token=session)
    log(f"install {st} {json.dumps(body, ensure_ascii=False)[:200]}")
    if st != 200:
        return 3

    st, body = call("/api/system/xiaomi/refresh", {}, token=session, method="POST")
    log(f"force refresh {st} {json.dumps(body, ensure_ascii=False)[:300]}")
    st, body = call("/api/system/xiaomi", token=session)
    log(f"status {st} {json.dumps(body, ensure_ascii=False)[:200]}")
    subprocess.run(["rm", "-f", TOKEN_FILE], capture_output=True)
    log("done")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
