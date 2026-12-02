import os
import time

import paramiko

HOST = "192.168.50.20"
USER = "nick"
PASS = "WZYwzy258852"

cli = paramiko.SSHClient()
cli.set_missing_host_key_policy(paramiko.AutoAddPolicy())
cli.connect(HOST, username=USER, password=PASS, timeout=15)
sf = cli.open_sftp()
path = "/vol5/1000/kanjia/data/recordings/4f83d53103567a43/1/20261130/103230.mp4"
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
