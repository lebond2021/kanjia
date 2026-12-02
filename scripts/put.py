"""Upload a local file to the NAS and run it (root) with optional arguments.

Usage:
  py -3 scripts/put.py --password PW --src dist/aitest-linux-amd64 --dst /tmp/aitest \
      --chmod 0755 --args "-lib /vol5/1000/kanjia/lib/libonnxruntime.so"
"""

import argparse
import os
import sys

import paramiko

HOST = "192.168.50.20"
USER = "nick"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--password", required=True)
    ap.add_argument("--src", required=True)
    ap.add_argument("--dst", required=True)
    ap.add_argument("--chmod", default="0755")
    ap.add_argument("--args", default="")
    ap.add_argument("--no-run", action="store_true")
    args = ap.parse_args()

    cli = paramiko.SSHClient()
    cli.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    cli.connect(HOST, username=USER, password=args.password, timeout=20)
    try:
        sftp = cli.open_sftp()
        sftp.put(args.src, args.dst)
        sftp.close()
        cmd = "chmod %s %s" % (args.chmod, args.dst)
        if not args.no_run:
            cmd += " && " + args.dst + (" " + args.args if args.args else "")
        stdin, stdout, stderr = cli.exec_command("sudo -S bash -lc %s" % shquote(cmd), timeout=300)
        stdin.write(args.password + "\n")
        stdin.flush()
        out = stdout.read().decode("utf-8", "replace")
        err = stderr.read().decode("utf-8", "replace")
        code = stdout.channel.recv_exit_status()
        sys.stdout.write(out)
        if err.strip():
            sys.stderr.write(err)
        print("[exit %d]" % code)
    finally:
        cli.close()


def shquote(s):
    return "'" + s.replace("'", "'\\''") + "'"


if __name__ == "__main__":
    main()
