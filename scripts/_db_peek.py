import sqlite3
import time

con = sqlite3.connect("/vol5/1000/kanjia/data/kanjia.db")
print("now", int(time.time() * 1000))
for row in con.execute("select id, lens_id, start_ms, end_ms, bytes, path from segments order by id desc limit 6"):
    print("seg", row[0], row[1], row[2], row[3], row[4], row[5].split("/recordings/")[-1])
for row in con.execute("select id, lens_id, start_ms, end_ms, clip_path from events order by id desc limit 6"):
    print("evt", row)
