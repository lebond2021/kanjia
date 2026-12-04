"""Run the cloudprobe binary on the NAS with the passToken read from micam."""
import json
import subprocess
import sys

ACCOUNTS = "/vol3/@appdata/micam/accounts.json"
BIN = "/tmp/cloudprobe"


def sh(cmd):
    p = subprocess.run(cmd, shell=True, capture_output=True)
    return p.returncode, p.stdout.decode("utf-8", "replace").strip(), p.stderr.decode("utf-8", "replace").strip()


rc, out, err = sh(f"cat {ACCOUNTS}")
if rc != 0:
    print("read accounts failed:", err)
    sys.exit(1)
acc = json.loads(out)[0]
pass_token = acc["passToken"]
user_id = acc["userId"]

did = sys.argv[1] if len(sys.argv) > 1 else "1036357973"
method = sys.argv[2] if len(sys.argv) > 2 else "get_properties"
params = sys.argv[3] if len(sys.argv) > 3 else json.dumps([{"did": did, "siid": 6, "piid": 12}])

env = f"KANJIA_PASS_TOKEN='{pass_token}' KANJIA_USER_ID='{user_id}'"
cmd = f"{env} {BIN} -scan -did {did}"
rc, out, err = sh(cmd)
print(out)
if err:
    print("stderr:", err[:400])
print("rc:", rc)

