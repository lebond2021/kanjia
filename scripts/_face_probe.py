"""POST one local image to /api/faces/test and print the raw result."""
import json
import os
import sys
import urllib.request
import uuid

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")


def login():
    data = json.dumps({"username": "admin", "password": PASS}).encode()
    req = urllib.request.Request(BASE + "/api/auth/login", data=data,
                                 headers={"Content-Type": "application/json"}, method="POST")
    with urllib.request.urlopen(req, timeout=20) as r:
        return json.loads(r.read())["token"]


def post_file(tok, path, field, name, blob):
    b = "----kj" + uuid.uuid4().hex
    body = b"".join([
        ("--" + b + "\r\n").encode(),
        (f'Content-Disposition: form-data; name="{field}"; filename="{name}"\r\n').encode(),
        b"Content-Type: image/jpeg\r\n\r\n",
        blob,
        ("\r\n--" + b + "--\r\n").encode(),
    ])
    req = urllib.request.Request(BASE + path, data=body, method="POST")
    req.add_header("Content-Type", "multipart/form-data; boundary=" + b)
    req.add_header("Authorization", "Bearer " + tok)
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw or b"{}")
        except Exception:
            return e.code, {"raw": raw[:300].decode("utf-8", "replace")}


tok = login()
blob = open(sys.argv[1], "rb").read()
st, r = post_file(tok, "/api/faces/test", "file", "probe.jpg", blob)
print("status", st)
print(json.dumps(r, ensure_ascii=False, indent=2)[:2000])
