#!/usr/bin/env bash
# 获取小米摄像头闭源库 libmiot_camera_lite.so（BYOB，本项目不分发该文件）。
#
# 用法：
#   ./scripts/fetch_miloco_lib.sh <dest-dir>                  # 从官方渠道下载
#   MILOCO_SRC=/path/to/libmiot_camera_lite.so ./scripts/fetch_miloco_lib.sh <dest-dir>
#   ./scripts/fetch_miloco_lib.sh <dest-dir> path/to/sdk.zip  # 从本地 zip 中提取
#
# 许可：该库版权属小米科技，适用 Xiaomi Miloco License Agreement，禁止随第三方产品再分发。
set -euo pipefail

DEST="${1:-./lib}"
ZIP_SRC="${2:-}"

mkdir -p "$DEST"
LIB="$DEST/libmiot_camera_lite.so"

verify() {
  local f="$1"
  [ -f "$f" ] || return 1
  local magic
  magic=$(head -c 4 "$f" | od -An -tx1 | tr -d ' \n')
  [ "$magic" = "7f454c46" ] || return 1
  # 该库导出表被裁剪，用字符串特征确认
  grep -aq "miot_camera_init" "$f" || return 1
  return 0
}

if [ -n "$ZIP_SRC" ]; then
  echo "== extracting from $ZIP_SRC"
  TMP=$(mktemp -d)
  unzip -q -o "$ZIP_SRC" -d "$TMP"
  FOUND=$(find "$TMP" -name 'libmiot_camera_lite.so' -path '*linux*x86_64*' | head -1)
  [ -n "$FOUND" ] || FOUND=$(find "$TMP" -name 'libmiot_camera_lite.so' | head -1)
  if [ -z "$FOUND" ]; then echo "!! 压缩包里没有 libmiot_camera_lite.so" >&2; exit 1; fi
  cp -v "$FOUND" "$LIB"
  rm -rf "$TMP"
elif [ -n "${MILOCO_SRC:-}" ]; then
  echo "== copying from \$MILOCO_SRC"
  cp -v "$MILOCO_SRC" "$LIB"
else
  CANDIDATES=(
    "https://github.com/XiaoMi/xiaomi-miloco/raw/main/miloco_sdk/libs/linux/x86_64/libmiot_camera_lite.so"
    "https://github.com/XiaoMi/xiaomi-miloco/raw/main/libs/linux/x86_64/libmiot_camera_lite.so"
    "https://github.com/dairoot/miloco-sdk/raw/main/miloco_sdk/libs/linux/x86_64/libmiot_camera_lite.so"
  )
  ok=0
  for url in "${CANDIDATES[@]}"; do
    echo "== trying $url"
    if curl -fL --connect-timeout 10 --max-time 300 -o "$LIB.part" "$url"; then
      if verify "$LIB.part"; then mv "$LIB.part" "$LIB"; ok=1; break; fi
      echo "   -- 下载内容校验失败，继续尝试下一个来源"
    fi
  done
  rm -f "$LIB.part"
  if [ "$ok" -ne 1 ]; then
    cat >&2 <<'EOF'
!! 自动下载失败。请手动获取（任选一种）：
   1) 从小米 miloco 仓库或 miloco-sdk 发布包中取出 miloco_sdk/libs/linux/x86_64/libmiot_camera_lite.so
   2) 从已安装同类产品的机器上复制（注意遵守其许可）
   然后执行：
       MILOCO_SRC=/path/to/libmiot_camera_lite.so ./scripts/fetch_miloco_lib.sh <dest-dir>
   或：
       ./scripts/fetch_miloco_lib.sh <dest-dir> /path/to/sdk.zip
EOF
    exit 1
  fi
fi

if verify "$LIB"; then
  chmod 0644 "$LIB"
  echo "== ok: $LIB ($(stat -c %s "$LIB" 2>/dev/null || wc -c < "$LIB") bytes)"
  echo "   在 config.yaml 中设置 xiaomi.lib_dir 指向该目录，或启动时加 -lib <dir>"
else
  echo "!! 校验失败：$LIB" >&2
  exit 1
fi
