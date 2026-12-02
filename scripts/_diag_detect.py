#!/usr/bin/env python3
"""Why are today's detections missing? Read-only snapshot of every switch in
the chain: global settings → camera overrides → lens overrides → plans, plus
what actually landed in the events table today."""
import collections
import datetime as dt
import json
import os
import urllib.request

BASE = os.environ.get("KANJIA_URL", "http://192.168.50.20:8600")
USER = os.environ.get("KANJIA_USER", "admin")
PASS = os.environ["KANJIA_PASS"]

TOK = None


def call(path, method="GET", body=None, timeout=60):
    data = None if body is None else json.dumps(body).encode()
    h = {"Content-Type": "application/json"}
    if TOK:
        h["Authorization"] = "Bearer " + TOK
    req = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    raw = urllib.request.urlopen(req, timeout=timeout).read()
    return json.loads(raw) if raw else {}


def login():
    global TOK
    r = call("/api/auth/login", "POST", {"username": USER, "password": PASS})
    TOK = r["token"]


def main():
    login()
    now = dt.datetime.now()
    midnight = now.replace(hour=0, minute=0, second=0, microsecond=0)
    from_ms = int(midnight.timestamp() * 1000)
    to_ms = int(now.timestamp() * 1000)

    info = call("/api/system/info")
    print("== info ==")
    print(json.dumps({
        "ai": info.get("ai"),
        "motion": [{k: m.get(k) for k in ("lens_id", "frames", "enabled", "ai", "last_ms")}
                   for m in info.get("motion") or []],
        "recording": info.get("recording"),
        "uptime_s": info.get("uptime_s"),
    }, ensure_ascii=False))

    st = call("/api/settings")
    ai = st.get("ai") or {}
    mo = st.get("motion") or {}
    print("== settings ==")
    print(json.dumps({
        "ai_enabled": ai.get("enabled"), "classes": ai.get("classes"),
        "confidence": ai.get("confidence"), "interval_ms": ai.get("interval_ms"),
        "keep_unknown": ai.get("keep_unknown"),
        "motion_enabled": mo.get("enabled"), "threshold": mo.get("threshold"),
        "cooldown_sec": mo.get("cooldown_sec"),
        "retain_days": st.get("retain_days"),
        "event_retain_by_type": st.get("event_retain_by_type"),
        "face_enabled": st.get("face_enabled"),
    }, ensure_ascii=False))

    cams = call("/api/cameras")
    print("== cameras ==")
    for c in cams.get("cameras") or []:
        print(json.dumps({
            "cam": c.get("name"), "id": c.get("id"), "enabled": c.get("enabled"),
            "detect": (c.get("settings") or {}).get("detect"),
            "lenses": [{"id": l.get("id"), "name": l.get("name"), "enabled": l.get("enabled"),
                        "detect": l.get("detect"), "record": l.get("record")}
                       for l in c.get("lenses") or []],
        }, ensure_ascii=False))

    nowp = call("/api/schedules/now")
    print("== plans ==")
    print(json.dumps(nowp, ensure_ascii=False)[:800])

    ev = call(f"/api/events?from={from_ms}&to={to_ms}&limit=500")
    items = ev.get("events") or []
    by_type = collections.Counter(e.get("type") for e in items)
    by_hour = collections.Counter(dt.datetime.fromtimestamp(e["start_ms"] / 1000).strftime("%H")
                                  for e in items)
    print("== events today ==")
    print(json.dumps({
        "total": ev.get("total"), "fetched": len(items),
        "by_type": dict(by_type), "by_hour": dict(sorted(by_hour.items())),
        "first": items[-1]["start_ms"] if items else None,
        "last": items[0]["start_ms"] if items else None,
        "sample": [{k: e.get(k) for k in ("id", "type", "score", "lens_id", "start_ms")} for e in items[:3]],
    }, ensure_ascii=False))

    det = call(f"/api/detections?from={from_ms}&to={to_ms}&bucket=1h&limit=10")
    print("== detections api ==")
    print(json.dumps({"total": det.get("total"), "points": len(det.get("points") or []),
                      "types": det.get("types")}, ensure_ascii=False))

    faces = call("/api/faces/status")
    print("== faces ==", json.dumps({k: faces.get(k) for k in ("enabled", "ready", "persons", "faces", "error")},
                                    ensure_ascii=False))


if __name__ == "__main__":
    main()
