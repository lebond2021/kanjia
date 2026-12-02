import subprocess

p = subprocess.run(
    "docker exec kj-mqtt mosquitto_sub -t 'kanjia/#' -v -W 12",
    shell=True, capture_output=True, text=True, timeout=40,
)
lines = p.stdout.splitlines()
print("messages:", len(lines))
for line in lines[:30]:
    print("MSG", line[:200])
print("stderr", p.stderr.strip()[:300])
