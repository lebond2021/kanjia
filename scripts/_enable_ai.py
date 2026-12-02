import re

PATH = "/vol5/1000/kanjia/config.yaml"
text = open(PATH).read()

if "ai:" not in text:
    text += """
ai:
  enabled: true
  model_path: /vol5/1000/kanjia/models/yolo11n.onnx
  runtime_lib: /vol5/1000/kanjia/lib/libonnxruntime.so
  min_score: 0.45
  concurrency: 1
  fps: 2
"""
else:
    text = re.sub(r"(?m)^(\s*)enabled:.*$", lambda m: m.group(1) + "enabled: true", text, count=1)
open(PATH, "w").write(text)
print(text)
