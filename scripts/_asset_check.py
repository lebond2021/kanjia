import re
import urllib.request

BASE = "http://192.168.50.20:8600"


def get(path):
    return urllib.request.urlopen(BASE + path).read().decode()


idx = get("/")
ver = re.search(r'main\.js\?v=([^"&]+)', idx).group(1)
print("ver", ver)
for name in ["views/playback.js", "views/settings.js", "views/live.js", "views/events.js", "main.js"]:
    src = get(f"/assets/js/{name}?v={ver}")
    print(f"{name:20s} len={len(src):7d} imports={len(re.findall(r'from \"', src))}")
pb = get(f"/assets/js/views/playback.js?v={ver}")
print("pbQual:", "pbQual" in pb, "QUALITIES:", "QUALITIES" in pb, "pbSpeed:", "pbSpeed" in pb)
