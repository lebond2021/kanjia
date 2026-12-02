#!/usr/bin/env python3
"""Mint our own mico OAuth chain from the stored passToken (no user interaction).

passToken -> serviceLogin(sid=xiaomiio) -> oauth2/authorize (_json) -> userAuthorization
-> Location ?code= -> /app/v2/mico/oauth/get_token -> access+refresh.
"""
import hashlib
import http.cookiejar as cj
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
UA = "mico/docker"
DEVICE_ID = "kanjia-" + uuid.uuid5(uuid.NAMESPACE_URL, "kanjia.local").hex[:20]

ACCOUNTS = "/vol3/@appdata/micam/accounts.json"
OUT = "/tmp/kj_own_token.json"


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def make_cookie(name, value, domain):
    return cj.Cookie(0, name, value, None, False, domain, True, domain.startswith("."),
                     "/", True, False, None, False, None, None, {})


def fetch(op, url, data=None, headers=None):
    hdrs = {"User-Agent": UA, **(headers or {})}
    body = urllib.parse.urlencode(data).encode() if data else None
    req = urllib.request.Request(url, data=body, headers=hdrs)
    try:
        with op.open(req, timeout=25) as r:
            return r.status, dict(r.headers), r.read().decode("utf-8", "replace"), r.geturl()
    except urllib.error.HTTPError as exc:
        return exc.code, dict(exc.headers), exc.read().decode("utf-8", "replace"), url


def strip_prefix(body):
    return body.split("&&&START&&&", 1)[1] if "&&&START&&&" in body else body


def main():
    acc = json.load(open(ACCOUNTS))[0]
    jar = cj.CookieJar()
    jar.set_cookie(make_cookie("userId", str(acc["userId"]), ".xiaomi.com"))
    jar.set_cookie(make_cookie("passToken", acc["passToken"], ".xiaomi.com"))
    op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar), NoRedirect)

    st, _, body, _ = fetch(op, "https://account.xiaomi.com/pass/serviceLogin?_json=true&sid=xiaomiio")
    obj = json.loads(strip_prefix(body))
    print("serviceLogin code", obj.get("code"), "ssecurity", bool(obj.get("ssecurity")))
    if obj.get("location"):
        st2, hdrs2, _, _ = fetch(op, obj["location"])
        print("location", st2, hdrs2.get("Set-Cookie", "")[:60])
    if obj.get("code") != 0:
        return 2

    state = uuid.uuid4().hex
    params = {
        "skip_confirm": "false",
        "response_type": "code",
        "redirect_uri": REDIRECT,
        "state": state,
        "client_id": CLIENT_ID,
        "device_id": DEVICE_ID,
        "_locale": "zh_CN",
        "_json": "true",
        "scope": "1 3 6000",
    }
    url = "https://account.xiaomi.com/oauth2/authorize?" + urllib.parse.urlencode(params)
    st, hdrs, body, final = fetch(op, url)
    print("authorize", st, "final", final[:90])
    auth = json.loads(strip_prefix(body))
    d = auth.get("data") or {}
    print("authorize code", auth.get("code"), "has pt", bool(d.get("pt")), "scope_id", d.get("scope_id"))

    if not d.get("pt") and d.get("callback"):
        # STS redirect flow: follow the callback, it lands on redirect_uri?code=...
        follow = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
        st, hdrs, body2, final2 = fetch(follow, d["callback"])
        print("callback", st, "final", final2[:120])
        m = re.search(r"[?&]code=([0-9A-Za-z._-]+)", final2 + body2)
        if not m:
            print("no code after callback; body head:", body2[:200])
            return 3
        code = m.group(1)
        print("code len", len(code))
        return exchange(op, code)

    if not d.get("pt"):
        print("body head:", body[:200])
        return 3

    data = {
        "pt": d["pt"],
        "device_id": hashlib.md5(DEVICE_ID.encode()).hexdigest(),
        "followup": d.get("followup", ""),
        "scope_id": d.get("scope_id", ""),
        "redirect_uri": REDIRECT,
        "client_id": CLIENT_ID,
        "_json": "true",
        "_ssign": d.get("_ssign", ""),
    }
    st, hdrs, body, final = fetch(op, "https://account.xiaomi.com/oauth2/userAuthorization", data=data,
                                  headers={"Content-Type": "application/x-www-form-urlencoded; charset=UTF-8"})
    print("userAuthorization", st, "loc", (hdrs.get("Location") or "")[:120])
    blob = (hdrs.get("Location") or "") + body
    m = re.search(r"[?&]code=([0-9A-Za-z._-]+)", blob)
    if not m:
        print("no code; body head:", body[:200])
        return 4
    code = m.group(1)
    print("code len", len(code))
    return exchange(op, code)


def exchange(op, code):
    q = ("https://mico.api.mijia.tech/app/v2/mico/oauth/get_token?data="
         + urllib.parse.quote(json.dumps({"code": code, "client_id": CLIENT_ID,
                                          "device_id": DEVICE_ID, "redirect_uri": REDIRECT})))
    st, _, body, _ = fetch(op, q, headers={"content-type": "application/x-www-form-urlencoded"})
    print("get_token", st, body[:180])
    obj = json.loads(body)
    if obj.get("code") != 0:
        return 5
    res = obj["result"]
    json.dump({"access_token": res["access_token"], "refresh_token": res["refresh_token"],
               "expires_in": res.get("expires_in", 0), "obtained_at": int(time.time()),
               "device_id": DEVICE_ID}, open(OUT, "w"))
    print("saved", OUT, "access", len(res["access_token"]), "refresh", len(res["refresh_token"]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
