"""Log in many times in a row and make sure every token still works.

This is the regression for the trim-tie bug: sessions issued within the same
millisecond used to be dropped by TrimTokens, so the token that had just been
handed out came back "invalid or expired" on the very next request.
"""
import json
import os
import sys
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://127.0.0.1:8600")
PASS = os.environ.get("KANJIA_PASS", "")
if not PASS and os.environ.get("KANJIA_PASS_FILE"):
    PASS = open(os.environ["KANJIA_PASS_FILE"], encoding="utf-8").read().strip()

ok = 0


def login():
    req = urllib.request.Request(BASE + "/api/auth/login",
                                 json.dumps({"username": "admin", "password": PASS}).encode(),
                                 {"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=20) as r:
        return json.load(r)["token"]


def cameras(token):
    req = urllib.request.Request(BASE + "/api/cameras", headers={"Authorization": "Bearer " + token})
    with urllib.request.urlopen(req, timeout=20) as r:
        return r.status


def check(name, cond, detail=""):
    global ok
    if cond:
        ok += 1
        print(f"ok   {name}" + (f" - {detail}" if detail else ""))
    else:
        print(f"FAIL {name} - {detail}")
        sys.exit(1)


tokens = []
for i in range(30):
    tokens.append(login())
check("thirty logins in a row", len(tokens) == 30, f"tokens={len(tokens)}")
check("every login returns a distinct secret", len(set(tokens)) == 30, f"unique={len(set(tokens))}")

# The newest handful must still work: with 20 kept, the first ten are allowed to
# be gone, but nothing from the tail may be.
fresh = tokens[-5:]
for i, tk in enumerate(fresh):
    check(f"fresh token {i} still authenticates", cameras(tk) == 200)

stale = 0
for tk in tokens[:10]:
    try:
        cameras(tk)
    except Exception:
        stale += 1
check("the oldest ten were trimmed away", stale == 10, f"rejected={stale}")

# A token right after a burst of logins is the case that used to break.
last = login()
check("a token issued after the burst works", cameras(last) == 200)

print(f"SESSION OK ({ok} checks)")
