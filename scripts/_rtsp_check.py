import os
import json
import subprocess
import time
import urllib.request

BASE = "http://127.0.0.1:8600"
PW = os.environ.get("KANJIA_PASS", "")


def api(path, method="GET", body=None, token=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=30) as r:
        return json.loads(r.read().decode() or "{}")


tok = api("/api/auth/login", "POST", {"username": "admin", "password": PW})["token"]
info = api("/api/system/info", token=tok)
print("live:", [(s["id"], s["running"], s["lenses"]) for s in info["live"]])

for s in info["live"]:
    for lens in s["lenses"]:
        cam, ch = lens.split("#")
        url = f"rtsp://127.0.0.1:8654/lens/{cam}/{ch}"
        out = subprocess.run(
            ["ffprobe", "-rtsp_transport", "tcp", "-v", "error", "-select_streams", "v:0",
             "-show_entries", "stream=codec_name,width,height,avg_frame_rate",
             "-of", "json", "-i", url],
            capture_output=True, text=True, timeout=30,
        )
        print(url, "rc", out.returncode, out.stdout.strip()[:200], out.stderr.strip()[:200])

# decode 3 seconds to prove the RTP stream is actually decodable
url = "rtsp://127.0.0.1:8654/lens/14e50f073c83a0d2/2"
t0 = time.time()
out = subprocess.run(
    ["ffmpeg", "-rtsp_transport", "tcp", "-v", "error", "-i", url, "-t", "3", "-f", "null", "-"],
    capture_output=True, text=True, timeout=60,
)
print("decode rc", out.returncode, "secs", round(time.time() - t0, 1), out.stderr.strip()[:300])
