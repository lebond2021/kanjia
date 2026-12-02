import re
import urllib.request

b = "http://192.168.50.20:8600"
i = urllib.request.urlopen(b + "/").read().decode()
v = re.search(r'main\.js\?v=([^"&]+)', i).group(1)
print("ver", v)
m = urllib.request.urlopen(f"{b}/assets/js/main.js?v={v}").read().decode()
print("imports:", [l.strip() for l in m.splitlines() if "from" in l and ".js" in l][:6])
r = urllib.request.urlopen(f"{b}/assets/js/router.js?v={v}").read().decode()
print("router view lookup:", 'getElementById("view")' in r)
