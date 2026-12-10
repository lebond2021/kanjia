#!/usr/bin/env python3
"""Tiny NAS helper: run a shell command over SSH with sudo.

Usage:
    KANJIA_HOST=<host> KANJIA_USER=<user> python3 scripts/nas.py -- "journalctl -u kanjia -n 40"

The password comes from KANJIA_SSH_PASS (or an interactive prompt). It is never
taken from argv: arguments are visible in `ps` and in shell history, and this
script is meant to be usable on a shared workstation.
"""
from __future__ import annotations

import argparse
import getpass
import os
import sys

import _ssh as ssh


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default=os.environ.get("KANJIA_HOST", ""))
    ap.add_argument("--user", default=os.environ.get("KANJIA_USER", ""))
    ap.add_argument("--nosudo", action="store_true")
    ap.add_argument("cmd", nargs=argparse.REMAINDER)
    args = ap.parse_args()

    cmd = " ".join(args.cmd).strip()
    if cmd.startswith("--"):
        cmd = cmd[2:].strip()
    if not cmd:
        print("no command", file=sys.stderr)
        return 2
    if not args.host or not args.user:
        print("set KANJIA_HOST and KANJIA_USER (or pass --host/--user)", file=sys.stderr)
        return 2

    password = os.environ.get("KANJIA_SSH_PASS") or getpass.getpass("ssh password: ")
    c = ssh.connect(args.host, args.user, password)
    try:
        out, err = ssh.exec_sudo(c, password, cmd, sudo=not args.nosudo)
        sys.stdout.buffer.write(out)
        sys.stdout.buffer.flush()
        sys.stderr.buffer.write(err)
        sys.stderr.buffer.flush()
    finally:
        c.close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
