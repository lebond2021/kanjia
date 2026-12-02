import sqlite3, sys
db = "/vol5/1000/kanjia/data/kanjia.db"
con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
for row in con.execute("select id, username, substr(password_hash,1,40), must_change_password from users"):
    print(row)
