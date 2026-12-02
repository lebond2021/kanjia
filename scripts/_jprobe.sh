#!/bin/bash
# Journal probe: what makes login return 503 (store busy) right now?
echo "== service =="
systemctl show kanjia -p NRestarts -p ActiveEnterTimestamp --no-pager
echo "== recent 5xx / store errors =="
journalctl -u kanjia --no-pager -n 4000 | grep -E 'status=(5[0-9][0-9])|busy|locked|closing' | tail -30
echo "== recent requests =="
journalctl -u kanjia --no-pager -n 4000 | grep -E 'POST /api/auth/login|PATCH /api/cameras|PATCH /api/lenses' | tail -20
