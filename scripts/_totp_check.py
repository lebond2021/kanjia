#!/usr/bin/env python3
"""End-to-end check for TOTP login and session management.

Runs against a live server (KANJIA_BASE, default http://192.168.50.20:8600):

  1. password-only login works while TOTP is off
  2. setup returns a secret; the first code turns it on
  3. a password-only login is refused with code=totp_required
  4. a wrong code is refused with code=totp_invalid
  5. password + current code logs in
  6. the session list shows the current session
  7. another session can be revoked
  8. disabling with the password restores password-only login

The account is left with TOTP off, whatever happens in between.
"""
import base64
import hashlib
import hmac
import json
import os
import struct
import sys
import time
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600").rstrip("/")
PASS = os.environ.get("KANJIA_PASS", "")
USER = os.environ.get("KANJIA_USER", "admin")


def call(method, path, body=None, token=None):
    data = None
    headers = {"Accept": "application/json"}
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, json.loads(r.read().decode() or "{}")
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        try:
            return e.code, json.loads(raw or "{}")
        except json.JSONDecodeError:
            return e.code, {"raw": raw}


def totp(secret, at=None):
    key = base64.b32decode(secret + "=" * ((8 - len(secret) % 8) % 8))
    step = int((at or time.time()) // 30)
    mac = hmac.new(key, struct.pack(">Q", step), hashlib.sha1).digest()
    off = mac[-1] & 0x0F
    code = (struct.unpack(">I", mac[off:off + 4])[0] & 0x7FFFFFFF) % 1000000
    return "%06d" % code


def main():
    if not PASS:
        print("KANJIA_PASS is empty")
        return 2
    fails = []

    def check(name, cond, detail=""):
        print(("  ok   " if cond else "  FAIL ") + name + (" - " + str(detail) if detail else ""))
        if not cond:
            fails.append(name)

    st, d = call("POST", "/api/auth/login", {"username": USER, "password": PASS})
    check("password-only login before setup", st == 200 and d.get("token"), st)
    token = d.get("token", "")

    st, d = call("GET", "/api/auth/totp", token=token)
    check("status starts disabled", st == 200 and d.get("enabled") is False, d)

    st, d = call("POST", "/api/auth/totp/setup", {}, token=token)
    secret = d.get("secret", "")
    check("setup returns a secret", st == 200 and len(secret) >= 16, len(secret))
    check("setup returns an otpauth uri", str(d.get("uri", "")).startswith("otpauth://totp/"), d.get("uri", "")[:32])

    st, d = call("POST", "/api/auth/totp/enable", {"code": "000000"}, token=token)
    check("a wrong first code is refused", st == 403 and d.get("code") == "totp_invalid", st)

    st, d = call("POST", "/api/auth/totp/enable", {"code": totp(secret)}, token=token)
    check("enable with the current code", st == 200 and d.get("enabled") is True, d)

    st, d = call("GET", "/api/auth/totp", token=token)
    check("status now enabled", st == 200 and d.get("enabled") is True, d)

    st, d = call("POST", "/api/auth/login", {"username": USER, "password": PASS})
    check("password-only login is refused", st == 401 and d.get("code") == "totp_required", (st, d.get("code")))

    st, d = call("POST", "/api/auth/login", {"username": USER, "password": PASS, "code": "000000"})
    check("wrong code is refused", st == 401 and d.get("code") == "totp_invalid", (st, d.get("code")))

    code = totp(secret)
    st, d = call("POST", "/api/auth/login", {"username": USER, "password": PASS, "code": code})
    check("password + code logs in", st == 200 and d.get("token"), (st, code))
    token2 = d.get("token", "")

    st, d = call("GET", "/api/auth/sessions", token=token2)
    rows = d.get("sessions") or []
    cur = [r for r in rows if r.get("current")]
    check("session list shows the current session", st == 200 and len(cur) == 1, len(rows))
    others = [r for r in rows if not r.get("current")]
    check("the first session is still listed", len(others) >= 1, len(others))

    if others:
        victim = others[0]["id"]
        st, d = call("DELETE", "/api/auth/sessions/" + victim, token=token2)
        check("revoke another session", st == 200, st)
        st, d = call("GET", "/api/system/info", token=victim)
        check("revoked token no longer works", st == 401, st)

    st, d = call("POST", "/api/auth/totp/disable", {"password": "wrong-password"}, token=token2)
    check("disable needs the real password", st == 403, st)

    st, d = call("POST", "/api/auth/totp/disable", {"password": PASS}, token=token2)
    check("disable with the password", st == 200 and d.get("enabled") is False, d)

    st, d = call("POST", "/api/auth/login", {"username": USER, "password": PASS})
    check("password-only login works again", st == 200 and d.get("token"), st)

    print("TOTP OK" if not fails else "TOTP FAILED: " + ", ".join(fails))
    return 0 if not fails else 1


if __name__ == "__main__":
    sys.exit(main())
