#!/bin/bash
python3 - <<'PY'
import sqlite3, time, datetime
db = sqlite3.connect("file:/vol5/1000/kanjia/data/kanjia.db?mode=ro", uri=True)
def ts(ms):
    return datetime.datetime.fromtimestamp(ms/1000).strftime("%H:%M:%S") if ms else "-"
for t in ("person", "vehicle", "motion"):
    row = db.execute("SELECT lens_id, score, start_ms FROM events WHERE type=? ORDER BY start_ms DESC LIMIT 1", (t,)).fetchone()
    print(t, row[0] if row else "-", round(row[1], 3) if row else "-", ts(row[2]) if row else "-")
print("today counts:", db.execute("SELECT type, COUNT(1) FROM events WHERE start_ms > ? GROUP BY type", (int(datetime.datetime.now().replace(hour=0,minute=0,second=0,microsecond=0).timestamp()*1000),)).fetchall())
PY
curl -s -m 5 http://127.0.0.1:8600/api/system/info | head -c 400; echo
