#!/usr/bin/env python3
"""Pre-flight before cutover: kanjia health, gaps, disk, and what else is running."""
import json
import os
import subprocess
import time


def sh(cmd, timeout=60):
    p = subprocess.run(["bash", "-lc", cmd], capture_output=True, text=True, timeout=timeout)
    return (p.stdout + p.stderr).strip()


print("== kanjiad")
print(sh("systemctl show kanjia -p ActiveState -p ExecMainStartTimestamp -p NRestarts --no-pager"))
print(sh("ps -o etime=,pcpu=,rss= -p $(pgrep -f 'kanjiad -config' | head -1)"))

print("\n== containers")
print(sh("docker ps --format '{{.Names}} {{.Status}} {{.Image}}'"))

print("\n== micam sidecars")
print(sh("pgrep -af miot_camera.py | sed 's/--token [^ ]*/--token ***/' | head -5"))
print(sh("crontab -l 2>/dev/null | grep -c token_guard || true"))

print("\n== disk")
print(sh("df -h /vol5 | tail -1"))
print(sh("du -sh '/vol5/1000/Mi camera/Frigate-playback' '/vol5/1000/Mi camera/micam' /vol5/1000/kanjia 2>/dev/null"))

print("\n== kanjia segment gaps (last 3h)")
code = r'''
import sqlite3, time
db = sqlite3.connect("/vol5/1000/kanjia/data/kanjia.db")
now = int(time.time() * 1000)
rows = db.execute(
    "select lens_id, start_ms, end_ms from segments where end_ms > ? order by lens_id, start_ms",
    (now - 3 * 3600 * 1000,),
).fetchall()
by = {}
for lens, s, e in rows:
    by.setdefault(lens, []).append((s, e))
for lens, segs in sorted(by.items()):
    gaps = [(a[1], b[0]) for a, b in zip(segs, segs[1:]) if b[0] - a[1] > 90_000]
    span = (segs[-1][1] - segs[0][0]) / 60000.0
    print(f"{lens}: segs={len(segs)} span={span:.0f}min gaps={len(gaps)}" + (f" worst={max((g[1]-g[0]) for g in gaps)/1000:.0f}s" if gaps else ""))
print("events(last 1h):", db.execute("select count(*) from events where start_ms > ?", (now - 3600_000,)).fetchone()[0])
'''
open("/tmp/_gaps.py", "w").write(code)
print(sh("python3 /tmp/_gaps.py"))

print("\n== frigate recordings")
print(sh("du -sh '/vol5/1000/Mi camera/Frigate-playback' 2>/dev/null; find '/vol5/1000/Mi camera/Frigate-playback' -name '*.mp4' -newermt '-1 hour' | wc -l"))
