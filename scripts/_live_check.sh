#!/bin/sh
# Fetch a few seconds of the live endpoint and inspect it. $1 = admin password.
set -e
PW="$1"
TOK=$(curl -s -X POST http://127.0.0.1:8600/api/auth/login \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"admin\",\"password\":\"$PW\"}" |
  python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
LENS=$(curl -s -H "Authorization: Bearer $TOK" http://127.0.0.1:8600/api/cameras |
  python3 -c 'import json,sys; print(json.load(sys.stdin)["cameras"][0]["lenses"][0]["id"])')
ENC=$(python3 -c 'import urllib.parse,sys; print(urllib.parse.quote(sys.argv[1], safe=""))' "$LENS")
echo "lens=$LENS token_len=${#TOK}"

for q in "codec=h264&height=720"; do
  OUT=/tmp/live_probe.mp4
  rm -f "$OUT"
  timeout 8 curl -sN "http://127.0.0.1:8600/api/live/$ENC?$q&t=$TOK" -o "$OUT" || true
  SZ=$(stat -c%s "$OUT" 2>/dev/null || echo 0)
  echo "--- $q -> $SZ bytes"
  if [ "$SZ" -gt 1000 ]; then
    head -c 16 "$OUT" | od -An -tx1 | tr -d '\n'; echo
    ffprobe -v error -show_entries stream=codec_name,width,height -of default=nw=1 "$OUT" || true
  fi
done
