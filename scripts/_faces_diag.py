import sqlite3, json, subprocess, os
db = "/vol5/1000/kanjia/data/kanjia.db"
con = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
c = con.cursor()
ids = [2091, 2144, 1513, 1481, 1425, 2213]
for eid in ids:
    row = c.execute("select thumb_path, detections from events where id=?", (eid,)).fetchone()
    if not row:
        print(eid, "missing"); continue
    thumb, det = row
    print("==", eid, thumb, os.path.exists(thumb))
    try:
        ds = json.loads(det or "[]")
    except Exception:
        ds = []
    out = subprocess.run(["/tmp/facediag", "-img", thumb, "-lib", "/vol5/1000/kanjia/lib/libonnxruntime.so",
                          "-det", "/vol5/1000/kanjia/models/yunet.onnx", "-rec", "/vol5/1000/kanjia/models/sface.onnx"],
                         capture_output=True, text=True, timeout=120)
    print("  full:", out.stdout.strip().replace("\n", " | ")[:300], out.stderr.strip()[:120])
    for d in ds:
        if d.get("label") != "person":
            continue
        b = d["box"]
        # thumbnails are 640x640 letterboxed frames; person boxes are normalised to the content area
        x = int(max(0.0, b["x"] - 0.10) * 640); y = int(max(0.0, b["y"] - 0.18) * 640)
        w = int(min(1.0, b["w"] + 0.20) * 640); h = int(min(1.0, b["h"] + 0.28) * 640)
        out = subprocess.run(["/tmp/facediag", "-img", thumb, "-lib", "/vol5/1000/kanjia/lib/libonnxruntime.so",
                              "-det", "/vol5/1000/kanjia/models/yunet.onnx", "-rec", "/vol5/1000/kanjia/models/sface.onnx",
                              "-x", str(x), "-y", str(y), "-w", str(w), "-h", str(h)],
                             capture_output=True, text=True, timeout=120)
        print(f"  crop({x},{y},{w},{h}):", out.stdout.strip().replace("\n", " | ")[:240])
