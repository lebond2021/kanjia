"""Dump the shape of Xiaomi's authorize(pt=0) and longPolling responses."""
import json
import sys
import urllib.parse
import urllib.request

CLIENT_ID = "2882303761520431603"
REDIRECT = "https://mico.api.mijia.tech/login_redirect"
UA = "mico/docker"


def get(url, headers=None):
    req = urllib.request.Request(url)
    req.add_header("User-Agent", UA)
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    with urllib.request.urlopen(req, timeout=30) as r:
        return r.status, r.read()


def strip(b):
    i = b.find(b"&&&START&&&")
    return b[i + 11:] if i >= 0 else b


def main():
    params = {
        "pt": "0", "skip_confirm": "false", "response_type": "code",
        "redirect_uri": REDIRECT, "client_id": CLIENT_ID,
        "device_id": "kanjia-6f1e2d3c4b5a69788796", "state": "kanjia",
        "scope": "1 3 6000", "scope_provider": "", "_locale": "zh_CN", "_json": "true",
    }
    st, body = get("https://account.xiaomi.com/oauth2/authorize?" + urllib.parse.urlencode(params))
    data = json.loads(strip(body))
    print("status", st, flush=True)
    print(json.dumps(data, ensure_ascii=False)[:2000], flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
