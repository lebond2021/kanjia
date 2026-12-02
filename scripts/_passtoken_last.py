"""Try the last hop variants with a passToken-authenticated session."""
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


def main():
    acc = json.load(open(ACC, encoding="utf-8"))[0]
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
    st, _, b = call("https://account.xiaomi.com/pass/serviceLogin?sid=oauth2.0&_json=true")
    loc = json.loads(strip(b))["location"]
    call(loc)

    q = urllib.parse.urlencode({
        "pt": "0", "skip_confirm": "false", "response_type": "code",
        "redirect_uri": REDIRECT, "client_id": CLIENT_ID, "device_id": DEVICE,
        "state": "kanjia", "scope": "1 3 6000", "scope_provider": "",
        "_locale": "zh_CN", "_json": "true",
    })
    st, _, b = call("https://account.xiaomi.com/oauth2/authorize?" + q)
    data = json.loads(strip(b))["data"]
    print("pt", data["pt"], "ssign", data["_ssign"][:12], flush=True)

    import hashlib
    dev_hash = hashlib.md5(DEVICE.encode()).hexdigest()

    # A: classic confirm POST
    form = urllib.parse.urlencode({
        "pt": str(data["pt"]), "device_id": dev_hash, "followup": data["followup"],
        "scope_id": data["scope_id"], "redirect_uri": REDIRECT, "client_id": CLIENT_ID,
        "_json": "true", "_ssign": data["_ssign"],
    }).encode()
    st, h, b = call("https://account.xiaomi.com/oauth2/userAuthorization", data=form,
                    headers={"Content-Type": "application/x-www-form-urlencoded; charset=UTF-8"})
    print("A userAuthorization", st, "loc", h.get("Location", "")[:120], flush=True)
    print("   body", b[:200].decode("utf-8", "replace"), flush=True)

    # B: confirmed GET
    q2 = urllib.parse.urlencode({
        "redirect_uri": REDIRECT, "client_id": CLIENT_ID, "response_type": "code",
        "device_id": DEVICE, "state": "kanjia", "skip_confirm": "False",
        "_locale": "zh_CN", "scope": "1 3 6000", "_from_user_authorize": "true",
        "confirmed": "true", "userId": str(acc["userId"]),
    })
    st, h, b = call("https://account.xiaomi.com/oauth2/authorize?" + q2)
    print("B confirmed GET", st, "loc", h.get("Location", "")[:160], flush=True)
    print("   body", b[:200].decode("utf-8", "replace"), flush=True)

    # C: confirm with _ssign in query
    q3 = urllib.parse.urlencode({
        "pt": str(data["pt"]), "device_id": DEVICE, "followup": data["followup"],
        "scope_id": data["scope_id"], "redirect_uri": REDIRECT, "client_id": CLIENT_ID,
        "_json": "true", "_ssign": data["_ssign"],
    })
    st, h, b = call("https://account.xiaomi.com/oauth2/userAuthorization?" + q3)
    print("C userAuthorization GET", st, "loc", h.get("Location", "")[:160], flush=True)
    print("   body", b[:200].decode("utf-8", "replace"), flush=True)

    # D: follow B's location chain
    loc2 = h.get("Location", "")
    for hop in range(6):
        if not loc2:
            break
        m = re.search(r"[?&]code=([^&#]+)", loc2)
        if m:
            print("CODE", m.group(1), flush=True)
            return 0
        st, h, b = call(loc2)
        loc2 = h.get("Location", "")
        print("hop", hop, st, len(b), "->", loc2[:100], flush=True)
    return 1


if __name__ == "__main__":
    sys.exit(main())
