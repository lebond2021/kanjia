"""passToken -> mico OAuth code, with redirects disabled so every hop is visible."""
import http.cookiejar
import json
import re
import sys
import urllib.error
import urllib.request

UA = "mico/docker"
CLIENT_ID = "2882303761520431603"
REDIRECT = "https://mico.api.mijia.tech/login_redirect"
ACC = "/vol3/@appdata/micam/accounts.json"


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def strip(b):
    i = b.find(b"&&&START&&&")
    return b[i + 11:] if i >= 0 else b


def main():
    with open(ACC, "r", encoding="utf-8") as f:
        acc = json.load(f)[0]

    jar = http.cookiejar.CookieJar()
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar), NoRedirect())

    def get(url):
        req = urllib.request.Request(url)
        req.add_header("User-Agent", UA)
        try:
            r = opener.open(req, timeout=30)
            return r.status, dict(r.headers), r.read()
        except urllib.error.HTTPError as e:
            return e.code, dict(e.headers), e.read()

    for name, value in (("passToken", acc["passToken"]), ("userId", str(acc["userId"]))):
        jar.set_cookie(http.cookiejar.Cookie(
            0, name, value, None, False, ".xiaomi.com", True, True, "/", True,
            False, None, False, None, None, {}))

    st, hdr, body = get("https://account.xiaomi.com/pass/serviceLogin?sid=oauth2.0&_json=true")
    js = json.loads(strip(body))
    print("serviceLogin", st, "code", js.get("code"), "ssecurity", bool(js.get("ssecurity")), flush=True)
    loc = js.get("location", "")
    print("loc0", loc[:120], flush=True)

    hops = 0
    while loc and hops < 10:
        m = re.search(r"[?&]code=([^&#]+)", loc)
        if m:
            print("CODE", m.group(1), flush=True)
            return 0
        st, hdr, body = get(loc)
        nxt = hdr.get("Location") or hdr.get("location") or ""
        print("hop", hops, st, "len", len(body), "->", (nxt or "")[:120], flush=True)
        if not nxt:
            head = body[:200].decode("utf-8", "replace").replace("\n", " ")
            print("  body:", head, flush=True)
            if b"location.href" in body:
                mm = re.search(r"location\.href\s*=\s*[\"']([^\"']+)", body.decode("utf-8", "replace"))
                if mm:
                    nxt = mm.group(1)
                    print("  js-redirect:", nxt[:120], flush=True)
        if not nxt:
            break
        loc = nxt
        hops += 1

    # Now try the authorize endpoint with the cookies we accumulated.
    q = urllib.parse.urlencode({
        "pt": "0", "skip_confirm": "false", "response_type": "code",
        "redirect_uri": REDIRECT, "client_id": CLIENT_ID,
        "device_id": "kanjia-6f389150b396f790b20b", "state": "kanjia",
        "scope": "1 3 6000", "scope_provider": "", "_locale": "zh_CN", "_json": "true",
    })
    st, hdr, body = get("https://account.xiaomi.com/oauth2/authorize?" + q)
    nxt = hdr.get("Location") or ""
    print("authorize", st, "len", len(body), "->", nxt[:140], flush=True)
    m = re.search(r"[?&]code=([^&#]+)", nxt)
    if m:
        print("CODE", m.group(1), flush=True)
        return 0
    if nxt:
        for hop in range(6):
            st, hdr, body = get(nxt)
            nxt2 = hdr.get("Location") or ""
            print("auth-hop", hop, st, "len", len(body), "->", nxt2[:140], flush=True)
            m = re.search(r"[?&]code=([^&#]+)", nxt2)
            if m:
                print("CODE", m.group(1), flush=True)
                return 0
            if not nxt2:
                print("  body:", body[:200].decode("utf-8", "replace").replace("\n", " "), flush=True)
                break
            nxt = nxt2
    return 1


if __name__ == "__main__":
    sys.exit(main())
