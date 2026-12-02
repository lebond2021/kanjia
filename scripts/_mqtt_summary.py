import collections

path = "/tmp/mqtt.log"
try:
    raw = open(path, "rb").read()
except FileNotFoundError:
    print("no log yet")
    raise SystemExit

lines = raw.split(b"\n")
print("lines:", len(lines), "bytes:", len(raw))
counts = collections.Counter()
sample = {}
for ln in lines:
    if b" " not in ln:
        continue
    topic, _, payload = ln.partition(b" ")
    t = topic.decode("utf-8", "replace")
    counts[t] += 1
    if t not in sample:
        sample[t] = payload[:120]
for t, n in counts.most_common(30):
    print(f"{n:4d}  {t}   first={sample[t][:100]!r}")
