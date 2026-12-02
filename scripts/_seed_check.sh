#!/bin/bash
journalctl -u kanjia --no-pager -n 800 > /tmp/kj2.log 2>&1
grep -E "static: seeded|person_min" /tmp/kj2.log | tail -6
echo "== recent events (ids only) =="
