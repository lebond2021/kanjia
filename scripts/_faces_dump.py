import sqlite3, sys, os
db = "/vol5/1000/kanjia/data/kanjia.db"
con = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
c = con.cursor()
print("== face_candidates by lens ==")
for row in c.execute("select lens_id, count(*), max(score), avg(score) from face_candidates group by lens_id"):
    print(row)
print("== newest 15 candidates ==")
for row in c.execute("select id, event_id, lens_id, round(score,3), person_id, substr(thumb_path,-40) from face_candidates order by id desc limit 15"):
    print(row)
print("== event_faces ==")
for row in c.execute("select count(*), count(distinct person_id) from event_faces"):
    print(row)
print("== persons ==")
for row in c.execute("select id, name, created_at from persons"):
    print(row)
print("== indoor person events (today) ==")
for row in c.execute("select id, type, round(score,2), start_ms, substr(detections,1,120) from events where lens_id='4f83d53103567a43#1' and type='person' order by id desc limit 5"):
    print(row)
