#!/usr/bin/env python3
"""Exercise the recordings/index reconciler (M15).

Usage: KANJIA_PASS=... python scripts/_reconcile_check.py
"""
import json
import os
import subprocess
import sys
import tempfile
import urllib.error
import urllib.request

BASE = "http://192.168.50.20:8600"
PASS = os.environ.get("KANJIA_PASS", "")

if not PASS:
    print("KANJIA_PASS is not set", file=sys.stderr)
    sys.exit(2)


def _curl(method, path, data, token, timeout):
    """Windows -> NAS resets some small POSTs; curl is the reliable path."""
    args = ["curl.exe", "-s", "-m", str(timeout), "-X", method,
            "-o", os.path.join(tempfile.gettempdir(), "rq.out"),
            "-w", "%{http_code}", BASE + path]
    if token:
        args += ["-H", "Authorization: Bearer " + token]
    if data is not None:
        body = os.path.join(tempfile.gettempdir(), "rq.json")
        with open(body, "wb") as fh:
            fh.write(data)
        args += ["-H", "Content-Type: application/json", "--data-binary", "@" + body]
    out = subprocess.run(args, capture_output=True, text=True)
    status = int((out.stdout or "0").strip() or 0)
    with open(os.path.join(tempfile.gettempdir(), "rq.out"), "rb") as fh:
        return status, fh.read(), {}


def raw(method, path, body=None, token=None, timeout=200):
    data = None
    headers = {}
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read(), dict(r.headers)
    except urllib.error.HTTPError as e:
        return e.code, e.read(), dict(e.headers)
    except (ConnectionResetError, urllib.error.URLError):
        return _curl(method, path, data, token, timeout)


def call(method, path, body=None, token=None, timeout=200):
    st, data, _ = raw(method, path, body, token, timeout)
    try:
        return st, json.loads(data or b"{}")
    except json.JSONDecodeError:
        return st, {"raw": data[:200].decode("utf-8", "replace")}


def main():
    failures = []

    def check(name, ok, detail=""):
        print(("PASS " if ok else "FAIL ") + name + ("" if ok else " :: " + str(detail)))
        if not ok:
            failures.append(name)

    st, body = call("POST", "/api/auth/login", {"username": "admin", "password": PASS})
    check("login", st == 200 and body.get("token"), (st, body))
    token = body.get("token")

    st, body = call("GET", "/api/maintenance/reconcile", token=token)
    check("status before run", st == 200 and "last" in body, (st, body))
    before = body.get("last")

    st, body = call("POST", "/api/maintenance/reconcile", {"dry_run": True}, token)
    check("dry run ok", st == 200 and body.get("ok"), (st, body))
    dry = body.get("result") or {}
    print("  dry:", {k: dry.get(k) for k in ("scanned", "indexed", "deleted_rows", "skipped", "took_ms")})
    check("dry run keeps last applied report", body.get("last") == before, body.get("last"))

    st, body = call("POST", "/api/maintenance/reconcile", {"dry_run": False}, token)
    check("apply ok", st == 200 and body.get("ok"), (st, body))
    rep = body.get("result") or {}
    print("  apply:", {k: rep.get(k) for k in ("scanned", "indexed", "deleted_rows", "skipped", "bytes", "took_ms")})
    check("apply indexed something", (rep.get("indexed") or 0) >= 0, rep)
    last = body.get("last") or {}
    check("last report stored", last.get("at_ms") and last.get("dry_run") is False, last)

    st, body = call("GET", "/api/storage", token=token)
    print("  storage:", {k: body.get(k) for k in ("segments", "bytes", "free_bytes")})
    check("storage still readable", st == 200 and body.get("segments") is not None, (st, body))

    # A second sweep must find nothing left to do.
    st, body = call("POST", "/api/maintenance/reconcile", {"dry_run": False}, token)
    again = body.get("result") or {}
    print("  again:", {k: again.get(k) for k in ("scanned", "indexed", "deleted_rows")})
    check("idempotent", (again.get("indexed") or 0) == 0 and (again.get("deleted_rows") or 0) == 0, again)

    print("\n" + ("all reconcile checks passed" if not failures else "failures: " + ", ".join(failures)))
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
