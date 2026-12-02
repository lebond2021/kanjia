#!/usr/bin/env python3
"""Find refresh-token material on the NAS (micam config, miloco auth_info)."""
import json
import os
import subprocess


def sh(cmd, timeout=60):
    p = subprocess.run(["bash", "-lc", cmd], capture_output=True, text=True, timeout=timeout)
    return (p.stdout + p.stderr).strip()


print("== micam config keys")
print(sh("python3 - <<'PY'\n"
         "import json\n"
         "p='/vol3/@appconf/micam/config.json'\n"
         "d=json.load(open(p))\n"
         "def walk(o,pre=''):\n"
         "    if isinstance(o,dict):\n"
         "        for k,v in o.items():\n"
         "            if isinstance(v,(dict,list)): walk(v,pre+k+'.')\n"
         "            else:\n"
         "                s=str(v)\n"
         "                if any(t in k.lower() for t in ('token','secret','refresh','expire','userid','uid','key')):\n"
         "                    print(f'{pre}{k} = {s[:24]}… len={len(s)}' if len(s)>24 else f'{pre}{k} = {s}')\n"
         "walk(d)\n"
         "PY"))

print("\n== miloco auth_info.json")
print(sh("ls -l /vol3/@appcenter/minvr/minvr/.venv/lib/python3.12/site-packages 2>/dev/null | head -3; "
         "find /vol3 /vol5 -maxdepth 6 -name 'auth_info.json' -path '*miloco*' 2>/dev/null | head -5"))

print("\n== kanjia settings (token stored?)")
print(sh("python3 - <<'PY'\n"
         "import sqlite3\n"
         "db=sqlite3.connect('/vol5/1000/kanjia/data/kanjia.db')\n"
         "for k,v in db.execute(\"select key,value from settings\"):\n"
         "    print(k, '=', (v[:16]+'… len=%d'%len(v)) if len(v)>16 else v)\n"
         "PY"))

print("\n== micam accounts/export shape (keys only)")
print(sh("curl -s -m 8 http://127.0.0.1:8900/app/micam/api/accounts | head -c 400; echo"))

print("\n== token expiry hints in micam log")
print(sh("grep -h -iE 'expire|refresh' /vol3/@appdata/micam/*.log /vol3/@appconf/micam/*.log 2>/dev/null | tail -5"))
