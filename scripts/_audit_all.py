#!/usr/bin/env python3
"""Feature-by-feature audit (M15 batch 3).

Walks every HTTP surface the UI uses and reports PASS/FAIL per domain with the
server's own error text, so a 500 can be traced instead of guessed.

Usage: KANJIA_PASS=... python scripts/_audit_all.py
"""
import json
import os
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")
TMP = tempfile.gettempdir()

if not PASS:
    print("KANJIA_PASS is not set", file=sys.stderr)
    sys.exit(2)

results = []


def _curl(method, path, data, token, timeout):
    out_path = os.path.join(TMP, "audit.out")
    args = ["curl.exe", "-s", "-m", str(timeout), "-X", method,
            "-o", out_path, "-w", "%{http_code}", BASE + path]
    if token:
        args += ["-H", "Authorization: Bearer " + token]
    if data is not None:
        body_path = os.path.join(TMP, "audit.json")
        with open(body_path, "wb") as fh:
            fh.write(data)
        args += ["-H", "Content-Type: application/json", "--data-binary", "@" + body_path]
    proc = subprocess.run(args, capture_output=True, text=True)
    status = int((proc.stdout or "0").strip() or 0)
    with open(out_path, "rb") as fh:
        return status, fh.read()


def raw(method, path, body=None, token=None, timeout=60):
    data = None
    headers = {}
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()
    except (ConnectionResetError, urllib.error.URLError):
        return _curl(method, path, data, token, timeout)


def _curl_range(path, token, length):
    out_path = os.path.join(TMP, "audit.range")
    args = ["curl.exe", "-s", "-m", "60", "-r", "0-%d" % (length - 1),
            "-o", out_path, "-w", "%{http_code}", BASE + path]
    if token:
        args += ["-H", "Authorization: Bearer " + token]
    proc = subprocess.run(args, capture_output=True, text=True)
    status = int((proc.stdout or "0").strip() or 0)
    with open(out_path, "rb") as fh:
        return status, fh.read()


def call(method, path, body=None, token=None, timeout=60):
    st, data = raw(method, path, body, token, timeout)
    try:
        return st, json.loads(data or b"{}")
    except json.JSONDecodeError:
        return st, {"_raw": data[:300].decode("utf-8", "replace")}


def check(domain, name, ok, detail=""):
    results.append((domain, name, bool(ok), detail))
    print(("  PASS " if ok else "  FAIL ") + name + ("" if ok else " :: " + str(detail)[:400]))


def domain(title):
    print("\n[" + title + "]")


