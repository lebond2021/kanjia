"""Measure the numbers the A-plan optimisations are supposed to move.

Usage:
  set KANJIA_PASS=...        # admin password
  py -3 scripts/_perf.py --out runs/perf/baseline.json

Everything is read-only: it logs in, samples a few endpoints and streams the
first bytes of a live view, then prints a JSON summary.
"""
import argparse
import json
import os
import statistics
import sys
import time
import urllib.parse
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
USER = os.environ.get("KANJIA_USER", "admin")
PASS = os.environ.get("KANJIA_PASS", "")
if not PASS and os.environ.get("KANJIA_PASS_FILE"):
    with open(os.environ["KANJIA_PASS_FILE"], encoding="utf-8") as _fh:
        PASS = _fh.read().strip()


def request(path, token=None, data=None, method="GET", timeout=20):
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return r.status, r.read()


def timed(path, token, runs=5):
    out = []
    for _ in range(runs):
        t0 = time.perf_counter()
        request(path, token)
        out.append((time.perf_counter() - t0) * 1000)
    return {
        "runs": runs,
        "median_ms": round(statistics.median(out), 1),
        "min_ms": round(min(out), 1),
        "max_ms": round(max(out), 1),
    }


def timed_first_byte(path, token, runs=5, timeout=15):
    """Time until the first byte arrives, then hang up (preview streams chunked)."""
    out = []
    for _ in range(runs):
        req = urllib.request.Request(BASE + path)
        req.add_header("Authorization", "Bearer " + token)
        t0 = time.perf_counter()
        r = urllib.request.urlopen(req, timeout=timeout)
        r.read(1)
        out.append((time.perf_counter() - t0) * 1000)
        r.close()
    return {
        "runs": runs,
        "median_ms": round(statistics.median(out), 1),
        "min_ms": round(min(out), 1),
        "max_ms": round(max(out), 1),
    }


def first_moof(path, token, limit_bytes=2_000_000, timeout=20):
    """Time to first byte and to the first moof box in the live fMP4 stream."""
    req = urllib.request.Request(BASE + path)
    req.add_header("Authorization", "Bearer " + token)
    t0 = time.perf_counter()
    with urllib.request.urlopen(req, timeout=timeout) as r:
        first = None
        buf = b""
        while len(buf) < limit_bytes:
            chunk = r.read(65536)
            if not chunk:
                break
            if first is None:
                first = (time.perf_counter() - t0) * 1000
            buf += chunk
            idx = buf.find(b"moof")
            if idx >= 0:
                return {
                    "first_byte_ms": round(first, 1),
                    "first_moof_ms": round((time.perf_counter() - t0) * 1000, 1),
                    "bytes_to_moof": idx,
                }
    return {"first_byte_ms": round(first, 1) if first else None, "first_moof_ms": None}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default="runs/perf/measure.json")
    ap.add_argument("--label", default="")
    ap.add_argument("--skip-live", action="store_true", help="skip live stream timing")
    args = ap.parse_args()

    status, body = request("/api/auth/login", data=json.dumps(
        {"username": USER, "password": PASS}).encode(), method="POST")
    if status != 200:
        sys.exit("login failed: %s" % body[:200])
    token = json.loads(body)["token"]

    _, info = request("/api/system/info", token)
    info = json.loads(info)
    _, cams = request("/api/cameras", token)
    cams = json.loads(cams)

    lenses = []
    for cam in cams.get("cameras", []):
        for lens in cam.get("lenses", []):
            lenses.append((cam.get("id", ""), lens))

    now_ms = int(time.time() * 1000)
    day_ms = 24 * 3600 * 1000
    det_path = "/api/detections?from=%d&to=%d&bucket=5m&limit=50" % (now_ms - day_ms, now_ms)
    first_lens = urllib.parse.quote(lenses[0][1].get("id", ""), safe="") if lenses else ""
    result = {
        "label": args.label,
        "at": time.strftime("%Y-%m-%dT%H:%M:%S"),
        "system": {k: info.get(k) for k in ("uptime_s", "goroutines", "heap_mb", "version")},
        "motion": info.get("motion"),
        "latency": {
            "events_50": timed("/api/events?limit=50", token),
            "detections": timed(det_path, token),
            "system_info": timed("/api/system/info", token),
            "preview": timed_first_byte("/api/preview?lens=" + first_lens, token, 5),
        },
        "live": [],
    }
    for _, lens in ([] if args.skip_live else lenses[:3]):
        lid = lens.get("id")
        if not lid:
            continue
        try:
            m = first_moof("/api/live/" + urllib.parse.quote(lid, safe=""), token)
            m["lens"] = lid
            result["live"].append(m)
        except Exception as exc:  # noqa: BLE001 - report, keep going
            result["live"].append({"lens": lid, "error": str(exc)})

    os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as fh:
        json.dump(result, fh, indent=2, ensure_ascii=False)
    print(json.dumps(result, indent=2, ensure_ascii=False))


if __name__ == "__main__":
    main()
