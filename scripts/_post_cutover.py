#!/usr/bin/env python3
"""Post-cutover verification (flushed output, no self-matching patterns)."""
import json
import subprocess
import sys
import time
import urllib.request


def p(*a):
    print(*a, flush=True)


def sh(cmd):
    return subprocess.run(["bash", "-lc", cmd], capture_output=True, text=True).stdout.strip()


def http(path, data=None, token=None, method=None):
    body = json.dumps(data).encode() if data is not None else None
    req = urllib.request.Request("http://127.0.0.1:8600" + path, data=body,
                                 method=method or ("POST" if body is not None else "GET"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=15) as r:
        return json.loads(r.read().decode())


p("crontab token_guard:", "present" if "token_guard" in sh("crontab -l") else "removed")
p("micam record.enabled:", json.load(open("/vol3/@appconf/micam/config.json"))["record"]["enabled"])
p("containers:", sh("docker ps --format '{{.Names}}'") or "(none)")
p("sidecars:", sh("pgrep -c -f '[m]iot_camera'") or "0")

pw = sys.argv[1] if len(sys.argv) > 1 else ""
tok = http("/api/auth/login", {"username": "admin", "password": pw})["token"]
p("login ok")
a = http("/api/system/info", token=tok)
p("counts:", a["counts"])
time.sleep(20)
b = http("/api/system/info", token=tok)
p("counts after 20s:", b["counts"], "storage:", b["storage"])
for x, y in zip(a["live"], b["live"]):
    p(f"  {x['id']} running={y['running']} frames {x['frames']}->{y['frames']} drops={y['drops']} reconnects={y['reconnects']}")
