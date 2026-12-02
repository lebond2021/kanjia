import subprocess, os, glob

d = "/vol5/1000/kanjia/data/cache/hls"
for root, dirs, files in os.walk(d):
    print("DIR", root, files[:10])
print("---- journal ----")
out = subprocess.run(["journalctl", "-u", "kanjia", "-n", "200", "--no-pager"],
                     capture_output=True, text=True).stdout
for line in out.splitlines():
    low = line.lower()
    if "hls" in low or "panic" in low or "error" in low or "warn" in low:
        print(line)
