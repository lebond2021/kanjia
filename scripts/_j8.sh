#!/bin/bash
python3 - <<'PY'
import sqlite3, datetime, time
db = sqlite3.connect("file:/vol5/1000/kanjia/data/kanjia.db?mode=ro", uri=True)
now = datetime.datetime.now()
start = int((now - datetime.timedelta(minutes=30)).timestamp()*1000)
def ts(ms): return datetime.datetime.fromtimestamp(ms/1000).strftime("%H:%M:%S")
print("since", ts(start))
for r in db.execute("SELECT lens_id, type, COUNT(1), MIN(start_ms), MAX(start_ms) FROM events WHERE start_ms>? GROUP BY lens_id, type ORDER BY lens_id, type", (start,)):
    print(f"{r[0]:24s} {r[1]:8s} n={r[2]:3d} {ts(r[3])} -> {ts(r[4])}")
print("-- last 8 events --")
for r in db.execute("SELECT lens_id, type, score, start_ms, end_ms FROM events ORDER BY start_ms DESC LIMIT 8"):
    print(f"{r[0]:24s} {r[1]:8s} {r[2]:.3f} {ts(r[3])} dur={(r[4]-r[3])/1000:.0f}s")
PY
