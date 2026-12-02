"""Confirm the deployed single-page app carries the navigation fix."""
import urllib.request

html = urllib.request.urlopen("http://192.168.50.20:8600/", timeout=20).read().decode("utf-8", "replace")
print("bytes=", len(html))
for pat in [
    "--- boot & events ---",
    'nav button").forEach((b) => { b.onclick',
    "startXiaomiLogin()",
    "login-modal",
]:
    print("OK  " if pat in html else "MISS", pat)
