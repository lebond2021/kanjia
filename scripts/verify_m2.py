import os
#!/usr/bin/env python3
"""End-to-end M2 check on the live NAS box.

Resets the admin account (so the script owns the password), copies the MIoT
library, pushes the token from the running micam sidecar, registers both
cameras, waits for segments and verifies that a recording is playable.
"""
from __future__ import annotations

import argparse
import json
import re
import sys
import time
import urllib.error
import urllib.request

import paramiko

API = "http://192.168.50.20:8600"
NEW_PASSWORD = os.environ.get("KANJIA_PASS", "")


def ssh(host: str, user: str, password: str) -> paramiko.SSHClient:
    c = paramiko.SSHClient()
    c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    c.connect(host, username=user, password=password, timeout=20)
    return c


def run(c: paramiko.SSHClient, cmd: str, sudo: str, timeout: int = 180) -> str:
    full = f"echo {sudo} | sudo -S bash -lc \"{cmd}\"" if sudo else cmd
    _, out, err = c.exec_command(full, timeout=timeout)
    return out.read().decode(errors="replace") + err.read().decode(errors="replace")


def api(method: str, path: str, token: str | None = None, body=None):
    data = None
    headers = {}
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(API + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            raw = r.read()
            return r.status, (json.loads(raw) if raw else {})
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, {"raw": raw.decode(errors="replace")}


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default="192.168.50.20")
    ap.add_argument("--user", default="nick")
    ap.add_argument("--password", required=True)
    ap.add_argument("--wait", type=int, default=180)
    args = ap.parse_args()

    c = ssh(args.host, args.user, args.password)

    print("== copy MIoT library")
    print(run(c, "install -D -m 0755 /vol3/@appdata/micam/lib/libmiot_camera_lite.so /vol5/1000/kanjia/lib/libmiot_camera_lite.so && ls -l /vol5/1000/kanjia/lib", args.password))

    print("== grab token from micam sidecar")
    ps = run(c, "ps -eo args | grep -m1 '[m]iot_camera.py --lib'", args.password)
    m = re.search(r"--token (\S+)", ps)
    if not m:
        print("no token found in sidecar cmdline", file=sys.stderr)
        return 1
    token = m.group(1)
    print(f"token {token[:12]}… ({len(token)} chars)")

    print("== reset admin account")
    print(run(c, "systemctl stop kanjia; python3 - <<'PY'\nimport sqlite3\ncon=sqlite3.connect('/vol5/1000/kanjia/data/kanjia.db')\ncon.execute('delete from tokens')\ncon.execute('delete from users')\ncon.commit()\nprint('users', con.execute('select count(*) from users').fetchone()[0])\nPY\nrm -f /vol5/1000/kanjia/initial-admin.txt; systemctl start kanjia; sleep 3; cat /vol5/1000/kanjia/initial-admin.txt", args.password))

    initial = run(c, "cat /vol5/1000/kanjia/initial-admin.txt 2>/dev/null", args.password).strip()
    pw = NEW_PASSWORD
    for line in initial.splitlines():
        if line.lower().startswith("password:"):
            pw = line.split(":", 1)[1].strip()
    if initial:
        print(f"bootstrap password from file ({len(pw)} chars)")
    else:
        print("!! initial-admin.txt missing, assuming password already set")

    print("== login")
    st, body = api("POST", "/api/auth/login", None, {"username": "admin", "password": pw})
    print(st, {k: v for k, v in body.items() if k != "token"})
    if st != 200:
        return 1
    tok = body["token"]

    if body.get("must_change_password"):
        st, body = api("POST", "/api/auth/password", tok, {"old": pw, "new": NEW_PASSWORD})
        print("change password:", st, body)

    print("== push xiaomi token")
    st, body = api("POST", "/api/system/xiaomi", tok, {"token": token})
    print(st, body)

    print("== register cameras")
    for cam in (
        {"name": "indoor", "model": "chuangmi.camera.039a01", "did": "1036357973", "host": "192.168.50.18", "channels": 1},
        {"name": "yard", "model": "isa.camera.hlmax", "did": "1066217603", "host": "192.168.50.14", "channels": 2},
    ):
        st, body = api("POST", "/api/cameras", tok, cam)
        print(cam["name"], st, body.get("id") or body)

    print("== wait for segments")
    deadline = time.time() + args.wait
    segs = []
    while time.time() < deadline:
        st, body = api("GET", "/api/recordings?limit=20", tok)
        segs = body.get("segments") or []
        if len(segs) >= 2:
            break
        time.sleep(10)
    print(f"segments: {len(segs)}")
    for s in segs[:6]:
        print(" ", s.get("lens_id"), s.get("path"), s.get("bytes"), s.get("codec"), s.get("width"), s.get("height"), s.get("keyframes"))

    st, info = api("GET", "/api/system/info", tok)
    print("== system info", st)
    print(json.dumps(info, ensure_ascii=False, indent=1)[:1200])

    st, tl = api("GET", "/api/timeline", tok)
    print("== timeline", st, json.dumps(tl)[:400])

    if segs:
        sid = segs[0]["id"]
        req = urllib.request.Request(API + f"/media/{sid}?t={tok}", headers={"Range": "bytes=0-31"})
        with urllib.request.urlopen(req, timeout=30) as r:
            head = r.read()
        print("== media head", head[:16], "len", len(head))

    print("== ffprobe on box")
    print(run(c, "find /vol5/1000/kanjia/data/recordings -name '*.mp4' -newermt '-10 minutes' | head -4 | xargs -r -n1 ffprobe -v error -select_streams v:0 -show_entries stream=codec_name,width,height,nb_frames -of csv=p=0", args.password))
    c.close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
