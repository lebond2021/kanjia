"""M8 acceptance: new endpoints plus the split frontend bundle."""
import json
import sys
import urllib.error
import urllib.request

BASE = "http://192.168.50.20:8600"
USER = "admin"
PASS = sys.argv[1] if len(sys.argv) > 1 else ""


def call(path, method="GET", body=None, token=None, raw=False, rng=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data:
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    if rng:
        req.add_header("Range", rng)
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            payload = r.read()
            return r.status, (payload if raw else json.loads(payload or b"{}"))
    except urllib.error.HTTPError as e:
        payload = e.read()
        try:
            return e.code, json.loads(payload or b"{}")
        except Exception:
            return e.code, payload.decode("utf-8", "replace")


fails = 0


def check(label, cond, extra=""):
    global fails
    if cond:
        print("ok   " + label + (" " + extra if extra else ""))
    else:
        fails += 1
        print("FAIL " + label + " " + extra)


st, body = call("/api/auth/login", "POST", {"username": USER, "password": PASS})
check("login", st == 200, str(st))
tok = body.get("token", "")
if not tok:
    print("no token, abort")
    sys.exit(1)

st, page = call("/", token=None, raw=True)
html = page.decode("utf-8", "replace") if isinstance(page, bytes) else str(page)
check("index shell", st == 200 and "assets/js/main.js" in html, str(st))
version_tag = "?"
for line in html.splitlines():
    if "assets/css/app.css?v=" in line:
        version_tag = line.split("app.css?v=")[1].split('"')[0]
        break
print("     version tag =", version_tag, "bytes =", len(html))

for asset in ("assets/js/main.js", "assets/js/views/playback.js", "assets/css/app.css"):
    st, blob = call("/" + asset, raw=True)
    check("asset " + asset, st == 200 and len(blob) > 500, "%d bytes" % len(blob))

st, info = call("/api/system/info", token=tok)
check("system info", st == 200, str(st))
cams = info.get("counts", {}) if isinstance(info, dict) else {}
print("     counts =", cams)

st, cams_body = call("/api/cameras", token=tok)
check("cameras", st == 200, str(st))
lens_ids = [l["id"] for c in cams_body.get("cameras", []) for l in c.get("lenses", [])]
print("     lenses =", lens_ids)

if lens_ids:
    lid = lens_ids[0]
    st, z = call("/api/lenses/%s/zones" % urllib.parse.quote(lid, safe=""), token=tok)
    check("get zones", st == 200 and "exclude" in z, str(st))
    st, z = call("/api/lenses/%s/zones" % urllib.parse.quote(lid, safe=""), "PUT",
                 {"exclude": [[0.0, 0.0, 0.125, 0.125]]}, token=tok)
    check("put zones", st == 200, str(st))
    st, z2 = call("/api/lenses/%s/zones" % urllib.parse.quote(lid, safe=""), token=tok)
    check("zones persisted", st == 200 and len(z2.get("exclude", [])) == 1, json.dumps(z2))
    st, _ = call("/api/lenses/%s/zones" % urllib.parse.quote(lid, safe=""), "PUT",
                 {"exclude": [[0.0, 0.0, 0.5, 0.5]] * 9}, token=tok)
    check("zones reject >8", st == 400, str(st))
    # restore empty mask
    call("/api/lenses/%s/zones" % urllib.parse.quote(lid, safe=""), "PUT", {"exclude": []}, token=tok)

st, series = call("/api/stats/series?bucket=hour", token=tok)
check("series", st == 200 and isinstance(series.get("points"), list), str(st))
print("     series points =", len(series.get("points", [])))

st, body = call("/api/recordings/delete", "POST", {"ids": []}, token=tok)
check("bulk delete validates", st == 400, str(st))

st, body = call("/api/recordings?limit=1", token=tok)
segs = body.get("segments", []) if isinstance(body, dict) else []
if segs:
    sid = segs[0]["id"]
    st, blob = call("/media/%d?t=%s" % (sid, urllib.parse.quote(tok, safe="")), raw=True, rng="bytes=0-65535")
    check("media via ?t=", st in (200, 206) and blob[4:8] == b"ftyp", str(st))
else:
    print("     (no segments yet)")

st, ev = call("/api/events?limit=1", token=tok)
evs = ev.get("events", []) if isinstance(ev, dict) else []
if evs:
    eid = evs[0]["id"]
    st, blob = call("/api/events/%d/thumb?t=%s" % (eid, urllib.parse.quote(tok, safe="")), raw=True)
    check("event thumb via ?t=", st == 200 and blob[:2] == b"\xff\xd8", str(st))

print("\n%d failure(s)" % fails)
sys.exit(1 if fails else 0)
