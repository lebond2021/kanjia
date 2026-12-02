import json
import sqlite3
import subprocess

DB = "/vol5/1000/kanjia/data/kanjia.db"
c = sqlite3.connect(DB)
rows = c.execute("select key, value from settings where key like 'xiaomi%'").fetchall()
for k, v in rows:
    print(k, "len", len(v or ""), "head", (v or "")[:14], flush=True)

out = subprocess.run(["journalctl", "-u", "kanjia", "-n", "400", "--no-pager"],
                     capture_output=True, text=True).stdout.splitlines()
idx = [i for i, l in enumerate(out) if "fatal error" in l or "SIGSEGV" in l or "panic" in l]
for i in idx[-2:]:
    print("---- crash block ----", flush=True)
    for l in out[i:i + 16]:
        print(l, flush=True)

# last refresh-related log lines
for l in out:
    if "refresh" in l.lower() or "token" in l.lower():
        print("LOG", l, flush=True)
