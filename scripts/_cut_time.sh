#!/bin/sh
# Time a copy-cut of event 1199 the same way kanjiad does it.
SEG=/vol5/1000/kanjia/data/recordings/14e50f073c83a0d2/2/20261201/142752.mp4
OUT=/tmp/_cut_1199.mp4
rm -f "$OUT"
start=$(date +%s.%N)
ffmpeg -hide_banner -loglevel error -nostdin -ss 113.300 -t 12.000 -i "$SEG" -c copy -movflags +faststart -y "$OUT"
rc=$?
end=$(date +%s.%N)
echo "rc=$rc took=$(echo "$end - $start" | bc)s"
ls -l "$OUT" 2>/dev/null | awk '{print "bytes="$5}'
# Also show the disk read speed for the same file (first 40 MB).
dd if="$SEG" of=/dev/null bs=1M count=40 2>&1 | tail -1
