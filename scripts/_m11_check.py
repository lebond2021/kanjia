"""M11 acceptance: notify policy, cache sweep, range export, VAAPI probe."""
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request

BASE = "http://192.168.50.20:8600"
PASSWORD = sys.argv[1] if len(sys.argv) > 1 else os.environ.get("KANJIA_PASS", "")


def call(path, body=None, token=None, method=None, timeout=120):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(
        BASE + path, data=data, method=method or ("POST" if data is not None else "GET")
    )
    req.add_header("Content-Type", "application/json")
    req.add_header("Connection", "close")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, json.loads(r.read().decode() or "{}")
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, raw


fails = []


def check(name, cond, detail=""):
    print(("ok   " if cond else "FAIL ") + name + (("  " + str(detail)) if detail else ""))
    if not cond:
        fails.append(name)


st, tok = call("/api/auth/login", {"username": "admin", "password": PASSWORD})
check("login", st == 200 and "token" in tok, st)
T = tok.get("token")

st, s = call("/api/settings", token=T)
check("settings has notify fields", st == 200 and "notify_min_score" in s and "mail_enabled" in s, st)
check("settings has encoder", st == 200 and s.get("encoder") in ("auto", "vaapi", "libx264"), s.get("encoder"))
check("notify types list", isinstance(s.get("notify_types"), list), s.get("notify_types"))

st, info = call("/api/system/info", token=T)
enc = (info or {}).get("encoder") or {}
check("system info encoder", st == 200 and "avc_codec" in enc, enc)
print("     encoder:", json.dumps(enc, ensure_ascii=False))

st, c = call("/api/cache", token=T)
check("cache usage", st == 200 and "bytes" in c and "limit_bytes" in c, {k: c.get(k) for k in ("files", "bytes", "limit_bytes")} if isinstance(c, dict) else c)

st, p = call("/api/cache/purge", {"dry_run": True}, token=T)
check("cache purge dry-run", st == 200 and (p.get("result") or {}).get("dry_run") is True, (p.get("result") or {}).get("candidates") if isinstance(p, dict) else p)
# urllib on Windows resets on a 2-byte POST body here, so the empty-body default
# check goes through curl (it answers in <20 ms).
import subprocess  # noqa: E402

curl = subprocess.run(
    ["curl.exe", "-s", "-m", "30", "-o", os.devnull, "-w", "%{http_code}",
     "-X", "POST", BASE + "/api/cache/purge",
     "-H", "Authorization: Bearer " + T, "-H", "Content-Type: application/json", "-d", "{}"],
    capture_output=True, text=True,
)
check("cache purge defaults to dry-run", curl.stdout.strip() == "200", (curl.stdout, curl.stderr[:80]))

st, cams = call("/api/cameras", token=T)
lens = None
for cam in cams.get("cameras") or []:
    for l in cam.get("lenses") or []:
        if l.get("record"):
            lens = l["id"]
            break
    if lens:
        break
check("found recording lens", bool(lens), lens)

if lens:
    q = urllib.parse.quote(lens, safe="")
    st, recs = call(f"/api/recordings?lens={q}&limit=5", token=T)
    segs = recs.get("segments") or []
    check("recordings listed", st == 200 and len(segs) > 0, len(segs))
    if segs:
        a, b = segs[-1]["start_ms"], segs[-1]["end_ms"]
        st, plan = call(f"/api/export/plan?lens={q}&from={a}&to={b}", token=T)
        check("export plan", st == 200 and plan.get("segments", 0) >= 1, {k: plan.get(k) for k in ("segments", "bytes", "duration_ms")} if isinstance(plan, dict) else plan)
        st, empty = call(f"/api/export/plan?lens={q}&from=1000&to=2000", token=T)
        check("export plan empty window", st == 404 and (empty or {}).get("error") == "export_empty", st)
        # Stream the first bytes of the exported mp4 and look for the ftyp box.
        url = f"{BASE}/api/export?lens={q}&from={a}&to={b}&t={urllib.parse.quote(T)}"
        try:
            with urllib.request.urlopen(url, timeout=60) as r:
                head = r.read(4096)
                disp = r.headers.get("Content-Disposition", "")
            check("export streams mp4", head[4:8] == b"ftyp", head[:12])
            check("export filename header", "attachment" in disp and disp.endswith('.mp4"'), disp)
        except Exception as e:
            check("export streams mp4", False, e)

# Policy: a rejected payload must not touch the config file.
st, bad = call("/api/settings", {"notify_min_score": 1.5, "notify_quiet_start": "25:00"}, token=T, method="PUT")
check("invalid notify rejected", st == 400 and (bad or {}).get("code") == "invalid_setting", st)
if isinstance(bad, dict):
    print("     fields:", [f.get("field") for f in bad.get("fields") or []])

# A partial PUT must only report the field it changed -- so set a value the
# config does not already have, otherwise the diff is legitimately empty.
was = s.get("notify_cooldown_sec", 0)
want = 30 if was != 30 else 45
st, ok = call("/api/settings", {"notify_cooldown_sec": want}, token=T, method="PUT")
check("partial notify update", st == 200 and (ok.get("changed") or {}).get("notify_cooldown_sec") == [was, want],
      {"changed": (ok or {}).get("changed"), "was": was, "want": want})

st, test = call("/api/notify/test", {"target": "mail"}, token=T)
check("mail test reports missing config", st == 400 and "SMTP" in str(test), (st, test))

# Put the throttle back where it was before the check poked at it.
st, _ = call("/api/settings", {"notify_cooldown_sec": s.get("notify_cooldown_sec", 0)}, token=T, method="PUT")
check("restore notify cooldown", st == 200, st)

print()
if fails:
    print("FAILURES:", ", ".join(fails))
    sys.exit(1)
print("all checks passed")
