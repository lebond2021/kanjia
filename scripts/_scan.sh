#!/bin/sh
set -e
ACC=/vol3/@appdata/micam/accounts.json
P=$(python3 -c 'import json,sys;print(json.load(open("/vol3/@appdata/micam/accounts.json"))[0]["passToken"])')
U=$(python3 -c 'import json,sys;print(json.load(open("/vol3/@appdata/micam/accounts.json"))[0]["userId"])')
KANJIA_PASS_TOKEN="$P" KANJIA_USER_ID="$U" /tmp/cloudprobe -scan -did "${1:-1036357973}"
