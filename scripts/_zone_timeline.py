#!/usr/bin/env python3
"""Zone save timeline versus events."""
import datetime
import sqlite3

DB = "file:/vol5/1000/kanjia/data/kanjia.db?mode=ro"


def ts(ms):
    return datetime.datetime.fromtimestamp(ms / 1000).strftime("%m-%d %H:%M:%S") if ms else "-"


def main():
    db = sqlite3.connect(DB, uri=True)
    print("--- zone saves ---")
    rows = db.execute(
        "select ts_ms, actor, action, detail from audit where action = ? order by ts_ms desc limit 10",
        ("lens.zones",),
    ).fetchall()
    for r in rows:
        print("  ", ts(r[0]), r[1], r[2], str(r[3])[:40])
    if not rows:
        print("   none")

    print("--- all AI events after the newest zone save ---")
    newest = rows[0][0] if rows else 0
    for eid, lens, start, kind, score in db.execute(
        "select id, lens_id, start_ms, type, score from events where start_ms >= ? "
        "and type in ('person','vehicle','pet','object') order by start_ms",
        (newest,),
    ):
        print("  ", eid, ts(start), lens, kind, round(score or 0, 2))


if __name__ == "__main__":
    main()
