import io, json, os, urllib.request, uuid
from PIL import Image

BASE = "http://192.168.50.20:8600"
pw = open(os.environ["TEMP"] + r"\kj_pw.txt").read().strip()


def login():
    req = urllib.request.Request(BASE + "/api/auth/login",
                                 data=json.dumps({"username": "admin", "password": pw}).encode(),
                                 headers={"Content-Type": "application/json"})
    return json.loads(urllib.request.urlopen(req, timeout=60).read())["token"]


TOK = login()


def get(path, raw=False):
    req = urllib.request.Request(BASE + path, headers={"Authorization": "Bearer " + TOK})
    with urllib.request.urlopen(req, timeout=120) as r:
        return r.read() if raw else json.loads(r.read())


def post_file(path, data, name="t.jpg"):
    b = uuid.uuid4().hex
    body = (f"--{b}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{name}\"\r\n"
            f"Content-Type: image/jpeg\r\n\r\n").encode() + data + f"\r\n--{b}--\r\n".encode()
    req = urllib.request.Request(BASE + path, data=body,
                                 headers={"Content-Type": f"multipart/form-data; boundary={b}",
                                          "Authorization": "Bearer " + TOK})
    return json.loads(urllib.request.urlopen(req, timeout=180).read())


for eid in (489, 1513, 1481, 2213, 1939):
    ev = get(f"/api/events/{eid}")
    img = get(f"/api/events/{eid}/thumb", raw=True)
    im = Image.open(io.BytesIO(img)).convert("RGB")
    w, h = im.size
    dets = json.loads(ev.get("detections") or "[]")
    persons = [(d["box"]["x"] * w, d["box"]["y"] * h, d["box"]["w"] * w, d["box"]["h"] * h)
               for d in dets if d.get("label") == "person"]
    res = post_file("/api/faces/test", img)
    print("==", eid, w, "x", h, "persons", [tuple(int(v) for v in p) for p in persons])
    for f in res.get("faces", []):
        b = f["box"]
        cx, cy = b["x"] + b["w"] / 2, b["y"] + b["h"] / 2
        inside = [p for p in persons if p[2] >= 0.06 * w and p[0] <= cx <= p[0] + p[2] and p[1] <= cy <= p[1] + p[3]]
        crop = im.crop((int(b["x"]), int(b["y"]), int(b["x"] + b["w"]), int(b["y"] + b["h"])))
        px = list(crop.getdata())
        luma = sum((r + g + bb) / 3 for r, g, bb in px) / max(1, len(px))
        print(f"   face {f['score']:.3f} box={int(b['x'])},{int(b['y'])} {int(b['w'])}x{int(b['h'])} "
              f"luma={luma:.0f} inside={bool(inside)}")
