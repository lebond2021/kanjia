import sqlite3, json
db = "/vol5/1000/kanjia/data/kanjia.db"
con = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
c = con.cursor()
print("== indoor person boxes: size distribution (7d) ==")
rows = list(c.execute("""select id, start_ms, detections from events
  where lens_id='4f83d53103567a43#1' and type in ('person','pet') order by id desc limit 120"""))
big = 0
for eid, ms, det in rows:
    try:
        ds = json.loads(det or "[]")
    except Exception:
        continue
    for d in ds:
        if d.get("label") != "person":
            continue
        b = d["box"]
        w = b["w"] * 960
        h = b["h"] * 960
        if w > 100:
            big += 1
            print("BIG", eid, round(b["x"],3), round(b["y"],3), int(w), int(h), round(d["score"],2))
print("events", len(rows), "big-person-detections", big)
print("== any face_candidate with box larger than 60px? ==")
for row in c.execute("select id, event_id, round(score,3) from face_candidates order by id"):
    print(row)
