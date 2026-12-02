import json
import sqlite3

db = sqlite3.connect("file:/vol5/1000/kanjia/data/kanjia.db?mode=ro", uri=True)
rows = db.execute(
    "select id, thumb_path, detections from events where detections like '%person%' order by id desc limit 3"
).fetchall()
for r in rows:
    print(r[0], r[1], (r[2] or "")[:200])
print("events", db.execute("select count(*) from events").fetchone()[0])
print("candidates", db.execute("select count(*) from face_candidates").fetchone()[0])
