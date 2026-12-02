import re
import urllib.request

base = "http://192.168.50.20:8600"
idx = urllib.request.urlopen(base + "/").read().decode()
ver = re.search(r'main\.js\?v=([^"&]+)', idx).group(1)
pb = urllib.request.urlopen(f"{base}/assets/js/views/playback.js?v={ver}").read().decode()
ev = urllib.request.urlopen(f"{base}/assets/js/views/events.js?v={ver}").read().decode()
lv = urllib.request.urlopen(f"{base}/assets/js/views/live.js?v={ver}").read().decode()
print("ver", ver)
print("playback transcode:", "codec=h264&h=" in pb, "clockBase:", "clockBase" in pb, "seek offset:", "const seek =" in pb)
print("events grouping:", "GROUP_GAP_MS" in ev)
print("live quality switch:", "konjia_live_quality" in lv or "kanjia_live_quality" in lv)
