"""Acceptance check for the log collection (v0.16.0).

Run:  $env:KANJIA_PASS='...'; py -3 scripts/_logs_check.py
"""
import json
import os
import sys
import time
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600").rstrip("/")
USER = os.environ.get("KANJIA_USER", "admin")
PASS = os.environ.get("KANJIA_PASS", "")

ok = 0
fail = 0


def check(name, cond, extra=""):
    global ok, fail
    if cond:
        ok += 1
        print("PASS", name)
    else:
        fail += 1
        print("FAIL", name, extra)


def req(method, path, token=None, body=None, raw_query=None):
    url = BASE + path
    data = None
    if body is not None:
        data = json.dumps(body).encode()
    r = urllib.request.Request(url, data=data, method=method)
    if body is not None:
        r.add_header("Content-Type", "application/json")
    if token:
        r.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(r, timeout=20) as resp:
            return resp.status, json.loads(resp.read() or b"{}")
    except urllib.error.HTTPError as e:
        try:
            return e.code, json.loads(e.read() or b"{}")
        except json.JSONDecodeError:
            return e.code, {}


st, body = req("POST", "/api/auth/login", body={"username": USER, "password": PASS})
if st != 200:
    print("login failed", st, body)
    sys.exit(1)
tok = body["token"]

st, body = req("GET", "/api/version", tok)
check("version reported", bool(body.get("version")), body)

st, body = req("GET", "/api/logs", tok)
check("logs endpoint answers", st == 200, (st, body))
check("entries is a list", isinstance(body.get("entries"), list), body.get("entries"))
check("counts reported", isinstance(body.get("counts"), dict), body.get("counts"))
check("file dir configured", bool(body.get("dir")), body.get("dir"))
check("default level is warn", body.get("level") == "warn", body.get("level"))

st, body = req("GET", "/api/logs?level=info&limit=5", tok)
check("limit respected", len(body.get("entries", [])) <= 5, len(body.get("entries", [])))
st, wide = req("GET", "/api/logs?level=warn&limit=1000", tok)
st, info = req("GET", "/api/logs?level=info&limit=1000", tok)
check(
    "level=info is a superset of warn",
    len(info.get("entries", [])) >= len(wide.get("entries", [])),
    (len(info.get("entries", [])), len(wide.get("entries", []))),
)

# A 400 must show up in the ring with its query, minus the token value.
st, body = req("GET", "/api/detections?from=abc&to=2&t=super-secret-token", tok)
check("bad detections request is refused", st == 400, (st, body))

found = None
for _ in range(10):
    st, body = req("GET", "/api/logs?level=warn&q=detections&limit=20", tok)
    for e in body.get("entries", []):
        f = e.get("fields") or {}
        if f.get("path") == "/api/detections" and f.get("status") == "400":
            found = e
            break
    if found:
        break
    time.sleep(0.5)
check("failed request is in the ring", found is not None)
if found:
    q = (found.get("fields") or {}).get("query", "")
    check("query logged with parameters", "from=abc" in q and "to=2" in q, q)
    check("token value redacted", "super-secret-token" not in q, q)

# The viewer must not read it. Create one, walk the forced password change.
FIRST = "viewer-pass-1234"
SECOND = "viewer-pass-5678"
st, body = req("GET", "/api/users", tok)
for u in body.get("users", []):
    if u["username"] == "logsviewer":
        req("DELETE", "/api/users/%s" % u["id"], tok)
st, body = req("POST", "/api/users", tok, {"username": "logsviewer", "password": FIRST, "role": "viewer"})
check("viewer created", st == 201, (st, body))
st, body = req("POST", "/api/auth/login", body={"username": "logsviewer", "password": FIRST})
vt = body.get("token", "")
st, body = req("POST", "/api/auth/password", vt, {"old": FIRST, "new": SECOND})
check("viewer changed password", st == 200, (st, body))
st, body = req("POST", "/api/auth/login", body={"username": "logsviewer", "password": SECOND})
vt = body.get("token", "")
st, body = req("GET", "/api/logs", vt)
check("viewer is refused", st == 403 and body.get("code") == "read_only", (st, body))
st, lst = req("GET", "/api/users", tok)
for u in lst.get("users", []):
    if u["username"] == "logsviewer":
        st, _ = req("DELETE", "/api/users/%s" % u["id"], tok)
        check("viewer removed", st == 200, st)

mreq = urllib.request.Request(BASE + "/metrics")
mreq.add_header("Authorization", "Bearer " + tok)
with urllib.request.urlopen(mreq, timeout=20) as mresp:
    mtext = mresp.read().decode("utf-8", "replace")
check("metrics expose log counters", "kanjia_log_entries_total" in mtext, mtext[:200])

print("\n%d passed, %d failed" % (ok, fail))
sys.exit(0 if fail == 0 else 1)
