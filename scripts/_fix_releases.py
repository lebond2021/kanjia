#!/usr/bin/env python3
"""Rewrite every GitHub release body with correct UTF-8 notes.

The old scripts/release.ps1 stored its default notes as a literal inside a
UTF-8 .ps1 file. Windows PowerShell 5.1 reads BOM-less scripts as ANSI (GBK on
this machine), so the literal was already mojibake before it reached gh, and
every release body ended up unreadable.

Usage:  py -3 scripts/_fix_releases.py [--dry-run]
"""
import subprocess
import sys
import tempfile
from pathlib import Path

NOTES = {
    "v0.1.0": """首个版本：单二进制的小米摄像头 NVR。

- 多镜头同时录制、回放与直播，录像按天分目录，自动清理
- 事件检测：运动 / 人 / 车 / 宠物，缩略图 + 事件切片
- 人脸识别：候选池、人物库、事件内识别
- 共享与权限、分时段计划、按类型保留策略
- 前端零依赖，直接由二进制内嵌

下载 `kanjiad-linux-amd64`，校验 `kanjiad-linux-amd64.sha256`，安装步骤见 README 的「快速开始」。""",
    "v0.1.1": """性能：静止帧跳过推理。

- AI 推理按需执行，画面没动就不跑 YOLO
- 三路 1080p 实测 CPU 76% → 11%（单核），RSS 349 MB → 247 MB
- 新增 `docs/performance.md`，记录测量方法与为什么不换语言重写""",
    "v0.1.2": """事件页显示日期。

- 事件按天分组，带「今天 / 昨天 / 12 月 1 日 周一」分隔
- 卡片时间今天只显示 `HH:MM`，跨天补 `MM-DD HH:MM`，跨年补年份
- 合并事件显示 `开始 – 结束`，不再出现倒序""",
    "v0.1.3": """排除区真正作用于 AI。

- 检测框过半落在排除区就丢弃，其余框必须压住画面里真的变化了的格子
- 整帧变化全在排除区时不再放行（旧逻辑会把它当成「运动检测关闭」）
- 掩码改成原子读，AI 循环与镜头循环不再共享裸字段
- `/api/lenses/{id}/zones` 新增 `applied` / `mask_bits` / `masked_cells`""",
    "v0.1.4": """人脸只收属于人的脸。

- 整帧按原始像素检测，不再先裁黑边；黑边判定收紧，夜间暗房间不会被裁掉左侧
- 质量闸门按帧像素量尺寸，裁剪放大再也绕不过去
- 脸必须落在人框内、人框够宽、脸部亮度够，挂钟和电视里的人不再进候选池
- `(event_id, thumb_path)` 唯一索引，同一张脸不再重复入库
- 设置页「试一张照片」支持「用当前画面试一次」，并显示这张脸会不会进候选池""",
    "v0.1.5": """运动检测灵敏度。

- 格均值差阈值 10 → 6 级，远景走动不再被当成噪声
- 新增「实时运动量」读数：最近分数、变化格数、累计帧、最近触发
- 说明为什么某段时间没有事件（画面确实没动）""",
    "v0.1.6": """运动检测改为 16×16 网格。

- 一格从 120×120 像素变成 60×60，15 米外的人也能推动格均值
- 阈值语义不变（变化格占未屏蔽格的比例），默认 0.03 → 0.008
- 排除区仍是 8×8，一个排除格覆盖 2×2 个检测格""",
    "v0.1.7": """文案修正。

- 实时运动量卡片里的「阈值×64」改为「阈值×256」，与 16×16 网格一致""",
    "v0.1.8": """Docker 部署补齐硬件编码。

- 镜像补装 VA-API 驱动（intel-media-va-driver / i965-va-driver / vainfo），
  修复容器里 `Failed to initialise VAAPI connection: -1`
- 探测失败时给出可操作原因：缺驱动还是没权限访问 `/dev/dri/renderD128`
- 「当前生效」显示 `h264_vaapi（GPU）` / `libx264（CPU）`
- `deploy.py --docker` 一条命令完成构建与重启""",
}

FOOTER = """

---
资产：`kanjiad-linux-amd64`（linux/amd64）与 `kanjiad-linux-amd64.sha256`。
升级：`scripts/build.ps1` → `py -3 scripts/deploy.py --password <ssh密码> --docker`。"""


def main():
    dry = "--dry-run" in sys.argv
    tags = subprocess.run(["gh", "release", "list", "--limit", "50", "--json", "tagName"],
                          capture_output=True, text=True, check=True).stdout
    import json
    existing = [r["tagName"] for r in json.loads(tags)]
    for tag in sorted(NOTES):
        if tag not in existing:
            print(f"{tag}: no such release, skipped")
            continue
        body = NOTES[tag] + FOOTER
        if dry:
            print(f"{tag}: would set {len(body)} chars")
            continue
        with tempfile.NamedTemporaryFile("w", suffix=".md", delete=False, encoding="utf-8") as fh:
            fh.write(body)
            path = Path(fh.name)
        try:
            r = subprocess.run(["gh", "release", "edit", tag, "--notes-file", str(path)],
                               capture_output=True, text=True)
        finally:
            path.unlink(missing_ok=True)
        if r.returncode != 0:
            print(f"{tag}: failed {r.stderr.strip()}")
            return 1
        print(f"{tag}: ok")
    return 0


if __name__ == "__main__":
    sys.exit(main())
