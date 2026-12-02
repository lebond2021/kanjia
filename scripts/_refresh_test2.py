import os
"""Check whether the stored refresh token survived the crash, then install if it did."""
import json
import sqlite3
import sys
import urllib.error
import urllib.parse
import urllib.request

DB = "/vol5/1000/kanjia/data/kanjia.db"
CLIENT_ID = "2882303761520431603"
REDIRECT = "https://mico.api.mijia.tech/login_redirect"
KANJIA = "http://127.0.0.1:8600"
ADMIN_PASSWORD = os.environ.get("KANJIA_PASS", "")
MILOCO_DEV = "mico.238f5e90def1552cb51846a80ae67325"


def refresh(payload):
    url = ("https://mico.api.mijia.tech/app/v2/mico/oauth/get_token?data="
           + urllib.parse.quote(json.dumps(payload)))
    req = urllib.request.Request(url)
    req.add_header("Content-Type", "application/x-www-form-urlencoded")
    req.add_header("User-Agent", "mico/docker")
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, json.loads(r.read())
    except urllib.error.HTTPError as e:
        return e.code, {"raw": e.read()[:200].decode("utf-8", "replace")}


def main():
    c = sqlite3.connect(DB)
    row = dict(c.execute("select key, value from settings where key like 'xiaomi%'").fetchall())
    rt = row.get("xiaomi.refresh_token", "")
    print("stored refresh len", len(rt), flush=True)
    if not rt:
        return 1

    st, out = refresh({"client_id": CLIENT_ID, "redirect_uri": REDIRECT, "refresh_token": rt})
    res = out.get("result") or {}
    print("refresh(no device) http", st, "code", out.get("code"),
          "access", len(res.get("access_token", "")), "refresh", len(res.get("refresh_token", "")),
          "msg", str(out.get("message"))[:100], flush=True)
    if out.get("code") != 0:
        st, out = refresh({"client_id": CLIENT_ID, "redirect_uri": REDIRECT,
                           "refresh_token": rt, "device_id": MILOCO_DEV})
        res = out.get("result") or {}
        print("refresh(miloco dev) http", st, "code", out.get("code"),
              "access", len(res.get("access_token", "")), "refresh", len(res.get("refresh_token", "")),
              "msg", str(out.get("message"))[:100], flush=True)
    if out.get("code") != 0:
        print("CHAIN DEAD -> re-mint with passToken", flush=True)
        return 2

    def api(path, method="GET", body=None, token=None):
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(KANJIA + path, data=data, method=method)
        req.add_header("Content-Type", "application/json")
        if token:
            req.add_header("Authorization", "Bearer " + token)
        try:
            with urllib.request.urlopen(req, timeout=90) as r:
                return r.status, r.read()
        except urllib.error.HTTPError as e:
            return e.code, e.read()

    st, b = api("/api/auth/login", "POST", {"username": "admin", "password": ADMIN_PASSWORD})
    tok = json.loads(b)["token"]
    st, b = api("/api/system/xiaomi", "POST", {
        "token": res["access_token"],
        "refresh_token": res["refresh_token"],
        "expires_in": res.get("expires_in", 0),
    }, tok)
    print("install", st, b[:160].decode("utf-8", "replace"), flush=True)
    st, b = api("/api/system/xiaomi", "GET", None, tok)
    print("status", st, b.decode("utf-8", "replace"), flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
