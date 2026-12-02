import re
import sys

PATH = "/vol5/1000/kanjia/config.yaml"
seg = sys.argv[1] if len(sys.argv) > 1 else "60"
thr = sys.argv[2] if len(sys.argv) > 2 else "0.01"

text = open(PATH).read()
text = re.sub(r"(?m)^(\s*)segment_sec:.*$", lambda m: m.group(1) + "segment_sec: " + seg, text, count=1)
text = re.sub(r"(?m)^(\s*)threshold:.*$", lambda m: m.group(1) + "threshold: " + thr, text, count=1)
open(PATH, "w").write(text)
print("\n".join(l for l in text.splitlines() if "segment_sec" in l or "threshold" in l))
