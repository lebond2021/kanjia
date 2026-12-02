#!/bin/sh
# Is mode 000 an ffmpeg artifact or just how this filesystem reports files?
echo "--- mount of /vol5/1000 ---"
df -T /vol5/1000/kanjia 2>/dev/null || df -T /vol5/1000
findmnt -T /vol5/1000/kanjia -o TARGET,SOURCE,FSTYPE,OPTIONS 2>/dev/null
echo "--- stat: clip vs recording vs a fresh file ---"
stat -c '%n mode=%a uid=%u gid=%g' \
  /vol5/1000/kanjia/data/clips/14e50f073c83a0d2_2/1000.mp4 2>/dev/null
ls -l /vol5/1000/kanjia/data/recordings/14e50f073c83a0d2/2/20261202/ 2>/dev/null | head -3
touch /vol5/1000/kanjia/data/_permtest 2>/dev/null && stat -c 'testfile mode=%a' /vol5/1000/kanjia/data/_permtest && rm -f /vol5/1000/kanjia/data/_permtest
echo "--- umask of root shell ---"
umask
