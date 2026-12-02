import os
import json
import time
import urllib.request
import urllib.parse

BASE = "http://192.168.50.20:8600"
PASS = os.environ.get("KANJIA_PASS", "")


def call(path, token=None, data=None):
    req = urllib.request.Request(BASE + path)
    if token:
        req.add_header("Authorization", "Bearer " + token)
    body = None
    if data is not None:
        body = json.dumps(data).encode()
        req.add_header("Content-Type", "application/json")
    with urllib.request.urlopen(req, body, timeout=30) as r:
        return json.loads(r.read().decode())


tok = call("/api/auth/login", data={"username": "admin", "password": PASS})["token"]
segs = call("/api/recordings?limit=40", tok)["segments"]
seg = next(s for s in segs if s["codec"] != "h264")
print("segment", seg["id"], seg["codec"], f'{seg["width"]}x{seg["height"]}', seg["bytes"])

for q in ["", "&codec=h264&h=720"]:
    t0 = time.time()
    req = urllib.request.Request(f'{BASE}/media/{seg["id"]}?t={urllib.parse.quote(tok)}{q}')
    with urllib.request.urlopen(req, timeout=600) as r:
        first = r.read(16)
        total = len(first)
        while True:
            b = r.read(1 << 20)
            if not b:
                break
            total += len(b)
    print(f'query="{q or "copy"}" bytes={total} took={time.time() - t0:.1f}s head={first[:8].hex()}')

