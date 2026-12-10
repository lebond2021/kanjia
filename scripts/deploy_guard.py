#!/usr/bin/env python3
"""Pre- and post-deploy checks for a production Kanjia host.

Why this exists: the first v0.36.0 image started against an empty database
because `KANJIA_DATA_DIR` in the image overrode `data_dir` in config.yaml. The
container was "healthy" the whole time. `docker ps` cannot tell the difference
between "recording the yard" and "recording nothing into a fresh database", so
the check has to look at the data, not the container.

Usage (credentials come from KANJIA_HOST / KANJIA_USER / KANJIA_SSH_PASS):

    python3 scripts/deploy_guard.py pre  --config /vol5/1000/kanjia/config.yaml
    python3 scripts/deploy_guard.py post --expect-version v0.36.3 --baseline /tmp/baseline.json

`pre` writes a baseline JSON that `post` compares against. Every check prints
PASS / FAIL / WARN with the value it saw; the exit code is 1 if anything FAILed,
so a deploy script can stop instead of discovering the problem a day later.

Nothing here writes to the recording files or the database. The only write is
the optional `VACUUM INTO` backup taken by `pre`, which is a new file by design.
"""
from __future__ import annotations

import argparse
import base64
import json
import os
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from _ssh import connect, exec_sudo  # noqa: E402

CONTAINER = "kanjia"

# Read-only database probe. It is shipped to the host base64-encoded so quoting
# never has to survive two shells.
DB_PROBE = r'''
import json, os, sqlite3, sys
db = sys.argv[1]
out = {"exists": os.path.exists(db), "integrity": "", "error": ""}
if not out["exists"]:
    print(json.dumps(out)); raise SystemExit
try:
    c = sqlite3.connect("file:%s?mode=ro" % db, uri=True, timeout=10)
    tables = {r[0] for r in c.execute("SELECT name FROM sqlite_master WHERE type='table'")}
    out["tables"] = sorted(tables)
    out["integrity"] = c.execute("PRAGMA quick_check").fetchone()[0]
    for t, key in (("cameras","cameras"),("lenses","lenses"),("segments","segments"),
                   ("events","events"),("persons","persons"),("faces","faces"),
                   ("face_labels","labels")):
        if t in tables:
            out[key] = c.execute("SELECT COUNT(*) FROM %s" % t).fetchone()[0]
    if "storage_identity" in tables:
        row = c.execute("SELECT root, source, fstype FROM storage_identity LIMIT 1").fetchone()
        out["storage_identity"] = {"root": row[0], "source": row[1], "fstype": row[2]} if row else None
    if "segments" in tables:
        out["last_segment_end_ms"] = c.execute("SELECT MAX(end_ms) FROM segments").fetchone()[0] or 0
        # Per lens, not just the site maximum: one lens can stop while the newest
        # row on the box still belongs to a healthy neighbour.
        out["lens_last_end_ms"] = {
            r[0]: r[1] for r in c.execute(
                "SELECT lens_id, MAX(end_ms) FROM segments GROUP BY lens_id")}
    if "lenses" in tables:
        out["should_record"] = [
            {"lens": r[0], "camera": r[1], "record": r[2], "enabled": r[3]}
            for r in c.execute("SELECT id, camera_id, record, enabled FROM lenses")]
except Exception as exc:  # a probe must never mask the real state
    out["error"] = "%s: %s" % (type(exc).__name__, exc)
print(json.dumps(out))
'''


