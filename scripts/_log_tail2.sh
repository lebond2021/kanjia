#!/bin/bash
echo "== boot =="
journalctl -u kanjia --no-pager -n 2000 | grep -E "static: seeded|model loaded|listening" | tail -8
echo "== since restart =="
journalctl -u kanjia --since "-12 min" --no-pager | grep -Ec "" 
journalctl -u kanjia --since "-12 min" --no-pager | grep -E "level=(WARN|ERROR)" | sed 's/time=[^ ]*//' | sort | uniq -c | sort -rn | head -12
