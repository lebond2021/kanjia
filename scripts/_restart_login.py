#!/usr/bin/env python3
"""Restart the detached Xiaomi login poller and report the fresh login URL."""
import os
import subprocess
import time

subprocess.run(["pkill", "-f", "kj_login.py"], capture_output=True)
time.sleep(1)
for path in ("/tmp/kj_login_url.txt", "/tmp/kj_login_status.txt"):
    try:
        os.remove(path)
    except FileNotFoundError:
        pass

with open("/tmp/kj_login.log", "w") as log:
    subprocess.Popen(["python3", "/tmp/kj_login.py"], stdout=log, stderr=subprocess.STDOUT,
                     start_new_session=True)
time.sleep(6)
for path in ("/tmp/kj_login_url.txt", "/tmp/kj_login_status.txt"):
    try:
        print(path, open(path).read().strip())
    except FileNotFoundError:
        print(path, "(missing)")
