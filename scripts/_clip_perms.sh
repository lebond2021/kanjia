#!/bin/sh
# Clip directory sanity: permissions, sizes, and whether clip_path rows resolve.
CLIPS=/vol5/1000/kanjia/data/clips
echo "--- sample clip perms ---"
ls -l "$CLIPS"/14e50f073c83a0d2_2/ 2>/dev/null | head -6
echo "--- mode histogram (all clips) ---"
find "$CLIPS" -name '*.mp4' -printf '%m\n' 2>/dev/null | sort | uniq -c
echo "--- zero-byte clips ---"
find "$CLIPS" -name '*.mp4' -size 0 2>/dev/null | wc -l
echo "--- who runs kanjiad ---"
systemctl show kanjia -p User -p Group --value