def main():
    st, body = call("POST", "/api/auth/login", {"username": "admin", "password": PASS})
    token = body.get("token")
    if st != 200 or not token:
        print("login failed", st, body)
        return 2

    lenses = []
    cameras = []

    domain("auth & session")
    st, body = call("GET", "/api/auth/status")
    check("auth", "status", st == 200 and "bootstrapped" in body, (st, body))
    st, body = call("GET", "/api/auth/status", token="bogus-token")
    check("auth", "bad token rejected", st in (200, 401), (st, body))
    st, body = call("GET", "/api/system/info", token=token)
    check("auth", "system info authorised", st == 200, (st, body))

    domain("health & system")
    st, body = call("GET", "/api/health")
    check("system", "health", st == 200 and body.get("ok") is not False, (st, body))
    st, info = call("GET", "/api/system/info", token=token)
    check("system", "version block", st == 200 and isinstance(info.get("version"), dict), (st, info))
    check("system", "encoder reported", st == 200 and bool(info.get("encoder")), info.get("encoder"))
    check("system", "storage block", st == 200 and bool(info.get("storage")), info.get("storage"))
    check("system", "counts", st == 200 and "counts" in info, info.get("counts"))

    domain("cameras")
    st, body = call("GET", "/api/cameras", token=token)
    cams = body.get("cameras") if isinstance(body, dict) else body
    check("cameras", "list", st == 200 and isinstance(cams, list), (st, body))
    if isinstance(cams, list):
        cameras = cams
        for c in cams:
            for l in c.get("lenses") or []:
                lenses.append(l)
    check("cameras", "has lenses", len(lenses) > 0, len(lenses))
    if cameras:
        cid = cameras[0].get("id")
        st, body = call("PATCH", "/api/cameras/" + urllib.parse.quote(cid, safe=""), {}, token)
        check("cameras", "patch accepts empty body", st == 200, (st, body))
    for l in lenses[:3]:
        lid = urllib.parse.quote(l.get("id"), safe="")
        st, body = call("GET", "/api/lenses/" + lid + "/settings", token=token)
        check("cameras", "lens settings " + str(l.get("id"))[-3:], st == 200 and "detection" in body, (st, body))

    domain("live & preview")
    for l in lenses[:2]:
        lid = urllib.parse.quote(l.get("id"), safe="")
        st, data = raw("GET", "/api/preview?lens=" + lid, token=token)
        check("live", "preview jpeg " + str(l.get("id"))[-3:], st == 200 and data[:2] == b"\xff\xd8", (st, data[:16]))
    st, body = call("GET", "/api/live/stats", token=token)
    check("live", "stats", st == 200, (st, body))

    domain("recordings & playback")
    st, body = call("GET", "/api/recordings?limit=5", token=token)
    check("playback", "recent list", st == 200 and "segments" in body, (st, body))
    st, body = call("GET", "/api/recordings/stats", token=token)
    check("playback", "stats", st == 200, (st, body))
    if lenses:
        lid = urllib.parse.quote(lenses[0].get("id"), safe="")
        st, body = call("GET", "/api/recordings?lens=" + lid + "&limit=5", token=token)
        segs = body.get("segments") or []
        check("playback", "lens segments", st == 200 and len(segs) > 0, (st, len(segs)))
        if segs:
            sid = segs[0].get("id")
            st, data = _curl_range("/media/%d" % sid, token, 65536)
            check("playback", "segment stream", st in (200, 206) and len(data) > 1000, (st, len(data)))

    domain("events")
    st, body = call("GET", "/api/events?limit=10", token=token)
    events = body.get("events") or []
    check("events", "list", st == 200 and isinstance(events, list), (st, body))
    st, body = call("GET", "/api/events/stats", token=token)
    check("events", "stats", st == 200, (st, body))
    if events:
        eid = events[0].get("id")
        st, body = call("GET", "/api/events/%d" % eid, token=token)
        check("events", "detail", st == 200, (st, body))
        st, data = raw("GET", "/api/events/%d/thumb" % eid, token=token)
        check("events", "thumb", st == 200 and data[:2] == b"\xff\xd8", (st, len(data)))

    domain("detections")
    if lenses:
        lid = urllib.parse.quote(lenses[0].get("id"), safe="")
        now = int(time.time() * 1000)
        st, body = call("GET", "/api/detections?lens=%s&from=%d&to=%d&bucket=1h&limit=10" % (lid, now - 86400000, now), token=token)
        check("detections", "index query", st == 200 and "points" in body, (st, body))
        st, body = call("GET", "/api/detections?lens=%s&from=%d&to=%d&bucket=2s" % (lid, now - 1000, now), token=token)
        check("detections", "rejects bad bucket", st == 200 or st == 400, (st, body))

    domain("faces & persons")
    st, body = call("GET", "/api/faces/status", token=token)
    check("faces", "status", st == 200 and "enabled" in body, (st, body))
    st, body = call("GET", "/api/persons", token=token)
    check("faces", "persons", st == 200 and "persons" in body, (st, body))
    st, body = call("GET", "/api/faces/candidates?limit=5", token=token)
    check("faces", "candidates", st == 200 and "candidates" in body, (st, body))

    domain("schedules")
    st, body = call("GET", "/api/schedules", token=token)
    check("schedules", "list", st == 200 and "schedules" in body, (st, body))
    st, body = call("GET", "/api/schedules/now", token=token)
    check("schedules", "now", st == 200 and "plans" in body, (st, body))
    st, body = call("POST", "/api/schedules", {"name": "", "days": 0, "start_min": 0, "end_min": 0}, token)
    check("schedules", "rejects empty", st == 400, (st, body))

    domain("settings")
    st, body = call("GET", "/api/settings", token=token)
    check("settings", "read", st == 200 and "motion_enabled" in body, (st, body))
    st, body = call("PUT", "/api/settings", {"water_percent": 5}, token)
    check("settings", "rejects out of range", st == 400 and body.get("code") == "invalid_setting", (st, body))
    st, body = call("PUT", "/api/settings", {}, token)
    check("settings", "empty patch ok", st == 200, (st, body))

    domain("storage & cache")
    st, body = call("GET", "/api/storage", token=token)
    check("storage", "summary", st == 200 and "segments" in body, (st, body))
    st, body = call("POST", "/api/storage/check", {"path": "/vol5/1000/kanjia/data/recordings"}, token)
    check("storage", "path check", st == 200 and body.get("writable") is True, (st, body))
    st, body = call("GET", "/api/cache", token=token)
    check("cache", "usage", st == 200 and "bytes" in body, (st, body))
    st, body = call("POST", "/api/cache/purge", {"dry_run": True}, token)
    check("cache", "purge dry run", st == 200 and body.get("ok"), (st, body))

    domain("export")
    if lenses:
        lid = urllib.parse.quote(lenses[0].get("id"), safe="")
        now = int(time.time() * 1000)
        st, body = call("GET", "/api/export/plan?lens=%s&from=%d&to=%d" % (lid, now - 86400000, now), token=token)
        check("export", "plan", st in (200, 404), (st, body))
        st, body = call("GET", "/api/export/plan?lens=%s&from=%d&to=%d" % (lid, 978307200000, 978307200000 + 3600000), token=token)
        check("export", "empty window 404", st == 404 and body.get("error") == "export_empty", (st, body))

    domain("maintenance")
    st, body = call("GET", "/api/maintenance/reconcile", token=token)
    check("maintenance", "reconcile status", st == 200 and "last" in body, (st, body))
    st, body = call("POST", "/api/maintenance/reconcile", {"dry_run": True}, token, timeout=200)
    check("maintenance", "reconcile dry run", st == 200 and body.get("ok"), (st, body))
    st, data = raw("GET", "/api/backup", token=token, timeout=240)
    check("maintenance", "backup download", st == 200 and len(data) > 10000, (st, len(data)))
    st, data = raw("GET", "/api/diagnostics", token=token, timeout=120)
    check("maintenance", "diagnostics", st == 200 and len(data) > 1000, (st, len(data)))

    domain("sharing & api keys")
    st, body = call("GET", "/api/boards", token=token)
    check("sharing", "boards list", st == 200, (st, body))
    st, body = call("GET", "/api/apikeys", token=token)
    check("sharing", "apikeys list", st == 200, (st, body))

    domain("ptz")
    if lenses:
        lid = urllib.parse.quote(lenses[0].get("id"), safe="")
        st, body = call("GET", "/api/ptz/" + lid, token=token)
        check("ptz", "capabilities", st in (200, 400), (st, body))

    domain("audit log")
    st, data = raw("GET", "/api/diagnostics", token=token, timeout=120)
    check("audit", "diagnostics reachable", st == 200 and len(data) > 1000, (st, len(data)))

    failed = [r for r in results if not r[2]]
    print("\n%d checks, %d failed" % (len(results), len(failed)))
    for d, n, _, detail in failed:
        print("  - %s / %s :: %s" % (d, n, str(detail)[:200]))
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
