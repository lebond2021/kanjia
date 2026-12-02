import os
import sqlite3
import subprocess

root = "/vol5/1000/kanjia/data/clips"
files = []
for dirpath, _dirnames, filenames in os.walk(root):
    for f in filenames:
        files.append(os.path.join(dirpath, f))
print("clip files:", len(files))
for f in files[:10]:
    print("  ", f, os.path.getsize(f))

db = sqlite3.connect("/vol5/1000/kanjia/data/kanjia.db")
total = db.execute("select count(*) from events").fetchone()[0]
withclip = db.execute("select count(*) from events where clip_path is not null and clip_path <> ''").fetchone()[0]
print("events", total, "with clip", withclip)
rows = db.execute(
    "select id, lens_id, type, has_person, clip_path, thumb_path from events order by id desc limit 5"
).fetchall()
for r in rows:
    print("  ev", r[0], r[1], r[2], "person", r[3], "clip", bool(r[4]), "thumb", bool(r[5]))

print("segments", db.execute("select count(*), sum(bytes) from segments").fetchone())
print("open segments", db.execute("select count(*) from segments where closed=0").fetchone()[0])
