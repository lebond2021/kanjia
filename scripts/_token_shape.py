import json
import os
import sys

import paramiko

PASSWORD = os.environ["KANJIA_SSH_PASS"]
HOST = "192.168.50.20"

REMOTE_SCRIPT = r'''
import glob, json, os

def shape(obj, depth=0, maxdepth=3):
    pad = "  " * depth
    if isinstance(obj, dict):
        for k, v in obj.items():
            if isinstance(v, (dict, list)) and depth < maxdepth:
                print("%s%s:" % (pad, k))
                shape(v, depth + 1, maxdepth)
            else:
                if isinstance(v, str):
                    shown = v if len(v) <= 8 else "%s...(%d)" % (v[:6], len(v))
                    print("%s%s = %r" % (pad, k, shown))
                elif isinstance(v, list) and depth < maxdepth:
                    print("%s%s: [%d]" % (pad, k, len(v)))
                    shape(v, depth + 1, maxdepth)
                else:
                    print("%s%s = %r" % (pad, k, v))
    elif isinstance(obj, list):
        for i, v in enumerate(obj[:3]):
            print("%s[%d]" % (pad, i))
            shape(v, depth + 1, maxdepth)

paths = ["/vol3/@appconf/micam/config.json"]
paths += glob.glob("/vol3/@appcenter/minvr/**/auth_info.json", recursive=True)
paths += glob.glob("/vol3/@appdata/minvr/**/auth_info.json", recursive=True)
paths += glob.glob("/vol5/1000/minvr/**/auth_info.json", recursive=True)

for p in paths:
    if not os.path.exists(p):
        continue
    print("\n=== %s (%d bytes)" % (p, os.path.getsize(p)))
    try:
        with open(p) as fh:
            data = json.load(fh)
        shape(data)
    except Exception as e:
        print("  parse error:", e)
'''

client = paramiko.SSHClient()
client.set_missing_host_key_policy(paramiko.AutoAddPolicy())
client.connect(HOST, username="nick", password=PASSWORD, timeout=20)

sftp = client.open_sftp()
with sftp.open("/tmp/inspect_tokens.py", "w") as fh:
    fh.write(REMOTE_SCRIPT)
sftp.close()

cmd = "echo %r | sudo -S -p '' bash -lc %r" % (PASSWORD, "python3 /tmp/inspect_tokens.py")
_in, out, err = client.exec_command(cmd, timeout=120)
print(out.read().decode("utf-8", "replace"))
problem = err.read().decode("utf-8", "replace")
if problem.strip() and "password for" not in problem:
    print("[stderr]", problem[:800])
client.close()
