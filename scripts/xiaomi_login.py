#!/usr/bin/env python3
"""One-time Xiaomi login: QR/long-poll session -> mico OAuth code -> our own token pair.

Writes /tmp/kj_login_url.txt as soon as the login URL is known, then /tmp/kj_login_status.txt
with progress. Run detached:  nohup python3 /tmp/kj_login.py >/tmp/kj_login.log 2>&1 &
"""
import http.cookiejar as cj
import json
import re
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

CLIENT_ID = "2882303761520431603"
REDIRECT = "https://mico.api.mijia.tech/login_redirect"
UA = "mico/docker"
DEVICE_ID = "kanjia-" + uuid.uuid5(uuid.NAMESPACE_URL, "kanjia.local").hex[:20]
URL_FILE = "/tmp/kj_login_url.txt"
STATUS = "/tmp/kj_login_status.txt"
OUT = "/tmp/kj_own_token.json"


def status(msg):
    with open(STATUS, "a") as fh:
        fh.write(f"{time.strftime('%H:%M:%S')} {msg}\n")


def fetch(op, url, data=None, headers=None):
    body = urllib.parse.urlencode(data).encode() if data else None
    req = urllib.request.Request(url, data=body, headers={"User-Agent": UA, **(headers or {})})
    try:
        with op.open(req, timeout=320) as r:
            return r.status, dict(r.headers), r.read().decode("utf-8", "replace"), r.geturl()
    except urllib.error.HTTPError as exc:
        return exc.code, dict(exc.headers), exc.read().decode("utf-8", "replace"), url


def strip(b):
    return b.split("&&&START&&&", 1)[1] if "&&&START&&&" in b else b


def main():
    open(STATUS, "w").close()
    jar = cj.CookieJar()
    op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    st, _, body, _ = fetch(op, "https://account.xiaomi.com/longPolling/loginUrl?_qrsize=480&sid=xiaomiio"
                               "&callback=https://sts.api.io.mi.com/sts&timeout=300&_json=true")
    obj = json.loads(strip(body))
    url, lp = obj.get("loginUrl", ""), obj.get("lp", "")
    open(URL_FILE, "w").write(url + "\n")
    status(f"loginUrl ready ({st})")
    if not lp:
        status("no long-poll url: " + body[:200])
        return 2

    deadline = time.time() + 1800
    while time.time() < deadline:
        st, hdrs, body, _ = fetch(op, lp)
        obj = json.loads(strip(body))
        code = obj.get("code")
        if obj.get("location"):
            fetch(op, obj["location"])
            status("login confirmed")
            break
        status(f"waiting code={code} desc={obj.get('desc','')}")
        if code not in (0, None):
            return 3
        time.sleep(3)
    else:
        status("timed out waiting for scan")
        return 4

    state = uuid.uuid4().hex
    params = {"skip_confirm": "false", "response_type": "code", "redirect_uri": REDIRECT, "state": state,
              "client_id": CLIENT_ID, "device_id": DEVICE_ID, "_locale": "zh_CN", "_json": "true",
              "scope": "1 3 6000"}
    st, hdrs, body, final = fetch(op, "https://account.xiaomi.com/oauth2/authorize?" + urllib.parse.urlencode(params))
    m = re.search(r"[?&]code=([0-9A-Za-z._-]+)", final)
    if not m:
        auth = json.loads(strip(body)) if body.strip().startswith(("&&&START&&&", "{")) else {}
        d = auth.get("data") or {}
        if d.get("pt"):
            data = {"pt": d["pt"], "device_id": __import__("hashlib").md5(DEVICE_ID.encode()).hexdigest(),
                    "followup": d.get("followup", ""), "scope_id": d.get("scope_id", ""),
                    "redirect_uri": REDIRECT, "client_id": CLIENT_ID, "_json": "true", "_ssign": d.get("_ssign", "")}
            st, hdrs, body, _ = fetch(op, "https://account.xiaomi.com/oauth2/userAuthorization", data=data,
                                      headers={"Content-Type": "application/x-www-form-urlencoded; charset=UTF-8"})
            m = re.search(r"[?&]code=([0-9A-Za-z._-]+)", (hdrs.get("Location") or "") + body)
        if not m:
            status(f"no code from authorize ({st}); body={body[:120]}")
            return 5
    code = m.group(1)
    status(f"oauth code len={len(code)}")

    q = ("https://mico.api.mijia.tech/app/v2/mico/oauth/get_token?data="
         + urllib.parse.quote(json.dumps({"code": code, "client_id": CLIENT_ID,
                                          "device_id": DEVICE_ID, "redirect_uri": REDIRECT})))
    st, _, body, _ = fetch(op, q, headers={"content-type": "application/x-www-form-urlencoded"})
    obj = json.loads(body)
    if obj.get("code") != 0:
        status(f"get_token failed {st} {body[:160]}")
        return 6
    res = obj["result"]
    json.dump({"access_token": res["access_token"], "refresh_token": res["refresh_token"],
               "expires_in": res.get("expires_in", 0), "obtained_at": int(time.time()),
               "device_id": DEVICE_ID}, open(OUT, "w"))
    status(f"OK saved {OUT} access={len(res['access_token'])} refresh={len(res['refresh_token'])}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
