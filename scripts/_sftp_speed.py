import os
import time

import paramiko

# Credentials come from the environment. They used to be literals here, which
# put a working password into the git history of a public repository — anyone
# who clones it gets shell on the box. Keep them out of the file.
HOST = os.environ.get("KANJIA_HOST", "127.0.0.1")
USER = os.environ.get("KANJIA_USER", "root")
PASS = os.environ.get("KANJIA_SSH_PASS", "")

if not PASS:
    raise SystemExit("set KANJIA_SSH_PASS (and KANJIA_HOST / KANJIA_USER) first")

cli = paramiko.SSHClient()
cli.set_missing_host_key_policy(paramiko.AutoAddPolicy())
cli.connect(HOST, username=USER, password=PASS, timeout=15)
sf = cli.open_sftp()
path = os.environ.get(
    "KANJIA_SAMPLE",
    "/vol5/1000/kanjia/data/recordings/4f83d53103567a43/1/20261130/103230.mp4",
)
t0 = time.time()
n = 0
with sf.open(path, "rb") as f:
    while True:
        b = f.read(1 << 20)
        if not b:
            break
        n += len(b)
dt = time.time() - t0
print(f"sftp {n} bytes in {dt:.1f}s = {n / dt / 1e6:.2f} MB/s")
sf.close()
cli.close()
