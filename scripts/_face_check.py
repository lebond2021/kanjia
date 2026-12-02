"""M13 face acceptance: status, enable, detect, enroll, match, thumb, cleanup.

Usage: py -3 scripts/_face_check.py [image.jpg]
Env: KANJIA_PASS (admin password), KANJIA_BASE (default http://192.168.50.20:8600)
"""
import json
import os
import sys
import time
import urllib.error
import urllib.request
import uuid

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")
IMG = sys.argv[1] if len(sys.argv) > 1 else os.path.join(os.path.dirname(__file__), "..", "runs", "lena.jpg")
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
        with urllib.request.urlopen(req, timeout=30) as r:
            b = r.read()
            return r.status, (b if raw else json.loads(b or b"{}"))
    except urllib.error.HTTPError as e:
        b = e.read()
        try:
            return e.code, (b if raw else json.loads(b or b"{}"))
        except Exception:
            return e.code, (b if raw else {"raw": b[:200].decode("utf-8", "replace")})


def post_file(path, blob, name="face.jpg"):
    b = "----kj" + uuid.uuid4().hex
    body = b"".join([
        ("--" + b + "\r\n").encode(),
        (f'Content-Disposition: form-data; name="file"; filename="{name}"\r\n').encode(),
        b"Content-Type: image/jpeg\r\n\r\n", blob,
        ("\r\n--" + b + "--\r\n").encode(),
    ])
    req = urllib.request.Request(BASE + path, data=body, method="POST")
    req.add_header("Content-Type", "multipart/form-data; boundary=" + b)
    if TOKEN:
        req.add_header("Authorization", "Bearer " + TOKEN)
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw or b"{}")
        except Exception:
            return e.code, {"raw": raw[:300].decode("utf-8", "replace")}


def check(name, cond, extra=""):
    print(("PASS " if cond else "FAIL ") + name + ((" " + str(extra)) if extra else ""))
    if not cond:
        fails.append(name)


def login():
    global TOKEN
    st, r = call("POST", "/api/auth/login", {"username": "admin", "password": PASS})
    TOKEN = r.get("token", "")
    return st


def wait_health(timeout=45):
    end = time.time() + timeout
    while time.time() < end:
        time.sleep(1.0)
        try:
            with urllib.request.urlopen(BASE + "/api/health", timeout=3) as h:
                if h.status == 200:
                    return True
        except Exception:
            continue
    return False


check("login", login() == 200)
st, s0 = call("GET", "/api/faces/status")
check("status", st == 200, s0)

if not s0.get("enabled"):
    st, _ = call("PUT", "/api/settings", {"face_enabled": True})
    check("enable face", st == 200)
    check("service restarted", wait_health())
    time.sleep(1.0)
    check("re-login", login() == 200)

st, s1 = call("GET", "/api/faces/status")
check("ready", s1.get("ready") is True, {k: s1.get(k) for k in ("ready", "det_model", "rec_model", "error")})
check("models present", s1.get("det_model") and s1.get("rec_model"))

blob = open(IMG, "rb").read()
st, t1 = post_file("/api/faces/test", blob)
check("detect one face", st == 200 and t1.get("count", 0) >= 1,
      {"status": st, "count": t1.get("count"), "faces": [round(f["score"], 2) for f in (t1.get("faces") or [])]})

name = "验收-" + uuid.uuid4().hex[:4]
st, p = call("POST", "/api/persons", {"name": name, "note": "自动验收"})
pid = (p.get("person") or {}).get("id")
check("create person", st == 200 and pid, st)

st, en = post_file(f"/api/persons/{pid}/faces", blob)
check("enroll", st == 200, {"status": st, "msg": en.get("message")})

st, fl = call("GET", f"/api/persons/{pid}/faces")
faces = fl.get("faces") or []
check("face listed", st == 200 and len(faces) >= 1, len(faces))
if faces:
    st, img = call("GET", f"/api/persons/{pid}/faces/{faces[0]['id']}/thumb", raw=True)
    check("face thumb", st == 200 and img[:2] == b"\xff\xd8", len(img))

st, t2 = post_file("/api/faces/test", blob)
named = [f for f in (t2.get("faces") or []) if f.get("matched") and f.get("name") == name]
check("matches enrolled name", bool(named),
      [(f.get("name"), round(f.get("match", 0), 3)) for f in (t2.get("faces") or [])])

st, ev = call("GET", "/api/events?limit=20")
check("events still served", st == 200 and len(ev.get("events") or []) > 0, len(ev.get("events") or []))

st, _ = call("DELETE", f"/api/persons/{pid}")
check("cleanup", st == 200, st)
st, fin = call("GET", "/api/faces/status")
check("persons back to baseline", (fin.get("persons") or 0) == (s0.get("persons") or 0), fin.get("persons"))

print("\n" + ("all face checks passed" if not fails else f"{len(fails)} failure(s): {fails}"))
sys.exit(1 if fails else 0)
