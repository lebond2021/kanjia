import json, os, urllib.request

B = "http://192.168.50.20:8600"
d = json.dumps({"username": "admin", "password": os.environ["KANJIA_PASS"]}).encode()
t = json.loads(urllib.request.urlopen(urllib.request.Request(
    B + "/api/auth/login", data=d, headers={"Content-Type": "application/json"})).read())["token"]
h = {"Authorization": "Bearer " + t}
for path in ("/api/faces/status", "/api/persons", "/api/health"):
    body = json.loads(urllib.request.urlopen(urllib.request.Request(B + path, headers=h)).read())
    print(path, json.dumps(body, ensure_ascii=False)[:260])
