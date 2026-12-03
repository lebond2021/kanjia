#!/bin/bash
echo "=== ffmpeg probe with nv12 upload (same as the app) ==="
docker exec kanjia ffmpeg -hide_banner -loglevel error \
  -init_hw_device vaapi=va:/dev/dri/renderD128 \
  -f lavfi -i color=c=black:s=320x180:d=0.1 \
  -vf format=nv12,hwupload \
  -c:v h264_vaapi -f null - \
  && echo PROBE_OK || echo PROBE_FAIL
