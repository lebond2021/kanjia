#!/usr/bin/env python3
"""Try several code-exchange variants to find the accepted shape."""
import json
import urllib.error
import urllib.parse
import urllib.request
import uuid

CLIENT_ID = "2882303761520431603"
CODE = "C3_1829A1198B7877C1ACA68CD3157BDC3A"
DEV = "kanjia-" + uuid.uuid5(uuid.NAMESPACE_URL, "kanjia.local").hex[:20]

variants = [
    ("full+dev+login_redirect", CODE, DEV, "https://mico.api.mijia.tech/login_redirect"),
    ("strip+dev+login_redirect", CODE.split("_", 1)[1], DEV, "https://mico.api.mijia.tech/login_redirect"),
    ("full+dev+127.0.0.1", CODE, DEV, "https://127.0.0.1"),
    ("strip+dev+127.0.0.1", CODE.split("_", 1)[1], DEV, "https://127.0.0.1"),
    ("full+sdkdev", CODE, "ad808a752fb142079bc789f7a6c15ac8", "https://mico.api.mijia.tech/login_redirect"),
]

for name, code, dev, redirect in variants:
    data = {"code": code, "client_id": CLIENT_ID, "device_id": dev, "redirect_uri": redirect}
    url = ("https://mico.api.mijia.tech/app/v2/mico/oauth/get_token?data="
           + urllib.parse.quote(json.dumps(data, separators=(",", ":"))))
    req = urllib.request.Request(url, headers={"content-type": "application/x-www-form-urlencoded",
                                              "User-Agent": "mico/docker"})
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            body = r.read().decode()
    except urllib.error.HTTPError as exc:
        body = exc.read().decode()
    try:
        obj = json.loads(body)
    except Exception:  # noqa: BLE001
        obj = {}
    print(name, "->", obj.get("code"), str(obj.get("message", ""))[:90])
    if obj.get("code") == 0:
        res = obj["result"]
        json.dump({"access_token": res["access_token"], "refresh_token": res["refresh_token"],
                   "expires_in": res.get("expires_in", 0), "obtained_at": 0, "device_id": dev},
                  open("/tmp/kj_own_token.json", "w"))
        print("  SAVED with", name)
        break
