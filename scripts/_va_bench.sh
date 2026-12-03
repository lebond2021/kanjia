#!/bin/bash
set -u
SEG=$(find /vol5/1000/kanjia/data -name '*.mp4' -size +20M 2>/dev/null | head -1)
echo "segment: $SEG (2560x1440 hevc)"
echo "=== app path: -vaapi_device + format=nv12|vaapi,hwupload,scale_vaapi (720p, 15s source) ==="
docker exec kanjia bash -c "time ffmpeg -hide_banner -loglevel error -nostdin -vaapi_device /dev/dri/renderD128 -t 15 -i '$SEG' -an \
  -vf 'format=nv12|vaapi,hwupload,scale_vaapi=w=-1:h=720' -c:v h264_vaapi -profile:v high -g 30 \
  -b:v 1000k -maxrate 1000k -bufsize 1000k -f null -" 2>&1 | tail -4
echo "=== fallback path: libx264 (same 15s, 720p) ==="
docker exec kanjia bash -c "time ffmpeg -hide_banner -loglevel error -nostdin -t 15 -i '$SEG' -an \
  -vf scale=-2:720 -c:v libx264 -preset veryfast -tune zerolatency -pix_fmt yuv420p -g 30 -profile:v high \
  -b:v 1000k -maxrate 1000k -bufsize 1000k -f null -" 2>&1 | tail -4
