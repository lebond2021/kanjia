#!/bin/bash
ts=$(systemctl show kanjia -p ActiveEnterTimestamp --value)
echo "active since: $ts"
since=$(date -d "$ts" '+%Y-%m-%d %H:%M:%S')
echo "== counts since start =="
echo -n "locked: "; journalctl -u kanjia --since "$since" --no-pager | grep -c "database is locked" || true
echo -n "closed: "; journalctl -u kanjia --since "$since" --no-pager | grep -c "database is closed" || true
echo -n "http5xx: "; journalctl -u kanjia --since "$since" --no-pager | grep -c "status=5[0-9][0-9]" || true
echo -n "warn: "; journalctl -u kanjia --since "$since" --no-pager | grep -c "level=WARN" || true
echo -n "error: "; journalctl -u kanjia --since "$since" --no-pager | grep -c "level=ERROR" || true
echo "== tail =="
journalctl -u kanjia --since "$since" --no-pager | grep -E "level=(WARN|ERROR)" | tail -6
echo "== motion events last hour =="
python3 - <<'PY'
import sqlite3, time
db = sqlite3.connect("file:/vol5/1000/kanjia/data/kanjia.db?mode=ro", uri=True)
now = int(time.time() * 1000)
for t in ("motion", "person", "vehicle"):
    n = db.execute("SELECT COUNT(1) FROM events WHERE type=? AND start_ms > ?", (t, now - 3600_000)).fetchone()[0]
    print(t, n)
print("last motion", db.execute("SELECT lens_id, score, start_ms FROM events WHERE type='motion' ORDER BY start_ms DESC LIMIT 1").fetchone())
PY
