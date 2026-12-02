#!/usr/bin/env python3
"""Read-only audit of the live kanjia database."""
import sqlite3

DB = "/vol5/1000/kanjia/data/kanjia.db"
c = sqlite3.connect("file:%s?mode=ro" % DB, uri=True)
print("pragmas")
for p in ("journal_mode", "busy_timeout", "synchronous", "wal_autocheckpoint", "cache_size"):
    print("  ", p, c.execute("PRAGMA " + p).fetchone())
print("indexes")
for name, tbl in c.execute("select name, tbl_name from sqlite_master where type='index' order by tbl_name"):
    print("  ", tbl, name)
print("counts")
for t in ("events", "segments", "cameras", "lenses", "schedules", "face_candidates", "persons", "faces", "audit"):
    print("  ", t, c.execute("select count(*) from " + t).fetchone()[0])
print("events with clip but missing handled")
print("  unhandled", c.execute("select count(*) from events where handled=0").fetchone()[0])
print("  clip_path set", c.execute("select count(*) from events where clip_path is not null and clip_path<>''").fetchone()[0])
print("  thumb set", c.execute("select count(*) from events where thumb_path is not null and thumb_path<>''").fetchone()[0])
print("segment span")
row = c.execute("select min(start_ms), max(end_ms), count(*) from segments").fetchone()
print("  ", row)
print("orphan face candidates", c.execute("select count(*) from face_candidates").fetchone()[0])
print("query plans")
for sql in (
    "select * from events where lens_id=? and start_ms>=? and start_ms<? order by start_ms desc limit 50",
    "select * from segments where lens_id=? and start_ms<? and end_ms>? order by start_ms asc limit 500",
    "select (start_ms/300000)*300000 as b, type, count(*) from events where lens_id=? and start_ms>=? and start_ms<? group by b, type",
):
    print("  ", sql[:60])
    for r in c.execute("explain query plan " + sql, ("x", 0, 1) if sql.count("?") == 3 else ("x", 0, 1, 2)):
        print("     ", r)
