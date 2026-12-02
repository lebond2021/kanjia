#!/usr/bin/env python3
"""Exchange a pasted OAuth code for our own mico token pair.

Usage: python3 _exchange_code.py <code> [full_redirect_url]
"""
import json
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

CLIENT_ID = "2882303761520431603"
REDIRECT = "https://mico.api.mijia.tech/login_redirect"
DEVICE_ID = "kanjia-" + uuid.uuid5(uuid.NAMESPACE_URL, "kanjia.local").hex[:20]
OUT = "/tmp/kj_own_token.json"

arg = sys.argv[1].strip() if len(sys.argv) > 1 else ""
if not arg:
    raise SystemExit("usage: _exchange_code.py <code|url>")
m = re.search(r"[?&]code=([0-9A-Za-z._-]+)", arg)
code = m.group(1) if m else arg
print("device_id", DEVICE_ID, "code len", len(code))

data = {"code": code, "client_id": CLIENT_ID, "device_id": DEVICE_ID, "redirect_uri": REDIRECT}
url = ("https://mico.api.mijia.tech/app/v2/mico/oauth/get_token?data="
       + urllib.parse.quote(json.dumps(data)))
req = urllib.request.Request(url, headers={"content-type": "application/x-www-form-urlencoded",
                                          "User-Agent": "mico/docker"})
try:
    with urllib.request.urlopen(req, timeout=25) as r:
        body = r.read().decode()
except urllib.error.HTTPError as exc:
    body = exc.read().decode()
print("raw:", body[:220])
obj = json.loads(body)
if obj.get("code") != 0:
    raise SystemExit(1)
res = obj["result"]
json.dump({"access_token": res["access_token"], "refresh_token": res["refresh_token"],
           "expires_in": res.get("expires_in", 0), "obtained_at": int(time.time()),
           "device_id": DEVICE_ID}, open(OUT, "w"))
print("saved", OUT, "access", len(res["access_token"]), "refresh", len(res["refresh_token"]))
