import glob
import os
import sqlite3
import time

DB = "/vol5/1000/kanjia/data/kanjia.db"
ROOT = "/vol5/1000/kanjia/data/recordings"

con = sqlite3.connect(DB)
rows = con.execute("select id, path from segments where lens_id like '%#0'").fetchall()
for _sid, path in rows:
    try:
        os.remove(path)
    except OSError as exc:
        print("rm", path, exc)
con.execute("delete from segments where lens_id like '%#0'")
con.commit()
print("removed orphan rows:", len(rows))

indexed = {r[0] for r in con.execute("select path from segments")}
gone = 0
for path in glob.glob(ROOT + "/*/*/*/*.mp4"):
    if path in indexed:
        continue
    if time.time() - os.path.getmtime(path) < 120:
        continue
    try:
        os.remove(path)
        gone += 1
    except OSError as exc:
        print("rm", path, exc)
print("removed orphan files:", gone)
print("segments by lens:", con.execute("select lens_id, count(*), sum(bytes) from segments group by lens_id").fetchall())
print("lenses:", con.execute("select id, channel from lenses").fetchall())
