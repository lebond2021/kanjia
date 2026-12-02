import subprocess

url = "rtsp://127.0.0.1:8654/lens/14e50f073c83a0d2/2"
out = subprocess.run(
    ["ffprobe", "-rtsp_transport", "tcp", "-v", "error", "-select_streams", "v:0",
     "-show_entries", "packet=pts,dts,size,flags", "-of", "csv=p=0", "-read_intervals", "%+3", "-i", url],
    capture_output=True, text=True, timeout=40,
)
lines = [l for l in out.stdout.strip().splitlines() if l]
print("packets", len(lines))
for l in lines[:12]:
    print("  ", l)
print("stderr:", out.stderr.strip()[:200])