class Guard:
    def __init__(self, host: str, user: str, password: str, config: str):
        self.host = host
        self.user = user
        self.password = password
        self.config = config
        self.ssh = connect(host, user, password)
        self.failures: list[str] = []

    def sh(self, cmd: str, timeout: int = 120) -> tuple[int, str]:
        # _ssh.exec_sudo gives us streams, not an exit status; ask for it
        # explicitly so a failed check cannot look like an empty result.
        out, err = exec_sudo(self.ssh, self.password, cmd + '; echo "RC=$?"', timeout=timeout)
        text = (out or b"").decode("utf-8", "replace") + (err or b"").decode("utf-8", "replace")
        rc = 0
        lines = text.strip().splitlines()
        for i, line in enumerate(lines):
            if line.startswith("RC="):
                try:
                    rc = int(line[3:].strip() or "0")
                except ValueError:
                    rc = 1
                del lines[i]
                break
        return rc, "\n".join(lines).strip()

    def docker(self, cmd: str) -> tuple[int, str]:
        return self.sh("docker " + cmd)

    def json_probe(self, db: str) -> dict:
        blob = base64.b64encode(DB_PROBE.encode()).decode()
        code, out = self.sh(
            "echo %s | base64 -d > /tmp/kj_guard_db.py && python3 /tmp/kj_guard_db.py %s"
            % (blob, db), timeout=120)
        line = out.splitlines()[-1] if out else ""
        try:
            return json.loads(line)
        except Exception:
            return {"error": "probe failed: code=%d out=%s" % (code, out[-200:])}

    def check(self, name: str, ok: bool, value: str, warn: bool = False) -> None:
        tag = "PASS" if ok else ("WARN" if warn else "FAIL")
        print("%-4s %-38s %s" % (tag, name, value))
        if not ok and not warn:
            self.failures.append(name)


def config_data_dir(guard: Guard) -> str:
    code, out = guard.sh("grep -E '^data_dir:' %s | head -1" % guard.config)
    if code != 0 or ":" not in out:
        return ""
    return out.split(":", 1)[1].strip()


