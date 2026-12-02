import os
import json
import time
import urllib.parse
import urllib.request

BASE = "http://192.168.50.20:8600"
PASS = os.environ.get("KANJIA_PASS", "")


def login():
    req = urllib.request.Request(BASE + "/api/auth/login", data=json.dumps({"username": "admin", "password": PASS}).encode(), headers={"Content-Type": "application/json"})
    return json.loads(urllib.request.urlopen(req, timeout=20).read())["token"]


tok = login()
q = urllib.parse.quote(tok)
segs = json.loads(urllib.request.urlopen(urllib.request.Request(BASE + "/api/recordings?limit=300", headers={"Authorization": "Bearer " + tok}), timeout=20).read())["segments"]
small = min(segs, key=lambda s: s["bytes"])
print("small segment", small["id"], small["bytes"], flush=True)

for label, url in [
    ("media-copy", f'{BASE}/media/{small["id"]}?t={q}'),
    ("live-hevc", f'{BASE}/api/live/4f83d53103567a43%231?t={q}'),
    ("live-h264", f'{BASE}/api/live/4f83d53103567a43%231?t={q}&codec=h264&height=720'),
]:
    t0 = time.time()
    total = 0
    try:
        with urllib.request.urlopen(url, timeout=20) as r:
            while time.time() - t0 < 6:
                b = r.read(65536)
                if not b:
                    break
                total += len(b)
            dt = time.time() - t0
    except Exception as e:
        dt = time.time() - t0
        print(label, "ERR", e, flush=True)
        continue
    print(f"{label}: {total} bytes in {dt:.1f}s = {total / dt / 1024:.0f} KB/s", flush=True)
