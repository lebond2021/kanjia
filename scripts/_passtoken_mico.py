"""passToken -> OAuth code using micam's exact parameters (mico.<uuid>, state=sha1).

Tests two device ids, then exchanges the code for tokens.
"""
import hashlib
import http.cookiejar
import json
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
import uuid

UA = "mico/docker"
CLIENT_ID = "2882303761520431603"
REDIRECT = "https://mico.api.mijia.tech/login_redirect"
ACC = "/vol3/@appdata/micam/accounts.json"


class NR(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


def strip(b):
    i = b.find(b"&&&START&&&")
    return b[i + 11:] if i >= 0 else b


def session(jar):
    acc = json.load(open(ACC, encoding="utf-8"))[0]
    op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar), NR())

    def call(url, data=None, headers=None):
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
    _, _, b = call("https://account.xiaomi.com/pass/serviceLogin?sid=oauth2.0&_json=true")
    loc = json.loads(strip(b))["location"]
    call(loc)
    return acc, call


def get_code(call, device_id):
    state = hashlib.sha1(("d=" + device_id).encode()).hexdigest()
    q = urllib.parse.urlencode({
        "client_id": CLIENT_ID, "response_type": "code", "redirect_uri": REDIRECT,
        "device_id": device_id, "state": state, "scope": "1 6000", "skip_confirm": "true",
    })
    st, h, b = call("https://account.xiaomi.com/oauth2/authorize?" + q)
    loc = h.get("Location", "")
    m = re.search(r"[?&]code=([^&#]+)", loc)
    return (m.group(1) if m else ""), st, loc


def exchange(call, code, device_id):
    payload = json.dumps({"client_id": CLIENT_ID, "redirect_uri": REDIRECT,
                          "code": code, "device_id": device_id})
    url = "https://mico.api.mijia.tech/app/v2/mico/oauth/get_token?data=" + urllib.parse.quote(payload)
    st, _, b = call(url, headers={"content-type": "application/x-www-form-urlencoded"})
    try:
        return st, json.loads(b)
    except Exception:
        return st, {"raw": b[:200].decode("utf-8", "replace")}


def main():
    for label, device_id in [
        ("random mico.<uuid>", "mico." + str(uuid.uuid4())),
        ("kanjia legacy", "kanjia-6f389150b396f790b20b"),
    ]:
        jar = http.cookiejar.CookieJar()
        acc, call = session(jar)
        code, st, loc = get_code(call, device_id)
        print(f"[{label}] authorize http={st} code={'yes' if code else 'NO'} loc={loc[:110]}", flush=True)
        if not code:
            continue
        st, out = exchange(call, code, device_id)
        res = out.get("result") or {}
        print(f"   exchange http={st} code={out.get('code')} access={len(res.get('access_token',''))} "
              f"refresh={len(res.get('refresh_token',''))} msg={str(out.get('message'))[:90]}", flush=True)
        if out.get("code") == 0:
            open("/tmp/kj_pass_token.json", "w").write(json.dumps(out))
            print("   saved /tmp/kj_pass_token.json device_id=" + device_id, flush=True)
            return 0
    return 1


if __name__ == "__main__":
    sys.exit(main())
