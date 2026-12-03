#!/bin/bash
# Sample the playback transcode command line on the HOST (the container shares
# the host kernel, so /proc already sees the ffmpeg inside it).
set -u
BASE="http://127.0.0.1:8600"
PASS="${KANJIA_PASS:?set KANJIA_PASS}"
OUT=/tmp/enc-host.txt
rm -f "$OUT"

TOKEN=$(curl -s -X POST "$BASE/api/auth/login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"admin\",\"password\":\"$PASS\"}" \
  | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
[ -n "$TOKEN" ] || { echo "login failed"; exit 1; }

SEG=$(curl -s -H "Authorization: Bearer $TOKEN" "$BASE/api/recordings?limit=1" \
  | sed -n 's/.*"id":\([0-9]*\).*/\1/p' | head -1)
echo "segment $SEG"

( for i in $(seq 1 1200); do
    for f in /proc/[0-9]*/cmdline; do
      if grep -qa 'h264_vaapi\|libx264' "$f" 2>/dev/null; then
        tr '\0' ' ' < "$f" >> "$OUT"; echo >> "$OUT"
      fi
    done
    sleep 0.05
  done ) &
SAMP=$!
sleep 0.3

T0=$(date +%s%N)
curl -s -o /dev/null -H "Authorization: Bearer $TOKEN" "$BASE/media/$SEG?codec=h264&h=720"
T1=$(date +%s%N)
echo "transcode wall: $(( (T1 - T0) / 1000000 )) ms"

sleep 0.3
kill $SAMP 2>/dev/null
echo "=== distinct encoder cmdlines ==="
sort -u "$OUT" 2>/dev/null | cut -c1-400
echo "=== samples: $(wc -l < "$OUT" 2>/dev/null || echo 0) ==="
