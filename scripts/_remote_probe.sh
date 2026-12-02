#!/bin/bash
DB=/vol5/1000/kanjia/data/kanjia.db
sqlite3 "$DB" "select id, thumb_path, substr(detections,1,200) from events where detections like '%person%' order by id desc limit 3;"
echo "--- counts ---"
sqlite3 "$DB" "select count(*) from events; select count(*) from face_candidates;"
