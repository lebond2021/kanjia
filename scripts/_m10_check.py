"""M10 acceptance: new endpoints and validation behave on the live NAS."""
import json
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = "http://192.168.50.20:8600"
PASSWORD = sys.argv[1] if len(sys.argv) > 1 else ""


def call(path, body=None, token=None, method=None, timeout=30):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(
        BASE + path, data=data, method=method or ("POST" if data is not None else "GET")
    )
    req.add_header("Content-Type", "application/json")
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
new_keys = ["recordings_dir", "cache_dir", "cache_limit_gb", "live_height", "live_codec",
            "playback_height", "hls_segment_sec", "hls_list_size", "hls_idle_sec",
            "rtsp_enabled", "rtsp_addr", "ai_event_gap_sec", "ai_classes", "data_dir"]
missing = [k for k in new_keys if k not in s]
check("settings has new keys", not missing, missing or "")
check("settings motion on", s.get("motion_enabled") is True, s.get("motion_enabled"))
check("settings ai on", s.get("ai_enabled") is True, s.get("ai_enabled"))

st, ai = call("/api/ai/status", token=T)
check("ai ready", ai.get("ready") is True and not ai.get("error"), {k: ai.get(k) for k in ("ready", "error", "runtime")})
check("ai lib+model", ai.get("lib_ready") and ai.get("model_ready"), [ai.get("lib_ready"), ai.get("model_ready")])

st, cams = call("/api/cameras", token=T)
lens = (cams.get("cameras") or [{}])[0].get("lenses", [{}])[0].get("id")
check("lens id", bool(lens), lens)
lensq = urllib.parse.quote(lens or "", safe="")

st, t1 = call("/api/ai/test", {"lens": lens}, T)
check("ai test", st == 200 and t1.get("ok"), (st, t1 if st != 200 else {"ms": t1.get("ms"), "count": t1.get("count"), "thumb": bool(t1.get("thumb"))}))

st, stg = call("/api/storage", token=T)
rec = stg.get("recordings") or {}
check("storage totals", (rec.get("total_bytes") or 0) > 0 and (rec.get("free_bytes") or 0) > 0, rec)
check("storage lenses", len(stg.get("lenses") or []) >= 1, len(stg.get("lenses") or []))
check("storage per_day", (stg.get("bytes") or 0) > 0, stg.get("bytes"))

st, chk = call("/api/storage/check", {"path": "/vol5/1000/kanjia/data/recordings"}, T)
check("path check ok", st == 200 and chk.get("ok") is True, chk)
st, chk2 = call("/api/storage/check", {"path": "relative/dir"}, T)
check("path check rejects relative", st == 200 and chk2.get("ok") is False, chk2.get("message"))

st, bad = call("/api/settings", {"water_percent": 10, "motion_threshold": 0.9}, T, method="PUT")
check("invalid settings 400", st == 400 and bad.get("code") == "invalid_setting", (st, bad))
if st == 400:
    fields = {f["field"] for f in bad.get("fields", [])}
    check("names offenders", {"water_percent", "motion_threshold"} <= fields, fields)

st, keep = call("/api/settings", token=T)
check("bad PUT changed nothing", keep.get("retain_days") == s.get("retain_days") and keep.get("water_percent") == s.get("water_percent"), keep.get("water_percent"))

st, r = call("/api/settings", {"live_height": 720}, T, method="PUT")
check("partial PUT ok", st == 200 and r.get("restart_needed") is True, st)
if st == 200:
    check("diff reports only what changed", all(k == "live_height" for k in (r.get("changed") or {})), r.get("changed"))
time.sleep(6)

st, ls = call(f"/api/lenses/{lensq}/settings", token=T)
check("lens settings", st == 200 and "effective" in ls, (st, ls.get("effective")))
st, lp = call(f"/api/lenses/{lensq}/settings", {"exclude": [], "motion": {"threshold": 0.15}, "ai": {"enabled": True}}, T, method="PUT")
check("lens settings put", st == 200, st)
time.sleep(1)
st, ls2 = call(f"/api/lenses/{lensq}/settings", token=T)
check("lens override persisted", (ls2.get("settings", {}).get("motion") or {}).get("threshold") == 0.15, ls2.get("settings"))

st, info = call("/api/system/info", token=T)
print("info counts:", json.dumps(info.get("counts"), ensure_ascii=False))
print("events now:", (info.get("counts") or {}).get("events"))
print("FAILURES:", fails)
sys.exit(1 if fails else 0)
