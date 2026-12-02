#!/bin/bash
journalctl -u kanjia --since "-30 min" --no-pager > /tmp/kj.log 2>&1
echo "== counts =="
grep -c . /tmp/kj.log
grep -E "level=ERROR" /tmp/kj.log | tail -10
echo "== warnings =="
grep -E "level=WARN" /tmp/kj.log | sed 's/time=[^ ]*//' | sort | uniq -c | sort -rn | head -15
echo "== ai =="
grep -E "ai:" /tmp/kj.log | tail -10
echo "== errors-any =="
grep -Ei "panic|fatal|database is|no frames|stalled" /tmp/kj.log | tail -10
