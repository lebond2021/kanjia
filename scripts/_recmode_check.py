"""Live check for recording modes (continuous / motion).

Run with KANJIA_BASE and KANJIA_PASS in the environment:
    $env:KANJIA_BASE='http://192.168.50.20:8600'; $env:KANJIA_PASS='...'
    py -3 scripts/_recmode_check.py
"""
import json
import os
import time
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600").rstrip("/")
PASS = os.environ.get("KANJIA_PASS", "")

results = []


def check(name, ok, detail=""):
    results.append((name, bool(ok), detail))
    print(("PASS " if ok else "FAIL ") + name + ((" - " + str(detail)) if detail else ""))


def call(method, path, token=None, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw or b"{}")
        except ValueError:
            return e.code, {"raw": raw.decode("utf-8", "replace")}


def main():
    status, body = call("POST", "/api/auth/login", body={"username": "admin", "password": PASS})
    token = body.get("token", "")
    check("login", status == 200 and bool(token), status)
    if not token:
        return

    status, body = call("GET", "/api/cameras", token)
    lenses = []
    for cam in body.get("cameras", []):
        lenses.extend(cam.get("lenses", []))
    check("cameras listed", status == 200 and len(lenses) > 0, "%d lenses" % len(lenses))
    if not lenses:
        return
    lens = lenses[0]
    lid = lens["id"]
    path = "/api/lenses/" + urllib.parse.quote(lid, safe="")

    def recorder():
        st, info = call("GET", "/api/system/info", token)
        for row in info.get("recorders") or []:
            if row.get("lens") == lid:
                return row
        return {}

    row = recorder()
    check("recorders block exposed", bool(row), row.get("mode"))
    check("lens starts continuous", row.get("mode") == "continuous", row.get("mode"))

    st, body = call("PATCH", path, token, {"record_mode": "motion"})
    check("patch to motion", st == 200, st)
    row = recorder()
    check("recorder switched to motion", row.get("mode") == "motion", row.get("mode"))

    st, body = call("PATCH", path, token, {"record_mode": "sometimes"})
    check("bad mode refused", st == 400, st)

    # A still room must not produce segments: frames only feed the pre-roll.
    before = recorder()
    time.sleep(45)
    after = recorder()
    grew = int(after.get("idle_frames", 0)) - int(before.get("idle_frames", 0))
    segs = int(after.get("segments", 0)) - int(before.get("segments", 0))
    check("idle frames accumulate", grew > 0, "%d frames in 45s" % grew)
    check("no segment while idle", segs == 0, "%d new segments" % segs)

    st, body = call("PATCH", path, token, {"record_mode": ""})
    check("back to inherit", st == 200, st)
    row = recorder()
    check("inherits global again", row.get("mode") == "continuous", row.get("mode"))

    st, body = call("GET", "/api/cameras", token)
    back = None
    for cam in body.get("cameras", []):
        for l in cam.get("lenses", []):
            if l["id"] == lid:
                back = l.get("record_mode")
    check("store shows inherit", back == "", repr(back))

    failed = [r for r in results if not r[1]]
    print()
    print("RECMODE %s (%d checks)" % ("OK" if not failed else "FAILED", len(results)))
    raise SystemExit(1 if failed else 0)


if __name__ == "__main__":
    import urllib.parse  # noqa: F401  (used in main)
    main()
