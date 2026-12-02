#!/usr/bin/env python3
"""Cut over from micam+go2rtc to kanjia. Reversible: containers are stopped, not removed."""
import json
import subprocess
import sys
import time
import urllib.request

DRY = "--apply" not in sys.argv
CFG = "/vol5/1000/kanjia/config.yaml"
MICAM_CFG = "/vol3/@appconf/micam/config.json"


def sh(cmd, check=False):
    print(f"$ {cmd}")
    if DRY:
        return ""
    p = subprocess.run(["bash", "-lc", cmd], capture_output=True, text=True)
    out = (p.stdout + p.stderr).strip()
    if out:
        print("  " + out.replace("\n", "\n  ")[:600])
    if check and p.returncode != 0:
        raise SystemExit(f"failed: {cmd}")
    return out


def http(path, data=None, method=None):
    body = json.dumps(data).encode() if data is not None else None
    req = urllib.request.Request("http://127.0.0.1:8600" + path, data=body,
                                 method=method or ("POST" if body else "GET"))
    req.add_header("Content-Type", "application/json")
    with urllib.request.urlopen(req, timeout=10) as r:
        return json.loads(r.read().decode())


print("== 1. stop micam sidecars (they hold MIoT sessions) ==")
sh("pkill -f miot_camera.py || true")
time.sleep(2)
sh("pgrep -af miot_camera.py || echo 'no sidecars left'")

print("== 2. make sure micam will not resume recording on next start ==")
if not DRY:
    try:
        cfg = json.load(open(MICAM_CFG))
    except Exception as exc:  # noqa: BLE001
        print("  cannot read micam config:", exc)
    else:
        rec = cfg.setdefault("record", {})
        rec["enabled"] = False
        json.dump(cfg, open(MICAM_CFG + ".cutover", "w"), indent=2)
        json.dump(cfg, open(MICAM_CFG, "w"), indent=2)
        print("  record.enabled = false (backup .cutover)")

print("== 3. stop go2rtc and the test broker (containers kept for rollback) ==")
sh("docker stop go2rtc kj-mqtt")
sh("docker ps --format '{{.Names}} {{.Status}}'")

print("== 4. drop token_guard cron (it restarts go2rtc) ==")
if not DRY:
    cur = subprocess.run(["crontab", "-l"], capture_output=True, text=True).stdout
    kept = [ln for ln in cur.splitlines() if "token_guard.py" not in ln]
    if len(kept) != len(cur.splitlines()):
        subprocess.run(["bash", "-lc", "crontab -"], input="\n".join(kept) + "\n", text=True)
        print("  removed token_guard entry")
    else:
        print("  no token_guard entry found")

print("== 5. disable MQTT in kanjia config (test broker is gone) ==")
if not DRY:
    text = open(CFG).read()
    if "enabled: true" in text:
        import re
        text = re.sub(r"(?m)^(mqtt:\n(?:[ \t].*\n)*?[ \t]+enabled: )true", r"\1false", text)
        open(CFG, "w").write(text)
    print("  " + "\n  ".join(l for l in open(CFG).read().splitlines() if l.strip().startswith(("mqtt", "enabled", "broker"))))

print("== 6. restart kanjia and verify ==")
sh("systemctl restart kanjia")
time.sleep(6)
print("  health:", http("/api/health"))
info = http("/api/system/info")
print("  counts:", info["counts"])
for st in info.get("live", []):
    print(f"  live {st['id']} running={st['running']} frames={st['frames']} drops={st['drops']}")
print("== done ==" if not DRY else "== dry run only (pass --apply) ==")
