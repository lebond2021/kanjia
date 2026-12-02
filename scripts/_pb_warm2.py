"""Measure how long the playback transcode takes to produce its first fragment."""
import json
import sys
import time
import urllib.request

BASE = "http://192.168.50.20:8600"


def api(path, token=None, body=None, method=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method or ("POST" if data else "GET"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=30) as r:
        return json.loads(r.read().decode())


pw = sys.argv[1]
tok = api("/api/auth/login", body={"username": "admin", "password": pw})["token"]
cams = api("/api/cameras", tok)["cameras"]
lens = cams[0]["lenses"][0]["id"]
segs = api("/api/recordings?lens=" + urllib.parse.quote(lens) + "&limit=3", tok)["segments"]
seg = segs[0]
url = f"{BASE}/media/{seg['id']}?codec=h264&h=720&from=150&t={tok}"

for attempt in range(2):
    t0 = time.time()
    first = None
    moof = None
    total = 0
    with urllib.request.urlopen(url, timeout=60) as r:
        while total < 400_000:
            chunk = r.read(16384)
            if not chunk:
                break
            total += len(chunk)
            if first is None:
                first = time.time() - t0
            if moof is None and b"moof" in chunk:
                moof = time.time() - t0
    print(f"attempt {attempt + 1}: first_byte={first:.2f}s first_moof={moof if moof is None else round(moof, 2)}s bytes={total}")
