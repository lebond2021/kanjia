#!/usr/bin/env python3
"""Inventory micam / go2rtc / mqtt state before cutover (read-only)."""
import json
import subprocess
import urllib.request


def sh(cmd):
    return subprocess.run(["bash", "-lc", cmd], capture_output=True, text=True).stdout.strip()


print("== processes ==")
print(sh("ps -eo pid,etime,args | grep -E 'micam|miot_camera' | grep -v grep | cut -c1-160"))
print("== micamd api ==")
try:
    with urllib.request.urlopen("http://127.0.0.1:8900/app/micam/api/recordings/config", timeout=5) as r:
        print(r.status, r.read().decode()[:200])
except Exception as exc:  # noqa: BLE001
    print("unreachable:", exc)
print("== containers ==")
print(sh("docker ps --format '{{.Names}} {{.Image}} {{.Status}}'"))
print("== kanjia ==")
try:
    with urllib.request.urlopen("http://127.0.0.1:8600/api/health", timeout=5) as r:
        print(r.status, r.read().decode())
except Exception as exc:  # noqa: BLE001
    print("kanjia:", exc)
print("== cfg mqtt ==")
print(sh("grep -A3 '^mqtt:' /vol5/1000/kanjia/config.yaml"))
