#!/usr/bin/env python3
"""Compare files on disk with rows in the database (read-only)."""
import os
import sqlite3

ROOT = "/vol5/1000/kanjia/data"
DB = os.path.join(ROOT, "kanjia.db")
c = sqlite3.connect("file:%s?mode=ro" % DB, uri=True)

disk = []
for dirpath, _, files in os.walk(os.path.join(ROOT, "recordings")):
    for f in files:
        if f.endswith(".mp4"):
            disk.append(os.path.join(dirpath, f))
rows = {r[0] for r in c.execute("select path from segments")}
missing = [p for p in disk if p not in rows]
gone = [p for p in rows if not os.path.exists(p)]
print("segments on disk", len(disk), "rows", len(rows))
print("unindexed files", len(missing))
for p in missing[:5]:
    print("  +", p, os.path.getsize(p))
print("rows without file", len(gone))
for p in gone[:5]:
    print("  -", p)

clips = []
for dirpath, _, files in os.walk(os.path.join(ROOT, "clips")):
    for f in files:
        clips.append(os.path.join(dirpath, f))
with_clip = c.execute("select count(*) from events where clip_path<>''").fetchone()[0]
no_clip = c.execute("select count(*) from events where clip_path='' or clip_path is null").fetchone()[0]
print("clips on disk", len(clips), "events with clip", with_clip, "without", no_clip)
by_type = list(c.execute("select type, count(*) from events where (clip_path='' or clip_path is null) group by type order by 2 desc"))
print("no-clip by type", by_type)
print("thumbs", sum(len(f) for _, _, f in os.walk(os.path.join(ROOT, "thumbs"))))
print("faces dir", sum(len(f) for _, _, f in os.walk(os.path.join(ROOT, "faces"))))
