#!/usr/bin/env python3
"""Try passToken -> serviceLogin(sid=mico) -> authorize, to get a code without a phone."""
import http.cookiejar as cj
import json
import re
import sys
import urllib.parse
import urllib.request
import uuid

CLIENT_ID = "2882303761520431603"
REDIRECT = "https://mico.api.mijia.tech/login_redirect"
UA = "mico/docker"
DEVICE_ID = "kanjia-" + uuid.uuid5(uuid.NAMESPACE_URL, "kanjia.local").hex[:20]
ACC = json.load(open("/vol3/@appdata/micam/accounts.json"))[0]


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def cookie(name, value, domain):
    return cj.Cookie(0, name, value, None, False, domain, True, True, "/", True, False, None, False, None, None, {})


def fetch(op, url, data=None):
    body = urllib.parse.urlencode(data).encode() if data else None
    req = urllib.request.Request(url, data=body, headers={"User-Agent": UA})
    try:
        with op.open(req, timeout=25) as r:
            return r.status, dict(r.headers), r.read().decode("utf-8", "replace"), r.geturl()
    except urllib.error.HTTPError as exc:
        return exc.code, dict(exc.headers), exc.read().decode("utf-8", "replace"), url


def strip(b):
    return b.split("&&&START&&&", 1)[1] if "&&&START&&&" in b else b


for sid in ("mico", "xiaomiio", "passport", "oauth2.0"):
    jar = cj.CookieJar()
    jar.set_cookie(cookie("userId", str(ACC["userId"]), ".xiaomi.com"))
    jar.set_cookie(cookie("passToken", ACC["passToken"], ".xiaomi.com"))
    op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar), NoRedirect)
    st, _, body, _ = fetch(op, f"https://account.xiaomi.com/pass/serviceLogin?_json=true&sid={sid}")
    obj = json.loads(strip(body))
    loc = obj.get("location")
    if loc:
        fetch(op, loc)
    names = sorted({c.name for c in jar})
    print(sid, "code", obj.get("code"), "cookies", names)

    params = {"skip_confirm": "false", "response_type": "code", "redirect_uri": REDIRECT,
              "state": uuid.uuid4().hex, "client_id": CLIENT_ID, "device_id": DEVICE_ID,
              "_locale": "zh_CN", "_json": "true", "scope": "1 3 6000"}
    follow = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    st, hdrs, body, final = fetch(follow, "https://account.xiaomi.com/oauth2/authorize?" + urllib.parse.urlencode(params))
    m = re.search(r"[?&]code=([0-9A-Za-z._-]+)", final)
    print("   authorize", st, "code?", bool(m), final[:100])
    if m:
        print("   CODE", m.group(1)[:12], "len", len(m.group(1)))
        break
