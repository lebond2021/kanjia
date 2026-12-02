#!/usr/bin/env python3
"""Upload a python snippet to the NAS and run it as root.

    py -3 scripts/remote_py.py --ssh-password PW --file scripts/_q.py
    py -3 scripts/remote_py.py --ssh-password PW --code "print(1)"
"""
from __future__ import annotations

import argparse
import shlex
import sys

import paramiko


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--ssh-password", required=True)
    ap.add_argument("--host", default="192.168.50.20")
    ap.add_argument("--file")
    ap.add_argument("--code")
    ap.add_argument("--args", default="", help="extra arguments appended to the remote command")
    args = ap.parse_args()

    if args.file:
        with open(args.file, "r", encoding="utf-8") as fh:
            code = fh.read()
    elif args.code:
        code = args.code
    else:
        print("need --file or --code", file=sys.stderr)
        return 2

    c = paramiko.SSHClient()
    c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    c.connect(args.host, username="nick", password=args.ssh_password, timeout=20)
    sftp = c.open_sftp()
    remote = "/tmp/kj_remote.py"
    with sftp.file(remote, "w") as fh:
        fh.write(code)
    sftp.close()

    cmd = f"echo {shlex.quote(args.ssh_password)} | sudo -S python3 {remote} {args.args}".rstrip()
    _, out, err = c.exec_command(cmd, timeout=300)
    sys.stdout.buffer.write(out.read())
    e = err.read().decode(errors="replace")
    if e.strip():
        sys.stderr.write(e)
    c.close()
    return 0


if __name__ == "__main__":
    sys.exit(main())

