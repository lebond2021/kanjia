# kanjia（看家）

自托管的家庭 NVR：一个进程、一个二进制，接管米家与标准 RTSP 摄像头，负责连续录像、事件检测与回放。

当前版本：**v0.36.18** · [发布记录](https://github.com/lebond2021/kanjia/releases)

- **自托管**：配置、数据库、录像、模型都在自己的机器上，不经过第三方云。
- **摄像头**：米家（MIoT / MISS / CS2）与标准 RTSP 摄像头共用一套镜头模型。
- **录像与回放**：连续录像 + 事件索引 + 时间轴回放，导出不转码。

## 功能

### 实时

- 多路直播，默认 720p H.264；可切原画，HEVC 直通不转码。
- 切到别的页面直播不断，回来接着看，不用重新起流。
- 全屏监看：四宫格与轮播。
- 有音轨的摄像头可以单独开关声音，页面默认静音。
- 省流档：窄链路上降分辨率与码率，先保画面连贯。
- HLS 地址可以直接给外部播放器（见支持矩阵）。

### 录像

- 原码流直存，不转码，不重复编码。
- 连续录像，或「有动静才录」：内存里留 6 秒前摇，静止 20 秒收尾，静止时盘上不落空段。
- 按 10 分钟分段，关键帧对齐；进程被杀后，已写完的段仍可播。
- 逐段索引，回放精确跳转，读文件走 HTTP Range。
- 按类型保留与容量上限；老录像可归档到第二块盘或网络挂载。
- 存储巡检与索引对账，能看出哪一段缺了。

### 事件与检测

- 运动检测：16×16 格均值差，阈值与冷却可调。
- AI 检测：person / vehicle / pet，按类型分别设阈值。
- 区域规则：兴趣区、越线、停留三类，画在真实画面上。
- 排除区 8×8 涂选，同时作用于运动与 AI。
- 事件带框缩略图、pre/post 切片、已处理标记、批量删除。
- 人脸库：从候选脸录入、按人通知、回扫历史录像。
- 通知：MQTT（Home Assistant 自动发现）、Webhook（HMAC-SHA256）、邮件、ntfy / Telegram。

### 回放与导出

- 时间轴 + 段列表 + 5 分钟分桶的事件密度条。
- 按事件类型筛选，`n` / `p` 跳上一条 / 下一条。
- 跨段导出成一个 MP4，`-c copy`，不转码。
- 导出交给浏览器原生下载，大文件不整段读进标签页内存。
- 时间轴下方一条 12 格预览带，每格两小时取一帧。

### 多镜头

- 一个相机 → 若干通道（镜头），每个镜头有自己的录制、检测、排除区与区域规则。
- 多镜头同步回放（实验）：一条时钟驱动最多 4 路，没有录像的那一路会明确写「没有录像」。
- 共享看板：免登录只读，可换链、停用、设过期。
- 手机 PWA：加到桌面后按 App 使用。
- 安卓 App（手机 / 安卓 TV）：自动发现服务端、2×2 直播、遥控器操作，只读。

### 设置与运维

- 首次登录强制改密；支持两步验证（TOTP）。
- 多账号与只读角色，登录设备列表与单会话吊销。
- API 密钥（read / write scope），给脚本和第三方用。
- 告警四条硬信号：相机离线、录像中断、磁盘水位、SMART 故障。
- 审计日志（谁改过什么）、诊断包（自动脱敏）、备份与恢复。
- `/metrics` 暴露给 Prometheus。

## 支持矩阵

| 能力 | 状态 | 说明 |
| --- | --- | --- |
| 米家摄像头接入（MIoT / MISS / CS2） | 正式 | 扫码、passToken 或 refresh_token 登录；会话自动重连 |
| 标准 RTSP 摄像头 | 正式 | H.264/H.265 原码直存；摄像头带音轨时一并写入 Opus（v0.36.12 起），没有音轨就不声明音轨 |
| 连续录像与分段索引 | 正式 | 关键帧对齐，断电可播，逐段索引 |
| 运动检测与事件 | 正式 | 网格均值差 + 冷却，事件带缩略图与切片 |
| 人脸库与回扫 | 正式 | 检测、对齐、特征提取都在本机；可回扫历史录像 |
| 回放、时间轴、跨段导出 | 正式 | 走 Range 读原文件，导出 `-c copy` |
| 多镜头同步回放 | 实验 | 入口在回放页，`#/sync` 仍可直接打开 |
| 共享转码（多观看者复用一个编码器） | 实验 | 默认关闭，需 `stream.shared_transcode: true` |
| 主辅码流双路接入 | 计划 | 同一相机的主码流与辅码流分别接入；当前每个镜头只接一条 |
| HLS / WebRTC 输出 | 部分 | WebRTC 仅内网实验 |

## 安装

```yaml
services:
  kanjia:
    image: kanjia:v0.36.18
    ports: ["8600:8600"]
    volumes: ["/path/to/kanjia:/data"]
    restart: unless-stopped
```

- 不要设 `KANJIA_DATA_DIR`：它会覆盖 `config.yaml` 里的 `data_dir`，让容器对着空库启动。
- 端口 8600 是 Web UI 与 API。
- 小米取流库与 ONNX Runtime 属 BYOB，不随镜像分发；缺了进程能起，但不会建立摄像头会话。

首次启动会在数据目录生成 `initial-admin.txt`（0600），日志里也打印一次初始口令。**首次登录后必须改密**，改完删掉该文件。

数据目录：`<data_dir>/` 下是 `config.yaml`、`bin/kanjiad`、`lib/`（小米库与 ONNX Runtime）、`models/`、`data/`（`kanjia.db`、`recordings/`、`thumbs/`、`clips/`、`faces/`、`cache/`）。

## 升级 / 备份 / 回滚

**升级**

- 先做一致性备份，再换镜像；数据库变更只加列，旧库启动时自动补齐。
- 升级前后检查与验收清单见 [docs/production-runbook.md](docs/production-runbook.md)。

**备份**

- SQLite 用 `VACUUM INTO` 导出，不要直接复制 `-wal` 中的库。
- 配置、数据库、录像目录一起备份才算完整。

**回滚**

- 镜像回退到上一个 tag 即可；新增的列对旧版本是多余的，数据目录不用回退。
- 版本与发布资产的对应关系见 [docs/release-process.md](docs/release-process.md)。

## 已知限制

- RTSP 音频需要摄像头自带音轨；没有音轨的摄像头不会声明音轨。
- RTSP 音画同步还没通过验收：现有合成源经 RTSP 一跳后每条连接带 41–578 ms 不等的接入偏移，不能作为基准，≤200 ms 判据仍是 NOT_RUN；生产是米家路线，不受这条影响。
- 共享转码默认关闭，开启前需要自测。
- 告警是窗口不是门限：录像停写 45 秒门限 + 30 秒巡检，实测 45–75 秒才报。
- RTSP 声音的完整性取决于摄像头本身：合成推流器每分钟约 7.6 秒没有音频包，这类空洞会原样进录像。
- 窄屏（≤390px）以可用为准，不做像素级排版承诺。
- 云台方向盘只对 `source: miss` 的相机可用；预置位、校准、追踪两种引擎都能用。
- 对讲（音频上行）没做：取流库没有发送入口。
- 车牌识别没做：当前摄像头清晰度不足，OCR 命中率不可用。

## 文档索引

- [docs/production-runbook.md](docs/production-runbook.md) — 部署形态、升级前后检查、回滚、日志审计。
- [docs/release-process.md](docs/release-process.md) — 提交规范、版本策略、发布流程与资产身份。
- [docs/resource-retention.md](docs/resource-retention.md) — 录像保留、容量与清理策略。
- [docs/ui-ux-guidelines.md](docs/ui-ux-guidelines.md) — 界面规范、状态词表与无障碍检查表。
- [docs/ui-feature-map.md](docs/ui-feature-map.md) — 功能 ↔ 接口 ↔ 前端入口对照。
- [docs/development-workflow.md](docs/development-workflow.md) — 本地开发、门禁与提交。
- [docs/design-notes.md](docs/design-notes.md) — 设计取舍与踩坑记录。
- [docs/audits/](docs/audits/) — 每轮审计报告与统一问题登记册。

## 许可证

MIT，见 [LICENSE](LICENSE)；第三方组件与参考项目见 [NOTICES.md](NOTICES.md)。
