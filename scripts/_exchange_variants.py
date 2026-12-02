"""Probe which token-exchange payload Xiaomi accepts for an AKSRV code.

Each variant mints a fresh code first (codes are single use).
"""
import hashlib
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


class NR(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


def strip(b):
    i = b.find(b"&&&START&&&")
    return b[i + 11:] if i >= 0 else b


class Xiaomi:
    def __init__(self):
        self.acc = json.load(open(ACC, encoding="utf-8"))[0]
        self.jar = http.cookiejar.CookieJar()
        self.op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar), NR())

    def call(self, url, data=None, headers=None):
        req = urllib.request.Request(url, data=data)
        req.add_header("User-Agent", UA)
        for k, v in (headers or {}).items():
            req.add_header(k, v)
        try:
            r = self.op.open(req, timeout=30)
            return r.status, dict(r.headers), r.read()
        except urllib.error.HTTPError as e:
            return e.code, dict(e.headers), e.read()

    def session(self):
        for n, v in (("passToken", self.acc["passToken"]), ("userId", str(self.acc["userId"]))):
            self.jar.set_cookie(http.cookiejar.Cookie(0, n, v, None, False, ".xiaomi.com", True,
                                                     True, "/", True, False, None, False, None, None, {}))
        _, _, b = self.call("https://account.xiaomi.com/pass/serviceLogin?sid=oauth2.0&_json=true")
        loc = json.loads(strip(b))["location"]
        self.call(loc)

    def code(self):
        q = urllib.parse.urlencode({
            "redirect_uri": REDIRECT, "client_id": CLIENT_ID, "response_type": "code",
            "device_id": DEVICE, "state": "kanjia", "skip_confirm": "False",
            "_locale": "zh_CN", "scope": "1 3 6000", "_from_user_authorize": "true",
            "confirmed": "true", "userId": str(self.acc["userId"]),
        })
        _, h, _ = self.call("https://account.xiaomi.com/oauth2/authorize?" + q)
        m = re.search(r"[?&]code=([^&#]+)", h.get("Location", ""))
        return m.group(1) if m else ""

    def exchange(self, payload, as_post=False):
        url = "https://mico.api.mijia.tech/app/v2/mico/oauth/get_token"
        if as_post:
            body = urllib.parse.urlencode({"data": json.dumps(payload)}).encode()
            return self.call(url, data=body,
                             headers={"content-type": "application/x-www-form-urlencoded"})
        return self.call(url + "?data=" + urllib.parse.quote(json.dumps(payload)),
                         headers={"content-type": "application/x-www-form-urlencoded"})


def main():
    x = Xiaomi()
    x.session()
    dev_hash = hashlib.md5(DEVICE.encode()).hexdigest()

    variants = []
    for name, patch, post in [
        ("baseline", {}, False),
        ("state", {"state": "kanjia"}, False),
        ("device_md5", {"device_id": dev_hash}, False),
        ("client_int", {"client_id": int(CLIENT_ID)}, False),
        ("post", {}, True),
        ("noredirect", {"redirect_uri": "https://127.0.0.1"}, False),
    ]:
        variants.append((name, patch, post))

    for name, patch, post in variants:
        code = x.code()
        if not code:
            print(name, "no code", flush=True)
            continue
        payload = {"code": code, "client_id": CLIENT_ID, "device_id": DEVICE, "redirect_uri": REDIRECT}
        payload.update(patch)
        st, _, b = x.exchange(payload, as_post=post)
        try:
            j = json.loads(b)
            print(f"{name:12s} http={st} code={j.get('code')} msg={str(j.get('message'))[:110]}", flush=True)
        except Exception:
            print(f"{name:12s} http={st} raw={b[:120]!r}", flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
