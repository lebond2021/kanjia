import os
"""Install the account passToken so kanjia owns its own OAuth chain."""
import json
import sys
import time
import urllib.error
import urllib.request

KANJIA = "http://127.0.0.1:8600"
ADMIN_PASSWORD = os.environ.get("KANJIA_PASS", "")
ACC = "/vol3/@appdata/micam/accounts.json"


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


def main():
    acc = json.load(open(ACC, encoding="utf-8"))[0]
    pass_token, user_id = acc["passToken"], int(acc["userId"])
    print("passToken len", len(pass_token), "user", user_id, flush=True)

    st, b = api("/api/auth/login", "POST", {"username": "admin", "password": ADMIN_PASSWORD})
    if st != 200:
        print("login failed", st, b[:200].decode("utf-8", "replace"), flush=True)
        return 1
    tok = json.loads(b)["token"]

    st, b = api("/api/system/xiaomi", "POST", {"pass_token": pass_token, "user_id": user_id}, tok)
    print("mint", st, b[:200].decode("utf-8", "replace"), flush=True)
    if st != 200:
        return 1

    # The daemon restarts itself to pick the new credentials up.
    for attempt in range(40):
        time.sleep(1.5)
        st, b = api("/api/auth/login", "POST", {"username": "admin", "password": ADMIN_PASSWORD})
        if st != 200:
            continue
        tok = json.loads(b)["token"]
        st, b = api("/api/system/xiaomi", "GET", None, tok)
        if st != 200:
            continue
        status = json.loads(b)
        if status.get("has_refresh"):
            print(f"status after {attempt} polls:", json.dumps(status), flush=True)
            break
    else:
        print("never came back with a refresh token", flush=True)
        return 1

    st, b = api("/api/system/xiaomi/refresh", "POST", {}, tok)
    print("force refresh", st, b[:200].decode("utf-8", "replace"), flush=True)
    st, b = api("/api/system/xiaomi", "GET", None, tok)
    print("status", b.decode("utf-8", "replace"), flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
