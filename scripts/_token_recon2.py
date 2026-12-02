#!/usr/bin/env python3
"""Inspect miloco auth_info.json + micam token store (masked)."""
import json
import os
import subprocess


def sh(cmd, timeout=60):
    p = subprocess.run(["bash", "-lc", cmd], capture_output=True, text=True, timeout=timeout)
    return (p.stdout + p.stderr).strip()


print("== auth_info.json keys")
print(sh("python3 - <<'PY'\n"
         "import json,time\n"
         "p='/vol3/@appconf/minvr/miloco/auth_info.json'\n"
         "d=json.load(open(p))\n"
         "for k,v in d.items():\n"
         "    if isinstance(v,(dict,list)):\n"
         "        print(k,'= <',type(v).__name__,len(v),'>', json.dumps(v)[:120])\n"
         "    else:\n"
         "        s=str(v)\n"
         "        print(k,'=', (s[:20]+'…') if len(s)>20 else s, 'len',len(s))\n"
         "for k in ('expires_at','expire_at','expires_in','expiresAt','expiry'):\n"
         "    if k in d:\n"
         "        print('EXPIRY',k,d[k], 'now', int(time.time()))\n"
         "PY"))

print("\n== micam data dir")
print(sh("ls -la /vol3/@appdata/micam | head -20"))
print(sh("find /vol3/@appdata/micam /vol3/@appconf/micam -maxdepth 2 -name '*token*' -o -maxdepth 2 -name '*account*' 2>/dev/null | head -10"))

print("\n== micam accounts api")
print(sh("curl -s -m 8 http://127.0.0.1:8900/app/micam/api/accounts/export | head -c 300; echo; "
         "curl -s -m 8 http://127.0.0.1:8900/app/micam/api/dev/state 2>/dev/null | head -c 200"))

print("\n== kanjia token length / prefix")
print(sh("python3 - <<'PY'\n"
         "import sqlite3\n"
         "db=sqlite3.connect('/vol5/1000/kanjia/data/kanjia.db')\n"
         "v=db.execute(\"select value from settings where key='xiaomi.token'\").fetchone()[0]\n"
         "print('len',len(v),'prefix',v[:12])\n"
         "PY"))
