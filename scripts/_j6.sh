#!/bin/bash
python3 - <<'PY'
import json, subprocess, urllib.request
tok = subprocess.run(["bash","-lc","cat /tmp/kj_token 2>/dev/null"], capture_output=True, text=True).stdout.strip()
req = urllib.request.Request("http://127.0.0.1:8600/api/system/info", headers={"Authorization": "Bearer "+tok} if tok else {})
try:
    d = json.load(urllib.request.urlopen(req, timeout=5))
except Exception as e:
    print("err", e); raise SystemExit
print("keys", list(d.keys()))
print("ai", json.dumps(d.get("ai"), ensure_ascii=False)[:600])
PY
