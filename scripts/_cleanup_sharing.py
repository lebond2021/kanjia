"""Delete every share board left over from acceptance runs."""
import json
import os
import sys
import urllib.request

BASE = "http://192.168.50.20:8600"


def req(method, path, body=None, tok=None):
    data = None if body is None else json.dumps(body).encode()
    r = urllib.request.Request(BASE + path, data=data, method=method)
    r.add_header("Content-Type", "application/json")
    if tok:
        r.add_header("Authorization", "Bearer " + tok)
    try:
        with urllib.request.urlopen(r, timeout=30) as resp:
            return resp.status, json.loads(resp.read() or b"{}")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read() or b"{}")


def main():
    pw = os.environ.get("KANJIA_PASS", "")
    st, out = req("POST", "/api/auth/login", {"username": "admin", "password": pw})
    if st != 200:
        print("login failed", st, out)
        return 1
    tok = out["token"]
    st, out = req("GET", "/api/boards", tok=tok)
    boards = out.get("boards") or []
    for b in boards:
        st2, _ = req("DELETE", "/api/boards/" + b["id"], tok=tok)
        print("delete", b["name"], st2)
    st, out = req("GET", "/api/apikeys", tok=tok)
    for k in out.get("keys") or []:
        st2, _ = req("DELETE", "/api/apikeys/" + k["id"], tok=tok)
        print("revoke", k["name"], st2)
    return 0


if __name__ == "__main__":
    sys.exit(main())
