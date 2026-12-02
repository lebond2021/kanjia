"""Enroll a known face and prove the matcher names it, then clean up."""
import json
import os
import sys
import urllib.request
import uuid

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")


def call(method, path, body=None, tok=""):
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(BASE + path, data=data, method=method)
    if data:
        r.add_header("Content-Type", "application/json")
    if tok:
        r.add_header("Authorization", "Bearer " + tok)
    try:
        with urllib.request.urlopen(r, timeout=30) as resp:
            return resp.status, json.loads(resp.read() or b"{}")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw or b"{}")
        except Exception:
            return e.code, {"raw": raw[:200].decode("utf-8", "replace")}


def post_file(tok, path, blob, name="p.jpg"):
    b = "----kj" + uuid.uuid4().hex
    body = b"".join([
        ("--" + b + "\r\n").encode(),
        (f'Content-Disposition: form-data; name="file"; filename="{name}"\r\n').encode(),
        b"Content-Type: image/jpeg\r\n\r\n", blob,
        ("\r\n--" + b + "--\r\n").encode(),
    ])
    r = urllib.request.Request(BASE + path, data=body, method="POST")
    r.add_header("Content-Type", "multipart/form-data; boundary=" + b)
    r.add_header("Authorization", "Bearer " + tok)
    try:
        with urllib.request.urlopen(r, timeout=60) as resp:
            return resp.status, json.loads(resp.read() or b"{}")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw or b"{}")
        except Exception:
            return e.code, {"raw": raw[:300].decode("utf-8", "replace")}


st, r = call("POST", "/api/auth/login", {"username": "admin", "password": PASS})
tok = r.get("token", "")
print("login", st)
blob = open(sys.argv[1], "rb").read()

name = "Lena-" + uuid.uuid4().hex[:4]
st, p = call("POST", "/api/persons", {"name": name, "note": "matcher check"}, tok=tok)
pid = (p.get("person") or {}).get("id")
print("person", st, pid, name)

st, en = post_file(tok, f"/api/persons/{pid}/faces", blob, "lena.jpg")
print("enroll", st, en.get("message"), (en.get("face") or {}).get("id"))

st, t = post_file(tok, "/api/faces/test", blob, "lena.jpg")
print("test", st, json.dumps({k: t.get(k) for k in ("count", "faces")}, ensure_ascii=False)[:500])
faces = t.get("faces") or []
ok = any(f.get("matched") and f.get("name") == name for f in faces)
print("named correctly:", ok)

st, _ = call("DELETE", f"/api/persons/{pid}", tok=tok)
print("cleanup", st)
sys.exit(0 if ok else 1)
