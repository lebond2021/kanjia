#!/usr/bin/env bash
# kanjia installer — idempotent, no package manager, no network.
#
#   sudo ./deploy/install.sh \
#     --binary dist/kanjiad-linux-amd64 \
#     --dir /vol5/1000/kanjia \
#     --miloco-lib /path/libmiot_camera_lite.so \
#     --ort-lib /path/libonnxruntime.so \
#     --model /path/yolo11n.onnx
#
# Everything is optional except --binary: rerunning upgrades in place and keeps
# the existing config.yaml, database and recordings.
set -euo pipefail

BIN_SRC=""
DIR="/vol5/1000/kanjia"
RUN_USER="root"
MILOCO_LIB=""
ORT_LIB=""
MODEL=""
NO_SERVICE=0
PORT="8600"

while [ $# -gt 0 ]; do
  case "$1" in
    --binary) BIN_SRC="$2"; shift 2 ;;
    --dir) DIR="$2"; shift 2 ;;
    --user) RUN_USER="$2"; shift 2 ;;
    --miloco-lib) MILOCO_LIB="$2"; shift 2 ;;
    --ort-lib) ORT_LIB="$2"; shift 2 ;;
    --model) MODEL="$2"; shift 2 ;;
    --port) PORT="$2"; shift 2 ;;
    --no-service) NO_SERVICE=1; shift ;;
    -h|--help) sed -n '2,20p' "$0"; exit 0 ;;
    *) echo "unknown flag: $1" >&2; exit 2 ;;
  esac
done

if [ -z "$BIN_SRC" ]; then
  echo "error: --binary is required" >&2
  exit 2
fi
if [ ! -f "$BIN_SRC" ]; then
  echo "error: binary not found: $BIN_SRC" >&2
  exit 2
fi
if [ "$(id -u)" != "0" ]; then
  echo "error: run as root (sudo)" >&2
  exit 2
fi

need() {
  command -v "$1" >/dev/null 2>&1 || { echo "error: missing required command: $1" >&2; exit 1; }
}
need ffmpeg
need install
need systemctl || true

echo "==> installing into $DIR"
mkdir -p "$DIR"/{bin,data,lib,models,logs}
install -m 0755 "$BIN_SRC" "$DIR/bin/kanjiad"

if [ -n "$MILOCO_LIB" ]; then
  install -m 0644 "$MILOCO_LIB" "$DIR/lib/libmiot_camera_lite.so"
  echo "    miloco lib installed"
fi
if [ -n "$ORT_LIB" ]; then
  install -m 0644 "$ORT_LIB" "$DIR/lib/libonnxruntime.so"
  echo "    onnxruntime installed"
fi
if [ -n "$MODEL" ]; then
  install -m 0644 "$MODEL" "$DIR/models/yolo11n.onnx"
  echo "    model installed"
fi

if [ ! -f "$DIR/config.yaml" ]; then
  cat >"$DIR/config.yaml" <<EOF
data_dir: $DIR
http:
  addr: ":$PORT"
storage:
  recordings_dir: $DIR/data/recordings
  segment_sec: 300
  retain_days: 10
  event_retain_days: 30
  water_percent: 85
  min_free_gb: 20
motion:
  enabled: true
  threshold: 0.12
  interval_ms: 500
  cooldown_sec: 10
  confirm_frames: 2
ai:
  enabled: true
  min_score: 0.45
  fps: 2
EOF
  chmod 0600 "$DIR/config.yaml"
  echo "    config.yaml written (0600)"
else
  echo "    config.yaml kept"
fi

if [ "$NO_SERVICE" = "0" ] && command -v systemctl >/dev/null 2>&1; then
  UNIT=/etc/systemd/system/kanjia.service
  cat >"$UNIT" <<EOF
[Unit]
Description=kanjia NVR daemon
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=$RUN_USER
Environment=KANJIA_CONFIG=$DIR/config.yaml
ExecStart=$DIR/bin/kanjiad -config $DIR/config.yaml
Restart=on-failure
RestartSec=3
LimitNOFILE=65536
Nice=-5
IOSchedulingClass=best-effort
TimeoutStopSec=20

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable kanjia >/dev/null
  systemctl restart kanjia
  echo "==> service kanjia restarted"
fi

# Wait for the API, then report the bootstrap password if this was a fresh DB.
for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:$PORT/api/health" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

echo
echo "health: $(curl -fsS "http://127.0.0.1:$PORT/api/health" 2>/dev/null || echo 'unreachable')"
if [ -f "$DIR/initial-admin.txt" ]; then
  echo "first-run admin (delete the file after changing the password):"
  sed 's/^/    /' "$DIR/initial-admin.txt"
fi
echo "UI: http://<host>:$PORT/"
