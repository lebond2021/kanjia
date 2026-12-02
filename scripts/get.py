"""Download one file from the NAS.

Usage: py -3 scripts/get.py --password PW --remote /path --local out.bin
"""

import argparse

import paramiko

HOST = "192.168.50.20"
USER = "nick"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--password", required=True)
    ap.add_argument("--remote", required=True)
    ap.add_argument("--local", required=True)
    args = ap.parse_args()
    cli = paramiko.SSHClient()
    cli.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    cli.connect(HOST, username=USER, password=args.password, timeout=20)
    try:
        sftp = cli.open_sftp()
        sftp.get(args.remote, args.local)
        sftp.close()
        print("ok", args.local)
    finally:
        cli.close()


if __name__ == "__main__":
    main()
