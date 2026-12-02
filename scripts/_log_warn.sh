#!/bin/sh
# Show the most recent ERROR/WARN lines (default: last 30 minutes, 20 lines).
M="${1:-30}"
N="${2:-20}"
journalctl -u kanjia --since "-${M}min" --no-pager \
  | grep -E 'level=(ERROR|WARN)' \
  | tail -n "$N"
