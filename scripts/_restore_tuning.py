import re

PATH = "/vol5/1000/kanjia/config.yaml"
text = open(PATH).read()
text = re.sub(r"(?m)^(\s*)segment_sec:.*$", lambda m: m.group(1) + "segment_sec: 300", text, count=1)
text = re.sub(r"(?m)^(\s*)threshold:.*$", lambda m: m.group(1) + "threshold: 0.12", text, count=1)
open(PATH, "w").write(text)
print("\n".join(l for l in text.splitlines() if "segment_sec" in l or "threshold" in l))
