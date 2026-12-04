"""End-to-end check for POST /api/cameras/import.

Uses a made-up DID so nothing touches a real device, then deletes what it
created. The point it proves is the mode split: "live" must leave both
record and detect off.
"""

import json
import os
import time
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
USER = os.environ.get("KANJIA_USER", "admin")
PASS = os.environ["KANJIA_PASS"]

checks = []


def check(name, ok, extra=""):
    checks.append((name, bool(ok)))
    print(("ok   " if ok else "FAIL ") + name + (" - " + str(extra) if extra else ""))


def call(path, method="GET", body=None, token=None):
    data = None
    headers = {"Accept": "application/json"}
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=40) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        raw = e.read() or b"{}"
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, {"raw": raw[:200].decode("utf-8", "replace")}


status, d = call("/api/auth/login", "POST", {"username": USER, "password": PASS})
tok = d["token"]
check("login", status == 200, status)

status, d = call("/api/cameras", token=tok)
before = len(d.get("cameras") or [])
existing = (d.get("cameras") or [{}])[0].get("did", "")
check("camera list readable", status == 200, "cameras=%d" % before)

stamp = int(time.time())
fake = "test-import-%d" % stamp
body = {
    "items": [
        {"did": fake, "name": "import-live", "model": "test.camera.x", "mode": "live"},
        {"did": existing, "name": "already-there", "mode": "record"},
    ]
}
status, d = call("/api/cameras/import", "POST", body, tok)
check("import accepted", status == 201, status)
check("one camera added", d.get("count") == 1, d.get("count"))
check("existing did is skipped", (d.get("skipped") or []) == [existing], d.get("skipped"))

status, d = call("/api/cameras", token=tok)
cams = d.get("cameras") or []
added = [c for c in cams if c.get("did") == fake]
check("imported camera is listed", len(added) == 1, "cameras=%d" % len(cams))
cam = added[0] if added else {}
lens = (cam.get("lenses") or [{}])[0]
check("live mode records nothing", lens.get("record") is False, lens.get("record"))
check("live mode runs no detection", lens.get("detect") is False, lens.get("detect"))
check("live mode still has a stream slot", lens.get("enabled") is True, lens.get("enabled"))

status, d = call("/api/cameras/import", "POST", {"items": [{"did": "x-%d" % stamp, "mode": "sometimes"}]}, tok)
check("bad mode refused", status == 400, (status, d.get("code")))

if cam.get("id"):
    status, d = call("/api/cameras/" + cam["id"], "DELETE", token=tok)
    check("cleanup deletes it", status == 200, status)

status, d = call("/api/cameras", token=tok)
check("camera count is back", len(d.get("cameras") or []) == before, len(d.get("cameras") or []))

failed = [n for n, ok in checks if not ok]
print("\n%s" % ("all import checks passed" if not failed else "%d check(s) failed" % len(failed)))
raise SystemExit(1 if failed else 0)
