import sqlite3

con = sqlite3.connect("/vol5/1000/kanjia/data/kanjia.db")
for row in con.execute("select id, lens_id, type, score, has_person, detections, thumb_path from events order by id desc limit 3"):
    print(row[0], row[1], row[2], round(row[3], 3), row[4], row[5], row[6])
