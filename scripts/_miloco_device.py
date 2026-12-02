"""Try the authorize flow with miloco's own device_id (consent already granted there)."""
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
ACC = "/vol3/@appdata/micam/accounts.json"
AUTH_INFO = "/vol3/@appconf/minvr/miloco/auth_info.json"


class NR(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


def strip(b):
    i = b.find(b"&&&START&&&")
    return b[i + 11:] if i >= 0 else b


def main():
    try:
        info = json.load(open(AUTH_INFO, encoding="utf-8"))
    except Exception as e:
        print("auth_info unreadable:", e, flush=True)
        return 1
    miloco_dev = info.get("device_id", "")
    print("miloco device_id:", miloco_dev, flush=True)
    acc = json.load(open(ACC, encoding="utf-8"))[0]

    for label, device_id, scope in [
        ("miloco dev / 1 6000", miloco_dev, "1 6000"),
        ("miloco dev / 1 3 6000", miloco_dev, "1 3 6000"),
        ("miloco dev / 1 3 6000 confirm", miloco_dev, "1 3 6000"),
    ]:
        jar = http.cookiejar.CookieJar()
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
        call(json.loads(strip(b))["location"])

        state = hashlib.sha1(("d=" + device_id).encode()).hexdigest()
        q = {
            "client_id": CLIENT_ID, "response_type": "code", "redirect_uri": REDIRECT,
            "device_id": device_id, "state": state, "scope": scope, "skip_confirm": "true",
        }
        if "confirm" in label:
            q.update({"_from_user_authorize": "true", "confirmed": "true",
                      "userId": str(acc["userId"]), "skip_confirm": "False"})
        st, h, b = call("https://account.xiaomi.com/oauth2/authorize?" + urllib.parse.urlencode(q))
        loc = h.get("Location", "")
        m = re.search(r"[?&]code=([^&#]+)", loc)
        print(f"[{label}] http={st} code={'yes' if m else 'NO'} loc={loc[:100]}", flush=True)
        if not m:
            continue
        code = m.group(1)
        payload = json.dumps({"client_id": CLIENT_ID, "redirect_uri": REDIRECT,
                              "code": code, "device_id": device_id})
        url = ("https://mico.api.mijia.tech/app/v2/mico/oauth/get_token?data="
               + urllib.parse.quote(payload))
        st, _, b = call(url, headers={"content-type": "application/x-www-form-urlencoded"})
        out = json.loads(b)
        res = out.get("result") or {}
        print(f"   exchange http={st} code={out.get('code')} access={len(res.get('access_token',''))} "
              f"refresh={len(res.get('refresh_token',''))} msg={str(out.get('message'))[:90]}", flush=True)
        if out.get("code") == 0:
            out["_device_id"] = device_id
            open("/tmp/kj_pass_token.json", "w").write(json.dumps(out))
            print("   SAVED /tmp/kj_pass_token.json", flush=True)
            return 0
    return 1


if __name__ == "__main__":
    sys.exit(main())
