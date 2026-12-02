#!/usr/bin/env python3
"""Try a real token refresh with the miloco refresh_token (values masked)."""
import json
import time
import urllib.parse
import urllib.request

CLIENT_ID = "2882303761520431603"
HOST = "mico.api.mijia.tech"
REDIRECTS = ["https://mico.api.mijia.tech/login_redirect", "https://127.0.0.1"]

info = json.load(open("/vol3/@appconf/minvr/miloco/auth_info.json"))
rt = info["refresh_token"]
print("refresh_token len", len(rt), "created_at", info.get("created_at"), "expires_in", info.get("expires_in"))

for redirect in REDIRECTS:
    data = {"client_id": CLIENT_ID, "redirect_uri": redirect, "refresh_token": rt}
    url = f"https://{HOST}/app/v2/mico/oauth/get_token?data=" + urllib.parse.quote(json.dumps(data))
    req = urllib.request.Request(url, headers={
        "content-type": "application/x-www-form-urlencoded",
        "User-Agent": "mico/docker",
    })
    t0 = time.time()
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            body = r.read().decode()
        obj = json.loads(body)
        res = obj.get("result") or {}
        print(f"[{redirect}] http 200 in {time.time()-t0:.2f}s code={obj.get('code')} keys={list(res.keys())}")
        if res.get("access_token"):
            print("  new access len", len(res["access_token"]), "expires_in", res.get("expires_in"),
                  "new refresh len", len(res.get("refresh_token", "")))
            json.dump({
                "access_token": res["access_token"],
                "refresh_token": res.get("refresh_token", ""),
                "expires_in": res.get("expires_in", 0),
                "obtained_at": int(time.time()),
            }, open("/tmp/kj_new_token.json", "w"))
            print("  saved /tmp/kj_new_token.json")
            break
        print("  body:", body[:200])
    except Exception as exc:  # noqa: BLE001
        print(f"[{redirect}] FAILED {type(exc).__name__}: {exc}")
