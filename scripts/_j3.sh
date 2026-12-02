#!/bin/bash
ts=$(systemctl show kanjia -p ActiveEnterTimestamp --value)
echo "active since: $ts"
since=$(date -d "$ts" '+%Y-%m-%d %H:%M:%S')
echo "since: $since"
echo "== problem lines since start =="
journalctl -u kanjia --since "$since" --no-pager | grep -E "busy|locked|status=5[0-9][0-9]|level=WARN|level=ERROR" | tail -20
echo "== counts =="
journalctl -u kanjia --since "$since" --no-pager | grep -c "database is locked" || true
journalctl -u kanjia --since "$since" --no-pager | grep -c "status=5" || true
echo "== health =="
curl -s -m 5 http://127.0.0.1:8600/api/health
