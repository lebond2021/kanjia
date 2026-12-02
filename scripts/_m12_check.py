"""M12 acceptance: share boards, API keys, backup, restore validation, diagnostics.

Usage:  KANJIA_PASS=... py -3 scripts/_m12_check.py
"""
import io
import json
import os
import subprocess
import sys
import tarfile
import tempfile
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASSWORD = os.environ.get("KANJIA_PASS", "")

fails = []


def check(name, cond, detail=""):
    print(("ok   " if cond else "FAIL ") + name + (("  " + str(detail)) if detail else ""))
    if not cond:
        fails.append(name)


def call(path, body=None, token=None, method=None, timeout=120, headers=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(
        BASE + path, data=data, method=method or ("POST" if data is not None else "GET")
    )
    req.add_header("Content-Type", "application/json")
    req.add_header("Connection", "close")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            raw = r.read()
            try:
                return r.status, json.loads(raw.decode() or "{}")
            except Exception:
                return r.status, raw
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw.decode() or "{}")
        except Exception:
            return e.code, raw


def raw(path, token=None, api_key=None, timeout=120, limit=None):
    req = urllib.request.Request(BASE + path)
    req.add_header("Connection", "close")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    if api_key:
        req.add_header("X-API-Key", api_key)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read(limit) if limit else r.read(), dict(r.headers)
    except urllib.error.HTTPError as e:
        return e.code, e.read(limit) if limit else e.read(), dict(e.headers)


if not PASSWORD:
    print("set KANJIA_PASS")
    sys.exit(2)

st, login = call("/api/auth/login", {"username": "admin", "password": PASSWORD})
check("login", st == 200 and "token" in login, st)
T = login.get("token")

st, cams = call("/api/cameras", token=T)
lenses = [l["id"] for c in (cams.get("cameras") or []) for l in (c.get("lenses") or [])]
check("lenses available", st == 200 and len(lenses) >= 1, lenses)
if not lenses:
    sys.exit(1)
lens = lenses[0]

# ---- share board lifecycle -------------------------------------------------
st, created = call("/api/boards", {"name": "验收看板", "layout": "grid", "lenses": lenses[:2],
                                   "show_events": True, "expire_days": 3}, token=T)
check("board create", st == 200 and created.get("token") and created.get("url"), st)
b = created.get("board") or {}
bid, secret = b.get("id"), created.get("token")
q = urllib.parse.quote(secret, safe="")

st, page, _ = raw("/share/" + q)
check("share page", st == 200 and b"share.js" in page and b"shGrid" in page, st)

st, cfg = call("/api/share/" + q)
check("share config", st == 200 and cfg.get("name") == "验收看板" and len(cfg.get("lenses") or []) == len(lenses[:2]),
      {k: cfg.get(k) for k in ("name", "layout", "show_events")} if isinstance(cfg, dict) else cfg)
check("share config hides internals", isinstance(cfg, dict) and "token" not in cfg and "did" not in json.dumps(cfg))

st, ev = call("/api/share/" + q + "/events")
check("share events", st == 200 and isinstance(ev.get("events"), list), len(ev.get("events") or []))

st, prev, _ = raw("/api/share/" + q + "/preview?lens=" + urllib.parse.quote(lens, safe=""))
check("share preview jpeg", st == 200 and prev[:2] == b"\xff\xd8", st)

st, livebytes, _ = raw("/api/share/" + q + "/live/" + urllib.parse.quote(lens, safe="") + "?height=480", limit=1 << 16)
ftyp = livebytes[4:8] if len(livebytes) > 8 else b""
check("share live fmp4", st == 200 and ftyp == b"ftyp", (st, len(livebytes), ftyp))

st, rot = call(f"/api/boards/{bid}/rotate", {}, token=T)
new_secret = rot.get("token")
check("board rotate", st == 200 and new_secret and new_secret != secret, st)
st, _ = call("/api/share/" + q)
check("old link dead", st == 404, st)
q2 = urllib.parse.quote(new_secret, safe="")
st, _ = call("/api/share/" + q2)
check("new link works", st == 200, st)

