#!/bin/bash
set -u
url="rtsp://127.0.0.1:8654/lens/14e50f073c83a0d2/2"
for secs in 3 10; do
  t0=$(date +%s)
  ffmpeg -rtsp_transport tcp -v error -i "$url" -t "$secs" -f null - 2>/tmp/kj_ff.err
  rc=$?
  t1=$(date +%s)
  echo "-t $secs rc=$rc wall=$((t1 - t0))s err=$(head -c 120 /tmp/kj_ff.err | tr '\n' ' ')"
done
