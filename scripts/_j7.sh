#!/bin/bash
python3 - <<'PY'
import sqlite3, datetime, time
db = sqlite3.connect("file:/vol5/1000/kanjia/data/kanjia.db?mode=ro", uri=True)
start = int(datetime.datetime.now().replace(hour=0,minute=0,second=0,microsecond=0).timestamp()*1000)
def ts(ms):
    return datetime.datetime.fromtimestamp(ms/1000).strftime("%m-%d %H:%M") if ms else "-"
print("== today by lens/type ==")
for r in db.execute("SELECT lens_id, type, COUNT(1), MIN(start_ms), MAX(start_ms) FROM events WHERE start_ms>? GROUP BY lens_id, type ORDER BY lens_id, type", (start,)):
    print(f"{r[0]:24s} {r[1]:8s} n={r[2]:4d}  {ts(r[3])} -> {ts(r[4])}")
print("== indoor last 12 events ==")
for r in db.execute("SELECT type, score, start_ms, end_ms FROM events WHERE lens_id='4f83d53103567a43#1' ORDER BY start_ms DESC LIMIT 12"):
    print(f"{r[0]:8s} score={r[1]:.3f} {ts(r[2])} dur={(r[3]-r[2])/1000:.1f}s")
print("== segments today indoor ==")
rows = db.execute("SELECT COUNT(1), SUM(end_ms-start_ms) FROM segments WHERE lens_id='4f83d53103567a43#1' AND start_ms>?", (start,)).fetchone()
print("segments", rows[0], "covered_min", round((rows[1] or 0)/60000))
PY
