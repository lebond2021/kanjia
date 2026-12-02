#!/usr/bin/env python3
"""Prove a detect toggle is applied without restarting the daemon.

Records the main PID, flips detection off on the chosen lens, waits, checks that
the motion frame counter disappeared while the PID stayed the same, then flips
it back and checks the counter resumes. Also reports any SIGSEGV in the journal.
"""
import json
import os
import subprocess
import sys
import time
import urllib.parse
import urllib.request

BASE = os.environ.get("KANJIA_URL", "http://192.168.50.20:8600").rstrip("/")
PASS = os.environ.get("KANJIA_PASS", "")
LENS = os.environ.get("KANJIA_LENS", "4f83d53103567a43#1")
PW = os.environ.get("KANJIA_SSH_PASS", "")


def rq(path, body=None, token="", method=None):
    req = urllib.request.Request(
        BASE + path,
        data=json.dumps(body).encode() if body is not None else None,
        method=method or ("POST" if body is not None else "GET"),
    )
    if body is not None:
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=30) as r:
        raw = r.read()
    return json.loads(raw or b"{}")


def ssh(cmd):
    out = subprocess.run(
        ["py", "-3", "scripts/nas.py", "--password", PW, "--", cmd],
        capture_output=True, text=True, encoding="utf-8", errors="replace",
    )
    return (out.stdout or "").strip()


def main_pid():
    return ssh("systemctl show -p MainPID --value kanjia").splitlines()[0].strip()


def frames(token):
    info = rq("/api/system/info", token=token)
    for m in info.get("motion") or []:
        if m["lens"] == LENS:
            return m["frames"]
    return None


def patch(flag, token):
    q = urllib.parse.quote(LENS, safe="")
    return rq("/api/lenses/" + q, {"detect": flag}, token=token, method="PATCH")


def main():
    token = rq("/api/auth/login", {"username": "admin", "password": PASS})["token"]
    pid0 = main_pid()
    f0 = frames(token)
    print("start: pid=%s frames=%s detect=%s" % (pid0, f0, rq("/api/cameras", token=token)["cameras"][0]["lenses"][0]["detect"]))
    if f0 is None:
        print("lens is not decoding now; enable detection first")
        sys.exit(2)

    patch(False, token)
    time.sleep(6)
    f1 = frames(token)
    pid1 = main_pid()
    print("after detect=false: pid=%s frames=%s" % (pid1, f1))

    patch(True, token)
    time.sleep(10)
    f2 = frames(token)
    pid2 = main_pid()
    print("after detect=true:  pid=%s frames=%s" % (pid2, f2))

    segv = ssh("journalctl -u kanjia --since '-3 min' --no-pager | grep -c SIGSEGV || true")
    print("SIGSEGV lines in the last 3 min:", segv.splitlines()[-1] if segv else "?")

    ok = True
    if pid0 != pid1 or pid1 != pid2:
        print("FAIL daemon restarted during a detect toggle")
        ok = False
    if f1 is not None:
        print("FAIL frames kept counting after detect=false")
        ok = False
    if f2 is None:
        print("FAIL frames did not resume after detect=true")
        ok = False
    if segv and segv.splitlines()[-1].strip() not in ("0", ""):
        print("FAIL journal has SIGSEGV")
        ok = False
    print("ok" if ok else "problems found")
    sys.exit(0 if ok else 1)


if __name__ == "__main__":
    main()
