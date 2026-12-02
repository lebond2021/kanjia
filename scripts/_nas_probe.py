import json
import sqlite3

db = sqlite3.connect("/vol5/1000/kanjia/data/kanjia.db")
print("person events:", db.execute("select count(*) from events where has_person=1").fetchone()[0])
rows = db.execute(
    "select id, thumb_path, detections from events where has_person=1 order by start_ms desc limit 3"
).fetchall()
for r in rows:
    print("event", r[0], r[1])
    try:
        dets = json.loads(r[2] or "[]")
        print("  dets:", [(d.get("label"), d.get("score"), d.get("box")) for d in dets])
    except Exception as e:
        print("  bad json", e)
print("face candidates:", db.execute("select count(*) from face_candidates").fetchone()[0])
