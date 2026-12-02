import os
import json
import time
import urllib.parse
import urllib.request

BASE = "http://192.168.50.20:8600"
PASS = os.environ.get("KANJIA_PASS", "")

req = urllib.request.Request(BASE + "/api/auth/login", data=json.dumps({"username": "admin", "password": PASS}).encode(), headers={"Content-Type": "application/json"})
tok = json.loads(urllib.request.urlopen(req, timeout=20).read())["token"]

segs = json.loads(urllib.request.urlopen(urllib.request.Request(BASE + "/api/recordings?limit=60", headers={"Authorization": "Bearer " + tok}), timeout=20).read())["segments"]
seg = max(segs, key=lambda s: s["bytes"])
print("segment", seg["id"], seg["bytes"], flush=True)

url = f'{BASE}/media/{seg["id"]}?t={urllib.parse.quote(tok)}'
for rng in ["bytes=0-10485759", "bytes=0-"]:
    r = urllib.request.Request(url)
    r.add_header("Range", rng)
    t0 = time.time()
    with urllib.request.urlopen(r, timeout=600) as resp:
        total = 0
        first = None
        while True:
            b = resp.read(1 << 20)
            if not b:
                break
            if first is None:
                first = time.time() - t0
            total += len(b)
    dt = time.time() - t0
    print(f"{rng} -> {total} bytes, first={first or 0:.2f}s total={dt:.2f}s speed={total / max(dt, 0.001) / 1e6:.2f} MB/s", flush=True)
