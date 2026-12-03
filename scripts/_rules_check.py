#!/usr/bin/env python3
"""Region rules: API round-trip against a live server.

Checks the storage/validation path and that the runtime reports the new
dropped_outside counter. It restores whatever rules it found, so it is safe to
run against a configured instance.
"""
import json
import os
import sys
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://127.0.0.1:8600")
PASS = os.environ.get("KANJIA_PASS", "")
if not PASS and os.environ.get("KANJIA_PASS_FILE"):
    PASS = open(os.environ["KANJIA_PASS_FILE"], encoding="utf-8").read().strip()

ok = 0


def call(method, path, body=None, token=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw or b"{}")
        except Exception:
            return e.code, {"raw": raw.decode("utf-8", "replace")}


def check(name, cond, detail=""):
    global ok
    if cond:
        ok += 1
        print(f"ok   {name}" + (f" - {detail}" if detail else ""))
    else:
        print(f"FAIL {name} - {detail}")
        sys.exit(1)


st, body = call("POST", "/api/auth/login", {"username": "admin", "password": PASS})
check("login", st == 200, str(st))
tok = body["token"]

st, cams = call("GET", "/api/cameras", token=tok)
lenses = []
for cam in cams.get("cameras", []):
    for lens in cam.get("lenses", []):
        lenses.append(lens["id"])
check("found lenses", len(lenses) > 0, str(len(lenses)))

lens = lenses[0]
orig = {}
for lid in lenses:
    st, d = call("GET", f"/api/lenses/{urllib.parse.quote(lid, safe='')}/rules", token=tok)
    check(f"read rules {lid}", st == 200, str(st))
    orig[lid] = d.get("rules") or []

st, d = call("GET", f"/api/lenses/{urllib.parse.quote(lens, safe='')}/rules", token=tok)
check("kinds offered", set(d.get("kinds") or []) == {"include", "line", "dwell"}, str(d.get("kinds")))

rules = [
    {"id": "i1", "kind": "include", "name": "门口", "rect": [0.3, 0.3, 0.4, 0.4]},
    {"id": "l1", "kind": "line", "name": "车道", "line": [0.1, 0.6, 0.9, 0.6], "direction": "in"},
    {"id": "d1", "kind": "dwell", "rect": [0.4, 0.4, 0.2, 0.2], "sec": 12},
]
st, d = call("PUT", f"/api/lenses/{urllib.parse.quote(lens, safe='')}/rules", {"rules": rules}, tok)
check("put rules", st == 200 and d.get("count") == 3, str(d))

st, d = call("GET", f"/api/lenses/{urllib.parse.quote(lens, safe='')}/rules", token=tok)
got = d.get("rules") or []
check("rules persisted", len(got) == 3, str(len(got)))
check("default dwell sec kept", got[2].get("sec") == 12, str(got[2].get("sec")))

st, d = call("PUT", f"/api/lenses/{urllib.parse.quote(lens, safe='')}/rules",
             {"rules": [{"id": "x", "kind": "include", "rect": [0.9, 0.9, 0.5, 0.5]}]}, tok)
check("out-of-frame rule rejected", st == 400, str(st))

st, d = call("PUT", f"/api/lenses/{urllib.parse.quote(lens, safe='')}/rules",
             {"rules": [{"id": "x", "kind": "teleport"}]}, tok)
check("unknown kind rejected", st == 400, str(st))

st, d = call("GET", "/api/ai/status", token=tok)
stats = d.get("lenses") or []
check("ai status reports dropped_outside", all("dropped_outside" in s for s in stats), str(len(stats)))

# Restore what was there before the test.
for lid, rs in orig.items():
    st, _ = call("PUT", f"/api/lenses/{urllib.parse.quote(lid, safe='')}/rules", {"rules": rs}, tok)
    check(f"restore {lid}", st == 200, str(st))

print(f"RULES OK ({ok} checks)")
