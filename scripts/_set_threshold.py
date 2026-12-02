import re
import sys

PATH = "/vol5/1000/kanjia/config.yaml"
value = sys.argv[1] if len(sys.argv) > 1 else "0.03"
text = open(PATH).read()
if "motion:" not in text:
    text += "\nmotion:\n  enabled: true\n  threshold: %s\n  interval_ms: 500\n  cooldown_sec: 10\n  confirm_frames: 2\n" % value
else:
    text = re.sub(r"(?m)^(\s*)threshold:.*$", lambda m: m.group(1) + "threshold: " + value, text, count=1)
open(PATH, "w").write(text)
print(text)
