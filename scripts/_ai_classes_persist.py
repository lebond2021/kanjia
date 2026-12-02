"""Persist the AI class list that is actually in use (config had it empty = "use defaults")."""
import json
import sys
import urllib.request

B = "http://192.168.50.20:8600"
COCO_EN = {
    0: "person", 1: "bicycle", 2: "car", 3: "motorcycle", 5: "bus", 7: "truck",
    14: "bird", 15: "cat", 16: "dog", 17: "horse", 18: "sheep", 19: "cow",
    20: "elephant", 21: "bear", 22: "zebra", 23: "giraffe", 24: "backpack",
    26: "handbag", 28: "suitcase", 39: "bottle", 41: "cup", 56: "chair",
    57: "sofa", 58: "potted plant", 67: "cell phone",
}
BY_NAME = {v: k for k, v in COCO_EN.items()}


def call(p, b=None, t=None, m=None):
    d = json.dumps(b).encode() if b is not None else None
    r = urllib.request.Request(B + p, data=d, method=m or ("POST" if d else "GET"))
    r.add_header("Content-Type", "application/json")
    if t:
        r.add_header("Authorization", "Bearer " + t)
    with urllib.request.urlopen(r, timeout=30) as resp:
        return json.loads(resp.read().decode() or "{}")


tok = call("/api/auth/login", {"username": "admin", "password": sys.argv[1]})["token"]
ai = call("/api/ai/status", t=tok)
names = ai.get("classes") or []
print("in use:", names)
ids = sorted({BY_NAME[n] for n in names if n in BY_NAME})
print("ids:", ids)
r = call("/api/settings", {"ai_classes": ids}, tok, "PUT")
print("put:", r.get("ok"), "changed:", r.get("changed"))
