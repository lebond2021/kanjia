#!/usr/bin/env python3
"""Start the pre-uploaded watcher (/tmp/kj_await.py) detached."""
import subprocess
import sys
import time

pw = sys.argv[1] if len(sys.argv) > 1 else ""
subprocess.run(["pkill", "-f", "kj_await.py"], capture_output=True)
time.sleep(1)
with open("/tmp/kj_await.log", "w") as log:
    subprocess.Popen(["python3", "/tmp/kj_await.py", pw], stdout=log, stderr=subprocess.STDOUT,
                     start_new_session=True)
time.sleep(2)
try:
    print(open("/tmp/kj_await.log").read()[-300:] or "(started)")
except FileNotFoundError:
    print("(no log)")
