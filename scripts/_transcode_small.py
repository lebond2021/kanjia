import os
import json
import time
import urllib.parse
import urllib.request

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
segs = call("/api/recordings?limit=200", tok)["segments"]
seg = min(segs, key=lambda s: s["bytes"])
print("segment", seg["id"], seg["codec"], seg["bytes"], flush=True)

url = f'{BASE}/media/{seg["id"]}?t={urllib.parse.quote(tok)}&codec=h264&h=720'
t0 = time.time()
r = urllib.request.Request(url)
r.add_header("Range", "bytes=0-262143")
with urllib.request.urlopen(r, timeout=300) as resp:
    data = resp.read()
print(f"transcode first 256KB: status={resp.status} bytes={len(data)} took={time.time() - t0:.1f}s head={data[:8].hex()}", flush=True)
