#!/usr/bin/env python3
"""Check whether the saved refresh token still works via the known-good request."""
import json
import time
import urllib.parse
import urllib.request

CLIENT_ID = "2882303761520431603"
REDIRECT = "https://mico.api.mijia.tech/login_redirect"

for path in ("/tmp/kj_new_token.json", "/vol3/@appconf/minvr/miloco/auth_info.json"):
    try:
        rt = json.load(open(path)).get("refresh_token", "")
    except Exception as exc:  # noqa: BLE001
        print(path, "unreadable:", exc)
        continue
    data = {"client_id": CLIENT_ID, "redirect_uri": REDIRECT, "refresh_token": rt}
    url = "https://mico.api.mijia.tech/app/v2/mico/oauth/get_token?data=" + urllib.parse.quote(json.dumps(data))
    req = urllib.request.Request(url, headers={
        "content-type": "application/x-www-form-urlencoded",
        "User-Agent": "mico/docker",
    })
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            obj = json.loads(r.read().decode())
        print(path, "code", obj.get("code"), "keys", list((obj.get("result") or {}).keys()))
        if obj.get("code") == 0:
            res = obj["result"]
            json.dump({"access_token": res["access_token"], "refresh_token": res["refresh_token"],
                       "expires_in": res.get("expires_in", 0), "obtained_at": int(time.time())},
                      open("/tmp/kj_new_token.json", "w"))
            print("  refreshed; saved new pair")
            break
    except Exception as exc:  # noqa: BLE001
        print(path, "FAILED", type(exc).__name__, str(exc)[:160])
