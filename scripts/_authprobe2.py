import os
import json, urllib.request
B="http://127.0.0.1:8600"
def post(p, obj):
    r=urllib.request.Request(B+p, data=json.dumps(obj).encode(), headers={"Content-Type":"application/json"})
    return json.loads(urllib.request.urlopen(r, timeout=10).read())
def get(p, tok):
    r=urllib.request.Request(B+p, headers={"Authorization":"Bearer "+tok})
    return json.loads(urllib.request.urlopen(r, timeout=10).read())
d=post("/api/auth/login", {"username":"admin","password": os.environ.get("KANJIA_PASS", "")})
t=d["token"]
print("login ok", t[:8], d.get("must_change_password"))
print("status", get("/api/auth/status", t))
print("status again", get("/api/auth/status", t))

