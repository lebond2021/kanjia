#!/bin/sh
# Print counts of the failure classes we watch, for the last N minutes (default 30).
M="${1:-30}"
LOG="journalctl -u kanjia --since -${M}min --no-pager"
printf 'window=%smin\n' "$M"
printf 'locked_or_closed=%s\n' "$($LOG | grep -cE 'database is locked|database is closed')"
printf 'error_or_warn=%s\n' "$($LOG | grep -cE 'level=(ERROR|WARN)')"
printf 'http_5xx=%s\n' "$($LOG | grep -c 'status=5')"
printf 'restarts=%s\n' "$(systemctl show kanjia -p NRestarts --value)"