st, _ = call(f"/api/boards/{bid}", {"enabled": False}, token=T, method="PATCH")
st2, _ = call("/api/share/" + q2)
check("disable board blocks link", st == 200 and st2 == 404, (st, st2))
call(f"/api/boards/{bid}", {"enabled": True}, token=T, method="PATCH")

st, _ = call(f"/api/boards/{bid}", token=T, method="DELETE")
st2, _ = call("/api/share/" + q2)
check("delete board blocks link", st == 200 and st2 == 404, (st, st2))

# ---- API keys --------------------------------------------------------------
st, made = call("/api/apikeys", {"name": "验收只读", "scopes": ["read"]}, token=T)
key = made.get("token")
check("apikey create", st == 200 and key and key.startswith("kj_"), st)

st, ev2, _ = raw("/api/events?limit=1", api_key=key)
check("apikey can read", st == 200 and isinstance(ev2, bytes) and ev2[:1] == b"{", st)

st, denied = call("/api/boards", {"name": "x", "layout": "grid", "lenses": [lens]}, token=key)
check("apikey read cannot write", st == 403 and denied.get("code") == "read_only", (st, denied))

st, keys = call("/api/apikeys", token=T)
kid = next((k["id"] for k in (keys.get("keys") or []) if k.get("name") == "验收只读"), None)
st, _ = call(f"/api/apikeys/{kid}", token=T, method="DELETE")
st2, _, _ = raw("/api/events?limit=1", api_key=key)
check("apikey revoked", st == 200 and st2 == 401, (st, st2))

# ---- backup ----------------------------------------------------------------
st, blob, hdrs = raw("/api/backup", token=T, timeout=180)
check("backup is gzip", st == 200 and blob[:2] == b"\x1f\x8b", (st, len(blob)))
disp = hdrs.get("Content-Disposition", "")
check("backup filename", "kanjia-backup-" in disp and disp.endswith('.tar.gz"'), disp)
names = []
if blob[:2] == b"\x1f\x8b":
    with tarfile.open(fileobj=io.BytesIO(blob), mode="r:gz") as tf:
        names = tf.getnames()
        man = json.loads(tf.extractfile("manifest.json").read().decode())
check("backup content", {"manifest.json", "config.yaml", "kanjia.db"} <= set(names), names)
check("backup manifest", man.get("app") == "kanjia" and man.get("db_bytes", 0) > 0,
      {k: man.get(k) for k in ("app", "version", "db_bytes")})

# ---- restore rejects junk --------------------------------------------------
bad = tempfile.NamedTemporaryFile(delete=False, suffix=".tgz")
bad.write(b"not a tarball at all")
bad.close()
try:
    out = subprocess.run(
        ["curl.exe", "-s", "-m", "60", "-o", os.devnull, "-w", "%{http_code}",
         "-X", "POST", BASE + "/api/backup/restore",
         "-H", "Authorization: Bearer " + T, "-F", "file=@" + bad.name],
        capture_output=True, text=True,
    )
    check("restore rejects junk", out.stdout.strip() == "400", out.stdout.strip())
finally:
    os.unlink(bad.name)

# ---- diagnostics -----------------------------------------------------------
st, diag, _ = raw("/api/diagnostics", token=T, timeout=180)
check("diagnostics is gzip", st == 200 and diag[:2] == b"\x1f\x8b", (st, len(diag)))
dn = []
if diag[:2] == b"\x1f\x8b":
    with tarfile.open(fileobj=io.BytesIO(diag), mode="r:gz") as tf:
        dn = tf.getnames()
        red = tf.extractfile("config.redacted.yaml").read().decode()
        info = json.loads(tf.extractfile("info.json").read().decode())
check("diagnostics content",
      {"info.json", "settings.json", "probes.json", "audit.json", "config.redacted.yaml"} <= set(dn), dn)
check("diagnostics redacts secrets", "***" in red, red[:80])
check("diagnostics info", info.get("version") is not None and info.get("counts") is not None,
      {k: info.get(k) for k in ("version", "uptime_sec")})

print()
print("all checks passed" if not fails else f"{len(fails)} failure(s): {fails}")
sys.exit(0 if not fails else 1)
