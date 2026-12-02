#!/usr/bin/env python3
"""Inspect one event and the segment that covers it (read-only)."""
import json
import os
import sqlite3
import subprocess
import sys

DB = "/vol5/1000/kanjia/data/kanjia.db"
eid = int(sys.argv[1]) if len(sys.argv) > 1 else 1199

con = sqlite3.connect(f"file:{DB}?mode=ro", uri=True)
con.row_factory = sqlite3.Row
ev = con.execute("SELECT * FROM events WHERE id = ?", (eid,)).fetchone()
if not ev:
    print(json.dumps({"error": "no such event"}))
    raise SystemExit(0)
print(json.dumps({
    "id": ev["id"], "lens": ev["lens_id"], "type": ev["type"],
    "start_ms": ev["start_ms"], "end_ms": ev["end_ms"],
    "dur_s": round((ev["end_ms"] - ev["start_ms"]) / 1000, 1),
    "clip_path": ev["clip_path"],
}, ensure_ascii=False))
seg = con.execute(
    "SELECT * FROM segments WHERE lens_id = ? AND end_ms > ? AND start_ms < ? ORDER BY start_ms LIMIT 1",
    (ev["lens_id"], ev["start_ms"], ev["end_ms"]),
).fetchone()
if not seg:
    print(json.dumps({"segment": None}))
    raise SystemExit(0)
size = os.path.getsize(seg["path"]) if os.path.exists(seg["path"]) else -1
print(json.dumps({
    "segment": seg["path"], "exists": size >= 0, "bytes": size,
    "start_ms": seg["start_ms"], "end_ms": seg["end_ms"],
    "seg_dur_s": round((seg["end_ms"] - seg["start_ms"]) / 1000, 1),
    "closed": seg["closed"],
    "offset_s": round((ev["start_ms"] - seg["start_ms"]) / 1000, 1),
    "in_seg_s": round((min(ev["end_ms"], seg["end_ms"]) - max(ev["start_ms"], seg["start_ms"])) / 1000, 1),
}, ensure_ascii=False))
if size > 0:
    out = subprocess.run(
        ["ffprobe", "-v", "error", "-show_entries", "format=duration",
         "-of", "default=nw=1:nk=1", seg["path"]],
        capture_output=True, text=True, timeout=30,
    )
    print(json.dumps({"probe_dur_s": out.stdout.strip(), "probe_err": out.stderr.strip()[:200]}))
