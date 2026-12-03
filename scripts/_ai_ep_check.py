"""Check the AI execution-provider switch end to end.

The interesting case is the honest one: the bundled libonnxruntime has no
OpenVINO execution provider, so asking for it must fall back to CPU and keep
detection working instead of turning it off.

The daemon really does exit and restart a couple of seconds after a settings
change (ApplyConfig calls restartSoon), so every assertion about an effective
value polls instead of sampling once.
"""

import json
import os
import time
import urllib.error
import urllib.request as u

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ["KANJIA_PASS"]

ok = 0
fail = 0


def check(name, cond, detail=""):
    global ok, fail
    if cond:
        ok += 1
        print("ok   %s%s" % (name, (" - " + str(detail)) if detail else ""))
    else:
        fail += 1
        print("FAIL %s%s" % (name, (" - " + str(detail)) if detail else ""))


def call(path, body=None, token=None, method=None):
    data = json.dumps(body).encode() if body is not None else None
    req = u.Request(BASE + path, data=data, method=method or ("POST" if data else "GET"))
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with u.urlopen(req, timeout=30) as r:
            return r.status, json.loads(r.read().decode() or "{}")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read().decode() or "{}")


def login():
    for _ in range(60):
        try:
            st, d = call("/api/auth/login", {"username": "admin", "password": PASS})
            if st == 200:
                return d["token"]
        except Exception:
            pass
        time.sleep(1)
    raise SystemExit("login failed")


def ai_status(want, timeout=120):
    """Poll until AI status satisfies want(dict), then return it."""
    deadline = time.time() + timeout
    last = {}
    while time.time() < deadline:
        tok = login()
        st, d = call("/api/ai/status", token=tok)
        if st == 200:
            last = d
            if want(d):
                return d, True
        time.sleep(2)
    return last, False


def threads_are(n):
    return lambda d: d.get("threads") == n


tok = login()
st, ai = call("/api/ai/status", token=tok)
check("ai status readable", st == 200 and ai.get("ready"), ai.get("provider"))
check("provider starts as cpu", ai.get("provider") == "cpu", ai.get("provider"))
check("threads echoed", ai.get("threads") in (0, 2), ai.get("threads"))

st, d = call("/api/settings", {"ai_threads": 4}, token=tok, method="PUT")
check("threads accepted", st == 200, d.get("changed", d))
ai, got = ai_status(threads_are(4))
check("threads take effect", got, ai.get("threads"))
check("inference latency still reported", (ai.get("lenses") or [{}])[0].get("latency_ms", -1) >= 0,
      (ai.get("lenses") or [{}])[0].get("latency_ms"))
tok = login()
st, cfg = call("/api/settings", token=tok)
check("config keeps threads", cfg.get("ai_threads") == 4, cfg.get("ai_threads"))

st, d = call("/api/settings", {"ai_provider": "openvino"}, token=tok, method="PUT")
check("openvino accepted by settings", st == 200, d.get("changed", d))
ai, got = ai_status(lambda d: d.get("ready") and d.get("provider") == "cpu")
check("provider falls back to cpu", got, ai.get("provider"))
check("detection still ready after fallback", ai.get("ready") is True, ai.get("error") or "")

st, d = call("/api/settings", {"ai_provider": "tensorrt"}, token=tok, method="PUT")
check("unknown provider refused", st == 400, d.get("code", d.get("error")))

st, d = call("/api/settings", {"ai_provider": "cpu", "ai_threads": 2}, token=tok, method="PUT")
check("restored to cpu/2", st == 200, d.get("changed", d))
ai, got = ai_status(threads_are(2))
check("final threads is 2", got, ai.get("threads"))
check("final state is cpu", ai.get("provider") == "cpu", ai.get("provider"))

print("%d/%d checks passed" % (ok, ok + fail))
raise SystemExit(0 if fail == 0 else 1)
