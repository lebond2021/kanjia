#!/bin/bash
journalctl -u kanjia --no-pager -n 5000 | grep -E "busy|locked|status=5[0-9][0-9]|restarting" | tail -12
echo "== unit =="
systemctl show kanjia -p ActiveEnterTimestamp -p NRestarts
