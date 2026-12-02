import urllib.request

base = "http://192.168.50.20:8600"
html = urllib.request.urlopen(base + "/").read().decode()
for line in html.splitlines():
    if "assets/" in line:
        print("INDEX:", line.strip())
router = urllib.request.urlopen(base + "/assets/js/router.js").read().decode()
print("router has #view root:", 'getElementById("view")' in router)
for line in router.splitlines():
    if "handler(" in line or "const root" in line:
        print("ROUTER:", line.strip())
