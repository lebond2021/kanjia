#!/usr/bin/env python3
"""Prove a lens really stopped recording / detecting after the UI toggles.

Samples twice (default 90 s apart) and prints per-lens deltas: segments whose
start_ms is after the baseline, newest segment age, motion frame counter and
event counter. A lens with record=false must not start a new segment after the
baseline; detect=false must not advance its motion frame counter.
"""
import json
import os
import sys
import time
import urllib.parse
import urllib.request

BASE = os.environ.get("KANJIA_URL", "http://192.168.50.20:8600").rstrip("/")
PASS = os.environ.get("KANJIA_PASS", "")
WAIT = int(sys.argv[1]) if len(sys.argv) > 1 else 90


def rq(path, body=None, token=""):
    req = urllib.request.Request(
        BASE + path,
        data=json.dumps(body).encode() if body is not None else None,
        method="POST" if body is not None else "GET",
    )
    if body is not None:
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=30) as r:
        raw = r.read()
    return json.loads(raw or b"{}")


def login():
    return rq("/api/auth/login", {"username": "admin", "password": PASS})["token"]


def sample(token):
    now = int(time.time() * 1000)
    out = {}
    info = rq("/api/system/info", token=token)
    motion = {m["lens"]: m for m in info.get("motion") or []}
    for cam in rq("/api/cameras", token=token)["cameras"]:
        for l in cam["lenses"]:
            q = urllib.parse.quote(l["id"], safe="")
            segs = rq("/api/recordings?lens=%s&from=%d&to=%d&limit=200" % (q, now - 1800000, now), token=token)
            segs = segs.get("segments") or []
            m = motion.get(l["id"]) or {}
            out[l["id"]] = {
                "record": l["record"],
                "detect": l["detect"],
                "starts": sorted(s["start_ms"] for s in segs),
                "newest_end": max((s["end_ms"] for s in segs), default=0),
                "frames": m.get("frames"),
                "events": m.get("events"),
            }
    return out, now


def main():
    token = login()
    first, t0 = sample(token)
    print("baseline at", time.strftime("%H:%M:%S", time.localtime(t0 / 1000)))
    for k, v in first.items():
        print("  ", k, "record=%s detect=%s segs30m=%d frames=%s"
              % (v["record"], v["detect"], len(v["starts"]), v["frames"]))
    print("waiting %ds ..." % WAIT)
    time.sleep(WAIT)
    second, t1 = sample(token)
    print("after %ds at %s" % (WAIT, time.strftime("%H:%M:%S", time.localtime(t1 / 1000))))
    bad = []
    for k, a in first.items():
        b = second[k]
        started_after = [s for s in b["starts"] if s > t0]
        frames_delta = None if b["frames"] is None else b["frames"] - (a["frames"] or 0)
        print("  ", k, "record=%s detect=%s" % (b["record"], b["detect"]),
              "| segments started after baseline:", len(started_after),
              "| newest end:", time.strftime("%H:%M:%S", time.localtime(b["newest_end"] / 1000)) if b["newest_end"] else "-",
              "| frames delta:", frames_delta)
        if not b["record"] and started_after:
            bad.append("%s still recording: %d new segment(s) after baseline" % (k, len(started_after)))
        if not b["detect"] and frames_delta:
            bad.append("%s still decoding for detection: +%d frames" % (k, frames_delta))
    print()
    if bad:
        print("PROBLEM:")
        for x in bad:
            print("  -", x)
        sys.exit(1)
    print("ok: every lens with record=false stopped writing, detect=false stopped decoding")


if __name__ == "__main__":
    main()
