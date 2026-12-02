"""Restore the default 16-class AI watch list (what the plugin shipped with)."""
import json
import sys
import urllib.request

B = "http://192.168.50.20:8600"
IDS = [0, 1, 2, 3, 5, 7, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23]  # person..giraffe


def call(p, b=None, t=None, m=None):
    d = json.dumps(b).encode() if b is not None else None
    r = urllib.request.Request(B + p, data=d, method=m or ("POST" if d else "GET"))
    r.add_header("Content-Type", "application/json")
    if t:
        r.add_header("Authorization", "Bearer " + t)
    with urllib.request.urlopen(r, timeout=30) as resp:
        return json.loads(resp.read().decode() or "{}")


tok = call("/api/auth/login", {"username": "admin", "password": sys.argv[1]})["token"]
r = call("/api/settings", {"ai_classes": IDS}, tok, "PUT")
print("put:", r.get("ok"), r.get("changed"))
