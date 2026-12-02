import subprocess
import time

url = "rtsp://127.0.0.1:8654/lens/14e50f073c83a0d2/2"
for secs in (3, 10):
    t0 = time.time()
    out = subprocess.run(
        ["ffmpeg", "-rtsp_transport", "tcp", "-v", "error", "-i", url, "-t", str(secs), "-f", "null", "-"],
        capture_output=True, text=True, timeout=90,
    )
    print(f"-t {secs}: rc={out.returncode} wall={time.time()-t0:.1f}s err={out.stderr.strip()[:120]!r}")
