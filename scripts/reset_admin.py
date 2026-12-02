#!/usr/bin/env python3
"""Reset the kanjia admin account to a known password.

Deletes users/tokens, installs a systemd drop-in with KANJIA_INITIAL_PASSWORD,
restarts the daemon and confirms the login works.
"""
from __future__ import annotations

import argparse
import json
import shlex
import sys
import time
import urllib.error
import urllib.request

import paramiko


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--ssh-password", required=True)
    ap.add_argument("--new-password", required=True)
    ap.add_argument("--host", default="192.168.50.20")
    ap.add_argument("--base", default="http://192.168.50.20:8600")
    args = ap.parse_args()

    c = paramiko.SSHClient()
    c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    c.connect(args.host, username="nick", password=args.ssh_password, timeout=20)

    def run(cmd: str) -> str:
        full = f"echo {shlex.quote(args.ssh_password)} | sudo -S bash -lc {shlex.quote(cmd)}"
        _, out, err = c.exec_command(full, timeout=180)
        return out.read().decode(errors="replace") + err.read().decode(errors="replace")

    dropin = "/etc/systemd/system/kanjia.service.d"
    print(run("systemctl stop kanjia || true"))
    print(run("python3 -c \"import sqlite3;c=sqlite3.connect('/vol5/1000/kanjia/data/kanjia.db');c.execute('delete from tokens');c.execute('delete from users');c.commit();print('users',c.execute('select count(*) from users').fetchone()[0])\""))
    print(run(f"mkdir -p {dropin} && printf '%s\\n' '[Service]' 'Environment=KANJIA_INITIAL_PASSWORD={args.new_password}' > {dropin}/bootstrap.conf && cat {dropin}/bootstrap.conf"))
    print(run("systemctl daemon-reload; rm -f /vol5/1000/kanjia/initial-admin.txt; systemctl start kanjia; sleep 4; systemctl is-active kanjia"))
    c.close()

    for _ in range(20):
        try:
            req = urllib.request.Request(
                args.base + "/api/auth/login",
                data=json.dumps({"username": "admin", "password": args.new_password}).encode(),
                headers={"Content-Type": "application/json"},
                method="POST",
            )
            with urllib.request.urlopen(req, timeout=10) as r:
                body = json.loads(r.read())
            print("login ok, must_change =", body.get("must_change_password"))
            return 0
        except urllib.error.HTTPError as e:
            print("login", e.code, e.read()[:200])
            return 1
        except Exception as e:  # noqa: BLE001 - service may still be starting
            time.sleep(1)
    print("service did not come up")
    return 1


if __name__ == "__main__":
    sys.exit(main())
