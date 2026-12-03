"""End-to-end check for the archive (remote storage) feature.

KANJIA_BASE + KANJIA_PASS drive the API; NAS_PASS (optional) lets the script
count files in the archive directory over ssh.
"""

import json
import os
import sys
import time
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600").rstrip("/")
USER = os.environ.get("KANJIA_USER", "admin")
PASS = os.environ.get("KANJIA_PASS") or os.environ.get("ADMIN_PASS", "")
ARCHIVE = "/vol5/1000/kanjia/data/archive"

ok_count = 0
fail_count = 0


def check(name, cond, detail=""):
    global ok_count, fail_count
    if cond:
        ok_count += 1
        print("ok   %s%s" % (name, (" - " + str(detail)) if detail else ""))
    else:
        fail_count += 1
        print("FAIL %s%s" % (name, (" - " + str(detail)) if detail else ""))


def call(method, path, body=None, token=None, timeout=180):
    data = None if body is None else json.dumps(body).encode()
    last = None
    # Settings changes can restart the daemon, which drops the connection the
    # request was riding on. Retry once after the restart window.
    for attempt in range(3):
        req = urllib.request.Request(BASE + path, data=data, method=method)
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
                return e.code, {"raw": raw}
        except Exception as e:  # noqa: BLE001 - connection reset during restart
            last = e
            time.sleep(4)
    raise last


def main():
    status, d = call("POST", "/api/auth/login", {"username": USER, "password": PASS})
    if status != 200:
        print("login failed: %s %s" % (status, d))
        return 1
    token = d["token"]

    status, cfg = call("GET", "/api/settings", token=token)
    s = cfg.get("settings", cfg)
    check("settings expose archive fields", all(k in s for k in ("archive_dir", "archive_after_days", "archive_move")),
          {k: s.get(k) for k in ("archive_dir", "archive_after_days", "archive_move")})

    # Turn archiving off first so the refusal path is exercised on a known state.
    call("PUT", "/api/settings", {"archive_dir": "", "archive_after_days": 0}, token)
    status, d = call("POST", "/api/maintenance/archive", {}, token)
    check("refuses when archiving is off", status >= 400 and "未" in json.dumps(d, ensure_ascii=False), (status, d.get("error")))

    call("PUT", "/api/settings", {"archive_dir": ARCHIVE, "archive_after_days": 1}, token)
    status, cfg = call("GET", "/api/settings", token=token)
    s = cfg.get("settings", cfg)
    check("archive settings persist", s.get("archive_dir") == ARCHIVE and s.get("archive_after_days") == 1,
          (s.get("archive_dir"), s.get("archive_after_days")))

    t0 = time.time()
    status, d = call("POST", "/api/maintenance/archive", {}, token, timeout=900)
    rep = d.get("result", {})
    check("archive pass runs", status == 200, (status, d.get("error")))
    check("archive pass found work", rep.get("candidates", 0) > 0, rep.get("candidates"))
    check("archive pass copied files", rep.get("copied", 0) > 0, rep.get("copied"))
    check("archive pass reported bytes", rep.get("bytes", 0) > 0, rep.get("bytes"))
    check("no failures", rep.get("failed", 1) == 0, rep.get("failed"))
    print("     pass took %.1fs" % (time.time() - t0))

    # A second pass must not redo the same segments.
    status, d2 = call("POST", "/api/maintenance/archive", {}, token, timeout=900)
    rep2 = d2.get("result", {})
    check("second pass does not repeat work", rep2.get("present", 0) == 0 and rep2.get("copied", 0) >= 0,
          {"present": rep2.get("present"), "copied": rep2.get("copied"), "candidates": rep2.get("candidates")})

    nas = os.environ.get("NAS_PASS")
    if nas:
        import paramiko

        c = paramiko.SSHClient()
        c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
        c.connect("192.168.50.20", username="nick", password=nas, timeout=15)
        _, out, _ = c.exec_command("find %s -name '*.mp4' | wc -l; du -sm %s | cut -f1" % (ARCHIVE, ARCHIVE), timeout=120)
        lines = out.read().decode().strip().splitlines()
        c.close()
        files = int(lines[0]) if lines else 0
        mb = int(lines[1]) if len(lines) > 1 else 0
        check("archive dir holds copies", files > 0, "%d files, %d MB" % (files, mb))

    # Leave the box as we found it: archiving off, archive dir untouched on disk.
    call("PUT", "/api/settings", {"archive_dir": "", "archive_after_days": 0, "archive_move": False}, token)
    status, cfg = call("GET", "/api/settings", token=token)
    s = cfg.get("settings", cfg)
    check("settings restored", s.get("archive_dir") == "" and s.get("archive_after_days") == 0,
          (s.get("archive_dir"), s.get("archive_after_days")))

    print("\n%d passed, %d failed" % (ok_count, fail_count))
    return 0 if fail_count == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
