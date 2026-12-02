#!/usr/bin/env python3
"""End-to-end smoke test for a running kanjiad.

    py -3 scripts/smoke.py --base http://192.168.50.20:8600 \
        --user admin --password <initial> --new-password <rotated>

Steps: status -> login -> gate check -> rotate password -> system info -> logout.
Prints one line per step and exits non-zero on the first unexpected response.
"""

from __future__ import annotations

import argparse
import json
import sys
import urllib.error
import urllib.request


def call(base: str, path: str, method: str = "GET", body=None, token: str = ""):
    data = None
    headers = {}
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(base + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=10) as res:
            raw = res.read().decode("utf-8", "replace")
            return res.status, (json.loads(raw) if raw else None)
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", "replace")
        try:
            parsed = json.loads(raw) if raw else None
        except json.JSONDecodeError:
            parsed = {"raw": raw}
        return e.code, parsed


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://192.168.50.20:8600")
    ap.add_argument("--user", default="admin")
    ap.add_argument("--password", required=True, help="current admin password")
    ap.add_argument("--new-password", default="", help="rotate to this password")
    args = ap.parse_args()

    failures = 0

    def check(label, got, want):
        nonlocal failures
        ok = got == want
        if not ok:
            failures += 1
        print(f"[{'ok' if ok else 'FAIL'}] {label}: got {got}, want {want}")

    st, body = call(args.base, "/api/auth/status")
    check("status anon", st, 200)
    print("     ", body)

    st, body = call(args.base, "/api/auth/login", "POST", {"username": args.user, "password": "definitely-wrong"})
    check("login wrong password", st, 401)

    st, body = call(args.base, "/api/auth/login", "POST", {"username": args.user, "password": args.password})
    check("login", st, 200)
    token = (body or {}).get("token", "")
    must_change = bool((body or {}).get("must_change_password"))
    print(f"      token={'yes' if token else 'no'} must_change={must_change}")
    if not token:
        print("no token, aborting")
        return 1

    st, body = call(args.base, "/api/system/info", token=token)
    if must_change:
        check("system info gated", st, 403)
        print("     ", body)
    else:
        check("system info", st, 200)

    if args.new_password:
        st, body = call(args.base, "/api/auth/password", "POST",
                        {"old": args.password, "new": args.new_password}, token)
        check("rotate password", st, 200)
        st, body = call(args.base, "/api/system/info", token=token)
        check("system info after rotation", st, 200)
        print("     ", body)

    st, body = call(args.base, "/api/auth/logout", "POST", None, token)
    check("logout", st, 200)
    st, body = call(args.base, "/api/system/info", token=token)
    check("token revoked", st, 401)

    print("failures:", failures)
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
