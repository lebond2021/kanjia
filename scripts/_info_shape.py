import json
import sys
import urllib.request

B = "http://192.168.50.20:8600"


def call(p, b=None, t=None, m=None):
    d = json.dumps(b).encode() if b is not None else None
    r = urllib.request.Request(B + p, data=d, method=m or ("POST" if d else "GET"))
    r.add_header("Content-Type", "application/json")
    if t:
        r.add_header("Authorization", "Bearer " + t)
    return json.loads(urllib.request.urlopen(r, timeout=20).read().decode() or "{}")


tok = call("/api/auth/login", {"username": "admin", "password": sys.argv[1]})["token"]
info = call("/api/system/info", t=tok)
print("uptime_sec:", repr(info.get("uptime_sec")))
print("live:", json.dumps(info.get("live"), ensure_ascii=False)[:800])
print("recordings:", json.dumps(info.get("recordings"), ensure_ascii=False))
print("storage:", json.dumps(info.get("storage"), ensure_ascii=False))
s = call("/api/settings", t=tok)
print("retain_days:", s.get("retain_days"), "water:", s.get("water_percent"))
print("ai_classes:", s.get("ai_classes"))
ai = call("/api/ai/status", t=tok)
print("classes:", json.dumps(ai.get("classes"), ensure_ascii=False)[:400])
print("version:", json.dumps(info.get("version"), ensure_ascii=False)[:200])
print("motion:", json.dumps(info.get("motion"), ensure_ascii=False)[:600])
