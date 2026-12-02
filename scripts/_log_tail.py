#!/usr/bin/env python3
"""Print recent kanjiad log lines mentioning xiaomi/refresh/panic."""
import subprocess

out = subprocess.run(["journalctl", "-u", "kanjia", "-n", "400", "--no-pager"],
                     capture_output=True, text=True).stdout
for line in out.splitlines():
    low = line.lower()
    if "xiaomi" in low or "refresh" in low or "panic" in low or "error" in low:
        print(line[:220])
