#!/usr/bin/env python3
"""Turn a soak sampling CSV into a one-row summary.

Input CSV is what runs/r03/soak.py writes:
    ts,uptime_s,health,cpu_pct,mem_used,mem_pct,pids,worker_loop,...

Usage:
    python3 scripts/soak_summary.py runs/r03/soak-idle.csv docs/audits/round-03/soak-summary.csv

Why a script instead of a hand-written table: a summary typed by hand can claim a
duration the run never reached. This one reports only what is in the file, and says
INCOMPLETE when the samples do not cover the planned window.
"""

from __future__ import annotations

import csv
import statistics
import sys
from datetime import datetime, timezone
from pathlib import Path

PLANNED_SECONDS = 30 * 60


def parse_ts(value: str) -> datetime | None:
    try:
        return datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError:
        return None


def mem_mib(text: str) -> float | None:
    t = text.strip()
    for unit, scale in (("GiB", 1024.0), ("MiB", 1.0), ("KiB", 1 / 1024.0)):
        if t.endswith(unit):
            try:
                return float(t[: -len(unit)]) * scale
            except ValueError:
                return None
    return None


def percentile(values: list[float], pct: float) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    if len(ordered) == 1:
        return ordered[0]
    k = (len(ordered) - 1) * pct
    lo, hi = int(k), min(int(k) + 1, len(ordered) - 1)
    return ordered[lo] + (ordered[hi] - ordered[lo]) * (k - lo)


def main(argv: list[str]) -> int:
    if len(argv) != 3:
        print("usage: soak_summary.py <soak.csv> <summary.csv>", file=sys.stderr)
        return 2
    src, dst = Path(argv[1]), Path(argv[2])
    if not src.exists():
        print(f"soak_summary: {src} not found", file=sys.stderr)
        return 2

    rows = list(csv.DictReader(src.open(encoding="utf-8", newline="")))
    if not rows:
        print("soak_summary: no samples", file=sys.stderr)
        return 2

    stamps = [t for t in (parse_ts(r.get("ts", "")) for r in rows) if t]
    if not stamps:
        print("soak_summary: no parsable timestamps", file=sys.stderr)
        return 2

    start, end = min(stamps), max(stamps)
    window = (end - start).total_seconds()
    gaps = [(b - a).total_seconds() for a, b in zip(sorted(stamps), sorted(stamps)[1:])]
    uptimes = [float(r["uptime_s"]) for r in rows if r.get("uptime_s", "").isdigit()]
    restarts = sum(1 for a, b in zip(uptimes, uptimes[1:]) if b < a)

    def numbers(key: str) -> list[float]:
        out = []
        for r in rows:
            try:
                out.append(float(r[key]))
            except (KeyError, TypeError, ValueError):
                continue
        return out

    cpu = numbers("cpu_pct")
    mem = [m for m in (mem_mib(r.get("mem_used", "")) for r in rows) if m is not None]
    pids = numbers("pids")

    health_ok = sum(1 for r in rows if r.get("health") == "ok")
    loop_true = sum(1 for r in rows if r.get("worker_loop", "").lower() == "true")
    pending = numbers("queue_pending")
    done = numbers("queue_done")

    status = "COMPLETE" if window >= PLANNED_SECONDS * 0.98 else "INCOMPLETE"

    summary = [
        ("samples", len(rows)),
        ("start", start.astimezone(timezone.utc).isoformat(timespec="seconds")),
        ("end", end.astimezone(timezone.utc).isoformat(timespec="seconds")),
        ("window_seconds", round(window)),
        ("planned_seconds", PLANNED_SECONDS),
        ("status", status),
        ("sample_interval_median_s", round(statistics.median(gaps), 1) if gaps else ""),
        ("sample_interval_max_s", round(max(gaps), 1) if gaps else ""),
        ("missing_samples", sum(1 for g in gaps if g > 90)),
        ("restarts", restarts),
        ("health_ok", health_ok),
        ("health_ratio", round(health_ok / len(rows), 4)),
        ("worker_loop_true", loop_true),
        ("cpu_avg_pct", round(statistics.fmean(cpu), 2) if cpu else ""),
        ("cpu_max_pct", round(max(cpu), 2) if cpu else ""),
        ("rss_avg_mib", round(statistics.fmean(mem), 1) if mem else ""),
        ("rss_min_mib", round(min(mem), 1) if mem else ""),
        ("rss_max_mib", round(max(mem), 1) if mem else ""),
        ("rss_last_mib", round(mem[-1], 1) if mem else ""),
        ("pids_min", int(min(pids)) if pids else ""),
        ("pids_max", int(max(pids)) if pids else ""),
        ("queue_pending_max", int(max(pending)) if pending else ""),
        ("queue_done_max", int(max(done)) if done else ""),
    ]

    dst.parent.mkdir(parents=True, exist_ok=True)
    with dst.open("w", encoding="utf-8", newline="") as fh:
        writer = csv.writer(fh)
        writer.writerow(["metric", "value"])
        writer.writerows(summary)

    for key, value in summary:
        print(f"{key}={value}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
