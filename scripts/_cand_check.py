"""M15 face-candidate acceptance: list, scan backfill, thumb, enroll, delete.

Usage: KANJIA_PASS=... py -3 scripts/_cand_check.py
Env: KANJIA_PASS (admin password), KANJIA_BASE (default http://192.168.50.20:8600)
"""
import json
import os
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")
TOKEN = ""
fails = []


def call(method, path, body=None, raw=False):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data:
        req.add_header("Content-Type", "application/json")
    if TOKEN:
        req.add_header("Authorization", "Bearer " + TOKEN)
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            b = r.read()
            return r.status, (b if raw else json.loads(b or b"{}"))
    except urllib.error.HTTPError as e:
        b = e.read()
        try:
            return e.code, (b if raw else json.loads(b or b"{}"))
        except Exception:
            return e.code, {"raw": b[:200].decode("utf-8", "replace")}


def check(name, ok, extra=""):
    print(("PASS " if ok else "FAIL ") + name + ((" · " + str(extra)) if extra else ""))
    if not ok:
        fails.append(name)


def login():
    global TOKEN
    st, body = call("POST", "/api/auth/login", {"username": "admin", "password": PASS})
    if st != 200:
        raise SystemExit("login failed: %s %s" % (st, body))
    TOKEN = body["token"]


def main():
    login()

    st, body = call("GET", "/api/faces/candidates?scope=unknown")
    check("list candidates", st == 200 and "candidates" in body, body.get("count"))

    st, body = call("POST", "/api/faces/candidates/scan", {"event_id": 0})
    stored = body.get("stored", 0)
    check("scan recent events", st == 200 and body.get("ok") is True,
          "stored=%s event=%s %s" % (stored, body.get("event_id"), body.get("message", "")))

    st, body = call("GET", "/api/faces/candidates?scope=all&limit=5")
    items = body.get("candidates") or []
    check("list all candidates", st == 200, "count=%s" % body.get("count"))
    if not items:
        print("note: no candidate yet, skipping pick/enroll/thumb checks")
        return

    cand = items[0]
    st, blob = call("GET", cand["thumb"], raw=True)
    check("candidate thumb", st == 200 and blob[:2] == b"\xff\xd8", "%s bytes" % len(blob))

    st, body = call("POST", "/api/persons", {"name": "候选验收"})
    person_id = body["person"]["id"]
    check("create person", st == 200, person_id)

    st, body = call("POST", "/api/persons/%d/faces" % person_id, {"candidate_id": cand["id"]})
    check("enroll from candidate", st == 200, body.get("face", {}).get("id"))

    st, body = call("GET", "/api/persons/%d/faces" % person_id)
    check("face stored on person", st == 200 and len(body.get("faces") or []) == 1)

    st, body = call("GET", "/api/faces/candidates?scope=unknown")
    still = [c for c in (body.get("candidates") or []) if c["id"] == cand["id"]]
    check("named candidate leaves unknown scope", not still)

    st, body = call("DELETE", "/api/faces/candidates/%d" % cand["id"])
    check("delete candidate", st == 200, body.get("deleted"))
    st, _ = call("DELETE", "/api/faces/candidates/%d" % cand["id"])
    check("delete twice is 404", st == 404, st)

    st, _ = call("DELETE", "/api/persons/%d" % person_id)
    check("cleanup person", st == 200, st)

    st, body = call("POST", "/api/faces/candidates/scan", {"event_id": 999999})
    check("scan unknown event is 400", st == 400 and body.get("error") == "scan_failed", body.get("message"))


if __name__ == "__main__":
    main()
    print()
    if fails:
        print("FAILURES:", ", ".join(fails))
        raise SystemExit(1)
    print("all candidate checks passed")
