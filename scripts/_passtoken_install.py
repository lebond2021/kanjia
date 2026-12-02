import os
"""Mint a mico token pair from micam's passToken and install it into kanjia.

No phone, no QR: passToken -> serviceLogin(sid=oauth2.0) -> sts -> authorize ->
confirmed GET -> code -> get_token. Prints masked results only.
"""
import http.cookiejar
import json
import re
import sys
import urllib.error
import urllib.parse
import urllib.request

UA = "mico/docker"
CLIENT_ID = "2882303761520431603"
REDIRECT = "https://mico.api.mijia.tech/login_redirect"
DEVICE = "kanjia-6f389150b396f790b20b"
ACC = "/vol3/@appdata/micam/accounts.json"
KANJIA = "http://127.0.0.1:8600"
ADMIN_PASSWORD = os.environ.get("KANJIA_PASS", "")


class NR(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


def strip(b):
    i = b.find(b"&&&START&&&")
    return b[i + 11:] if i >= 0 else b


def main():
    acc = json.load(open(ACC, encoding="utf-8"))[0]
    jar = http.cookiejar.CookieJar()
    op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar), NR())

    def call(url, data=None, headers=None, follow=True):
        req = urllib.request.Request(url, data=data)
        req.add_header("User-Agent", UA)
        for k, v in (headers or {}).items():
            req.add_header(k, v)
        try:
            r = op.open(req, timeout=30)
            return r.status, dict(r.headers), r.read()
        except urllib.error.HTTPError as e:
            return e.code, dict(e.headers), e.read()

    for n, v in (("passToken", acc["passToken"]), ("userId", str(acc["userId"]))):
        jar.set_cookie(http.cookiejar.Cookie(0, n, v, None, False, ".xiaomi.com", True, True,
                                             "/", True, False, None, False, None, None, {}))
    st, _, b = call("https://account.xiaomi.com/pass/serviceLogin?sid=oauth2.0&_json=true")
    sl = json.loads(strip(b))
    print("serviceLogin", st, "code", sl.get("code"), flush=True)
    call(sl["location"])  # sets serviceToken

    q = urllib.parse.urlencode({
        "redirect_uri": REDIRECT, "client_id": CLIENT_ID, "response_type": "code",
        "device_id": DEVICE, "state": "kanjia", "skip_confirm": "False",
        "_locale": "zh_CN", "scope": "1 3 6000", "_from_user_authorize": "true",
        "confirmed": "true", "userId": str(acc["userId"]),
    })
    st, h, b = call("https://account.xiaomi.com/oauth2/authorize?" + q)
    loc = h.get("Location", "")
    m = re.search(r"[?&]code=([^&#]+)", loc)
    if not m:
        print("no code: status", st, "loc", loc[:160], flush=True)
        return 1
    code = m.group(1)
    print("code", code[:12] + "…", flush=True)

    payload = json.dumps({"code": code, "client_id": CLIENT_ID, "device_id": DEVICE,
                          "redirect_uri": REDIRECT})
    url = "https://mico.api.mijia.tech/app/v2/mico/oauth/get_token?data=" + urllib.parse.quote(payload)
    st, _, b = call(url, headers={"content-type": "application/x-www-form-urlencoded"})
    out = json.loads(b)
    res = out.get("result") or {}
    print("exchange", st, "code", out.get("code"), "msg", out.get("message"),
          "access", len(res.get("access_token", "")), "refresh", len(res.get("refresh_token", "")),
          "expires_in", res.get("expires_in"), flush=True)
    if out.get("code") != 0:
        print(b[:300].decode("utf-8", "replace"), flush=True)
        return 1

    open("/tmp/kj_pass_token.json", "w").write(json.dumps(out))
    print("saved /tmp/kj_pass_token.json", flush=True)

    # Install into kanjia.
    def api(path, method="GET", body=None, token=None):
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(KANJIA + path, data=data, method=method)
        req.add_header("Content-Type", "application/json")
        if token:
            req.add_header("Authorization", "Bearer " + token)
        try:
            r = urllib.request.urlopen(req, timeout=60)
            return r.status, r.read()
        except urllib.error.HTTPError as e:
            return e.code, e.read()

    st, b = api("/api/auth/login", "POST", {"username": "admin", "password": ADMIN_PASSWORD})
    if st != 200:
        print("kanjia login failed", st, b[:200].decode("utf-8", "replace"), flush=True)
        return 1
    tok = json.loads(b)["token"]
    st, b = api("/api/system/xiaomi", "POST", {
        "access_token": res["access_token"],
        "refresh_token": res.get("refresh_token", ""),
        "expires_in": res.get("expires_in", 0),
    }, tok)
    print("install", st, b[:300].decode("utf-8", "replace"), flush=True)
    st, b = api("/api/system/xiaomi", "GET", None, tok)
    print("status", st, b.decode("utf-8", "replace"), flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