def check_stray_instances(guard: Guard, managed: str) -> None:
    """Report Kanjia containers nobody is managing.

    A hand-started container outlives the reason it was started: one diagnostic
    run that forgot `--entrypoint` kept a second daemon alive for three days on
    its own network namespace. Names are not a reliable signal - that container
    was called `distracted_nobel` and used the kanjia image - so the test is the
    image name or a kanjiad command line, minus the compose-managed container.
    """
    code, out = guard.docker("ps -a --format '{{.Names}}|{{.Image}}|{{.Status}}|{{.Command}}'")
    if code != 0:
        guard.check("stray kanjia containers", True, "docker ps unavailable", warn=True)
        return
    running, stopped = [], []
    for line in out.splitlines():
        parts = line.split("|")
        if len(parts) < 4:
            continue
        name, image, status, command = parts[0], parts[1], parts[2], parts[3]
        if name == managed:
            continue
        if "kanjia" not in image.lower() and "kanjiad" not in command.lower():
            continue
        entry = "%s(%s)" % (name, image)
        if status.startswith("Up"):
            running.append(entry)
        else:
            stopped.append(entry)
    guard.check("stray kanjia containers", not running,
                "running=%s" % ",".join(running) if running else "none running")
    if stopped:
        guard.check("stopped kanjia containers", True, ",".join(stopped), warn=True)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("mode", choices=["pre", "post"])
    ap.add_argument("--host", default=os.environ.get("KANJIA_HOST", ""))
    ap.add_argument("--user", default=os.environ.get("KANJIA_USER", "nick"))
    ap.add_argument("--password", default=os.environ.get("KANJIA_SSH_PASS", ""))
    ap.add_argument("--config", default="/vol5/1000/kanjia/config.yaml")
    ap.add_argument("--container", default=CONTAINER)
    ap.add_argument("--expect-version", default="", help="post: the version string the binary must report")
    ap.add_argument("--expect-binary-sha", default="",
                    help="post: sha256 of the binary that must be running (the release asset)")
    ap.add_argument("--baseline", default="/tmp/kanjia-deploy-baseline.json")
    ap.add_argument("--backup", action="store_true", help="pre: take a VACUUM INTO backup")
    args = ap.parse_args()

    if not args.host or not args.password:
        print("missing KANJIA_HOST or KANJIA_SSH_PASS", file=sys.stderr)
        return 2

    g = Guard(args.host, args.user, args.password, args.config)
    data_dir = config_data_dir(g)
    if not data_dir:
        print("FAIL cannot read data_dir from %s" % args.config)
        return 1
    db = data_dir.rstrip("/") + "/data/kanjia.db"

    print("== %s ==" % args.mode)
    g.check("config data_dir", data_dir.startswith("/"), data_dir)
    check_stray_instances(g, args.container)

    if args.mode == "pre":
        code, tag = g.sh("grep -E '^KANJIA_TAG=' %s/docker/.env 2>/dev/null | cut -d= -f2" % data_dir)
        prev_tag = tag.strip() or "latest"
        code, img = g.docker("inspect -f '{{.Image}}' --type container %s 2>/dev/null" % args.container)
        g.check("previous image id", img.startswith("sha256:"), "%s (%s)" % (prev_tag, img[:19]))
        if img.startswith("sha256:"):
            # A rollback plan that names an image nobody can start is not a plan.
            code, present = g.docker("image inspect -f '{{.Id}}' %s 2>/dev/null | head -1" % img)
            g.check("rollback image present", present.strip().startswith("sha256:"),
                    present.strip()[:19] or "missing")

        probe = g.json_probe(db)
        g.check("database exists", bool(probe.get("exists")), db)
        g.check("database integrity", probe.get("integrity") == "ok", probe.get("integrity", "") or probe.get("error", ""))
        tables = set(probe.get("tables") or [])
        need = {"cameras", "lenses", "segments", "events"}
        missing = sorted(need - tables)
        g.check("business tables", not missing, "missing=%s" % missing if missing else "all present")
        g.check("cameras configured", (probe.get("cameras") or 0) > 0, str(probe.get("cameras")))
        g.check("recording index", (probe.get("segments") or 0) > 0, str(probe.get("segments")))

        ident = probe.get("storage_identity") or {}
        code, dev = g.sh("findmnt -n -o SOURCE --target %s/data/recordings 2>/dev/null | head -1" % data_dir)
        g.check("storage identity recorded", bool(ident.get("root")),
                "%s on %s" % (ident.get("root", "-"), ident.get("source", "-")))
        if dev.strip():
            g.check("recordings volume mounted", True, dev.strip(), warn=False)

        code, free = g.sh("df -BG --output=avail %s | tail -1" % data_dir)
        free_gb = int((free.strip() or "0").rstrip("G").split()[0] or 0) if free.strip() else 0
        g.check("disk free", free_gb >= 20, "%d GB" % free_gb)

        if args.backup:
            stamp = time.strftime("%Y%m%d-%H%M%S")
            path = "%s/backups/kanjia-%s.db" % (data_dir, stamp)
            g.sh("mkdir -p %s/backups" % data_dir)
            code, out = g.sh(
                "python3 -c \"import sqlite3;c=sqlite3.connect('file:%s?mode=ro',uri=True);"
                "c.execute('VACUUM INTO \\\"%s\\\"');c.close()\" && sha256sum %s" % (db, path, path), timeout=300)
            digest = out.split()[0] if out else ""
            g.check("backup", code == 0 and len(digest) == 64, "%s %s" % (digest[:16], path))

        # The image id cannot serve as the identity of a deployment (a save/load
        # round trip can produce a different config digest for identical layers),
        # so record the binary that is actually running.
        code, sha = g.docker("exec %s sha256sum /opt/kanjia/kanjiad" % args.container)
        prev_sha = sha.split()[0] if sha.split() else ""

        baseline = {
            "at": int(time.time()), "data_dir": data_dir, "db": db,
            "prev_tag": prev_tag, "prev_image": img, "prev_binary_sha": prev_sha,
            "counts": {k: probe.get(k) for k in
                       ("cameras", "lenses", "segments", "events", "persons", "faces", "labels")},
            "storage_identity": ident,
        }
        with open(args.baseline, "w", encoding="utf-8") as fh:
            json.dump(baseline, fh, ensure_ascii=False, indent=1)
        print("baseline -> %s" % args.baseline)

    else:
        base = {}
        if os.path.exists(args.baseline):
            try:
                base = json.load(open(args.baseline, encoding="utf-8"))
            except Exception:
                base = {}
        g.check("baseline present", bool(base), args.baseline)

        code, ver = g.docker("exec %s /opt/kanjia/kanjiad -version 2>/dev/null | head -1" % args.container)
        ver = ver.strip()
        g.check("running version", (not args.expect_version) or args.expect_version in ver, ver or "(no output)")

        code, status = g.docker("inspect -f '{{.State.Status}} restarts={{.RestartCount}}' %s" % args.container)
        g.check("container up", "running" in status, status)
        code, restarts = g.docker("inspect -f '{{.RestartCount}}' %s" % args.container)
        try:
            rc = int(restarts.strip() or "0")
        except ValueError:
            rc = 0
        g.check("no unexpected restart", rc == 0, "restarts=%d" % rc, warn=rc > 0)

        code, logs = g.docker("logs --since 10m %s 2>&1 | tail -400" % args.container)
        g.check("no empty-db bootstrap", "first administrator created" not in logs,
                "found 'first administrator created'" if "first administrator created" in logs else "clean")
        g.check("data dir as configured", data_dir in logs or code != 0, data_dir)
        g.check("face model loaded", "model loaded" in logs or "model disabled" in logs,
                "present" if "model loaded" in logs else "not in the last 10m of logs")

        probe = g.json_probe(db)
        g.check("database integrity", probe.get("integrity") == "ok", probe.get("integrity", "") or probe.get("error", ""))
        counts = {k: probe.get(k) for k in
                  ("cameras", "lenses", "segments", "events", "persons", "faces", "labels")}
        before = base.get("counts", {})
        for k in ("cameras", "persons", "faces", "labels"):
            if k in before and before[k] is not None:
                g.check("%s preserved" % k, (counts.get(k) or 0) >= before[k],
                        "%s -> %s" % (before[k], counts.get(k)))
        g.check("segments still indexed", (counts.get("segments") or 0) > 0, str(counts.get("segments")))

        last = probe.get("last_segment_end_ms") or 0
        age_min = (time.time() * 1000 - last) / 60000 if last else 999
        g.check("recording is advancing", age_min < 15, "last segment %.1f min ago" % age_min)

        # The site-wide maximum hides a single silent lens; check every lens that
        # is configured to record.
        per_lens = probe.get("lens_last_end_ms") or {}
        now_ms = time.time() * 1000
        for lens in probe.get("should_record") or []:
            if not lens.get("record") or not lens.get("enabled"):
                continue
            end = per_lens.get(lens["lens"]) or 0
            gap_min = (now_ms - end) / 60000 if end else 999
            g.check("lens %s is recording" % lens["lens"], gap_min < 15,
                    "last segment %.1f min ago" % gap_min)

        if args.expect_binary_sha:
            code, sha = g.docker("exec %s sha256sum /opt/kanjia/kanjiad" % args.container)
            got = sha.split()[0] if sha.split() else ""
            g.check("running binary matches the release asset",
                    got.lower() == args.expect_binary_sha.lower(),
                    got[:16] or "(no output)")

        code, errs = g.docker("logs --since 10m %s 2>&1 | grep -c 'level=ERROR' || true" % args.container)
        g.check("no new ERROR lines", (errs.strip() or "0") == "0", "count=%s" % (errs.strip() or "0"),
                warn=errs.strip() not in ("0", ""))

    print("== %s: %d failure(s) ==" % (args.mode, len(g.failures)))
    for f in g.failures:
        print("  failed:", f)
    return 1 if g.failures else 0


if __name__ == "__main__":
    raise SystemExit(main())
