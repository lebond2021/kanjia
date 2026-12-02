import os
import json
import urllib.request

BASE = "http://192.168.50.20:8600"
PASS = os.environ.get("KANJIA_PASS", "")

req = urllib.request.Request(BASE + "/api/auth/login", data=json.dumps({"username": "admin", "password": PASS}).encode(), headers={"Content-Type": "application/json"})
tok = json.loads(urllib.request.urlopen(req, timeout=20).read())["token"]
segs = json.loads(urllib.request.urlopen(urllib.request.Request(BASE + "/api/recordings?limit=60", headers={"Authorization": "Bearer " + tok}), timeout=20).read())["segments"]
seg = max(segs, key=lambda s: s["bytes"])
open("scripts/_tok.txt", "w").write(tok)
open("scripts/_seg.txt", "w").write(str(seg["id"]))
print(seg["id"], seg["bytes"])
