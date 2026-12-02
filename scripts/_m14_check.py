#!/usr/bin/env python3
"""M14 acceptance: schedules (CRUD + validation + active window) and per-type retention."""
import json
import os
import sys
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ.get("KANJIA_PASS", "")


def call(method, path, body=None, token=None, raw=False):
    data = None
    headers = {}
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            payload = r.read()
            if raw:
                return r.status, payload
            return r.status, json.loads(payload or b"{}")
    except urllib.error.HTTPError as e:
        payload = e.read()
        try:
            return e.code, json.loads(payload or b"{}")
        except Exception:
            return e.code, {"raw": payload[:200].decode("utf-8", "ignore")}


fails = []


def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + (f"  {detail}" if detail else ""))
    if not ok:
        fails.append(name)


if not PASS:
    print("set KANJIA_PASS")
    sys.exit(2)

st, res = call("POST", "/api/auth/login", {"username": "admin", "password": PASS})
check("login", st == 200 and res.get("token"), f"status={st}")
tok = res.get("token", "")

# ---- schedules ----
st, res = call("GET", "/api/schedules", token=tok)
check("schedule list", st == 200 and isinstance(res.get("schedules"), list), f"n={len(res.get('schedules') or [])}")

st, res = call("GET", "/api/cameras", token=tok)
lenses = [l for c in (res.get("cameras") or []) for l in (c.get("lenses") or [])]
first_lens = lenses[0]["id"] if lenses else ""
check("lenses available", bool(first_lens), f"n={len(lenses)}")

payload = {"name": "验收夜间", "enabled": True, "days": 127, "start_min": 22 * 60, "end_min": 6 * 60,
           "lens_id": first_lens, "motion": True, "ai": False, "notify": False}
st, res = call("POST", "/api/schedules", payload, token=tok)
sc = res.get("schedule") or {}
check("schedule create", st == 200 and sc.get("id"), f"status={st} id={sc.get('id')}")
sid = sc.get("id")

st, res = call("GET", "/api/schedules/now", token=tok)
plans = res.get("plans") or []
check("schedule now", st == 200 and any(p.get("id") == sid for p in plans), f"plans={len(plans)}")

st, res = call("GET", "/api/schedules", token=tok)
check("schedule listed", any(x.get("id") == sid for x in (res.get("schedules") or [])))

# validation
st, res = call("POST", "/api/schedules", {"name": "  ", "days": 127, "start_min": 600, "end_min": 700}, token=tok)
check("empty name rejected", st == 400, f"status={st} code={res.get('code')}")

st, res = call("POST", "/api/schedules", {"name": "bad", "days": 0, "start_min": 600, "end_min": 700}, token=tok)
check("empty days rejected", st == 400, f"status={st}")

st, res = call("POST", "/api/schedules", {"name": "same", "days": 1, "start_min": 600, "end_min": 600}, token=tok)
check("equal window rejected", st == 400, f"status={st}")
fields = json.dumps(res.get("fields") or res, ensure_ascii=False)
check("rejection names field", "end_min" in fields or "days" in fields, fields[:120])

st, res = call("PATCH", f"/api/schedules/{sid}", {"enabled": False}, token=tok)
check("schedule disable", st == 200 and (res.get("schedule") or {}).get("enabled") is False, f"status={st}")

st, res = call("PATCH", "/api/schedules/999999", {"enabled": True}, token=tok)
check("missing schedule 404", st == 404, f"status={st}")

# ---- per-type retention ----
st, res = call("GET", "/api/settings", token=tok)
before = (res.get("settings") or res).get("event_retain_by_type") or {}
st, res = call("PUT", "/api/settings", {"event_retain_by_type": {"person": 30, "vehicle": 7}}, token=tok)
after = (res.get("settings") or {}).get("event_retain_by_type") or {}
check("retention saved", st == 200 and after.get("person") == 30 and after.get("vehicle") == 7, json.dumps(after))
check("retention changed reported", "event_retain_by_type" in (res.get("changed") or {}), json.dumps(res.get("changed") or {})[:120])

st, res = call("PUT", "/api/settings", {"event_retain_by_type": {"person": 99999}}, token=tok)
check("retention range rejected", st == 400, f"status={st}")

st, res = call("PUT", "/api/settings", {"event_retain_by_type": before}, token=tok)
check("retention restored", st == 200, json.dumps((res.get("settings") or {}).get("event_retain_by_type") or {}))

# ---- cleanup ----
st, res = call("DELETE", f"/api/schedules/{sid}", token=tok)
check("schedule delete", st == 200, f"status={st}")
st, res = call("GET", "/api/schedules", token=tok)
check("schedule gone", not any(x.get("id") == sid for x in (res.get("schedules") or [])))

print()
print("all M14 checks passed" if not fails else f"failures: {fails}")
sys.exit(0 if not fails else 1)
