import subprocess, time, os

CONF = "/vol5/1000/kanjia/config.yaml"


def sh(cmd, check=False):
    p = subprocess.run(cmd, shell=True, capture_output=True, text=True)
    if check and p.returncode != 0:
        print("FAILED:", cmd, p.stderr[-500:])
    return p


with open("/tmp/mosq.conf", "w") as f:
    f.write("listener 1883\nallow_anonymous true\n")

sh("docker rm -f kj-mqtt")
p = sh("docker run -d --name kj-mqtt -p 1883:1883 -v /tmp/mosq.conf:/mosquitto/config/mosquitto.conf eclipse-mosquitto:2")
print("broker:", p.stdout.strip()[:20], p.stderr.strip()[:200])
time.sleep(3)

text = open(CONF, encoding="utf-8").read()
if "\nmqtt:" in text:
    head, _, _ = text.partition("\nmqtt:")
    text = head
text = text.rstrip("\n") + "\nmqtt:\n  enabled: true\n  broker: tcp://127.0.0.1:1883\n  client_id: kanjia\n  prefix: kanjia\n"
open(CONF, "w", encoding="utf-8").write(text)
print("config mqtt block written")

sh("systemctl restart kanjia")
time.sleep(10)
st = sh("systemctl is-active kanjia").stdout.strip()
print("service:", st)

log = sh("journalctl -u kanjia -n 60 --no-pager").stdout
for line in log.splitlines():
    if "mqtt" in line.lower():
        print("LOG", line)

p = sh("docker exec kj-mqtt mosquitto_sub -t 'kanjia/#' -v -W 15", check=False)
lines = p.stdout.splitlines()
print("captured", len(lines), "messages")
for line in lines[:25]:
    print("MSG", line[:160])
