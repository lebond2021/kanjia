#!/usr/bin/env python3
"""Tiny NAS helper: run a shell command over SSH with sudo.

Usage: py -3 scripts/nas.py --password <pw> -- "journalctl -u kanjia -n 40"
"""
from __future__ import annotations

import argparse
import shlex
import sys

import paramiko


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default="192.168.50.20")
    ap.add_argument("--user", default="nick")
    ap.add_argument("--password", required=True)
    ap.add_argument("--nosudo", action="store_true")
    ap.add_argument("cmd", nargs=argparse.REMAINDER)
    args = ap.parse_args()

    cmd = " ".join(args.cmd).strip()
    if cmd.startswith("--"):
        cmd = cmd[2:].strip()
    if not cmd:
        print("no command", file=sys.stderr)
        return 2

    c = paramiko.SSHClient()
    c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    c.connect(args.host, username=args.user, password=args.password, timeout=20)
    if args.nosudo:
        full = cmd
    else:
        full = f"echo {shlex.quote(args.password)} | sudo -S bash -lc {shlex.quote(cmd)}"
    _, out, err = c.exec_command(full, timeout=300)
    sys.stdout.buffer.write(out.read())
    sys.stdout.buffer.flush()
    sys.stderr.buffer.write(err.read())
    sys.stderr.buffer.flush()
    c.close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
