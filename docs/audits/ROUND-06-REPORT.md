# Round 06 报告 — 生产录像完整性、消费者故障隔离、索引对账与持续运行验收

日期：2026-12-10（时区 Asia/Shanghai，所有时间戳均为本地时间）
源码基线：起点 `a73b36f`（v0.36.2），终点见 §5
生产版本：升级前 v0.36.2 (c2d75f1)，升级后 **v0.36.3 (496176b)**

## 1. 执行摘要

| 项 | 结果 |
|---|---|
| 生产是否在正常录像 | 是。升级后 3 台摄像头 4 个镜头全部连接，3 个应录像镜头持续落盘，0 次 `record_gap` |
| 最严重的历史结论 | **被推翻**：Round-05 报告"单镜头 3276 条索引指向缺失文件"是统计口径错误，真实缺失为 0 |
| 本轮修的缺陷 | 观看者可以触发整台摄像头重连（v0.36.2 看门狗不区分消费者），已隔离为 `KindViewer` |
| 断流计时 | 换成按会话代次，实测真实断流 ≈6.3 秒；旧口径把同一现象报成 0.02 秒 |
| 部署 | v0.36.3 已发布、已部署，pre 检查 11 项、post 验收 16 项全通过 |
| 新增工具 | `scripts/deploy_guard.py`（防再次空库启动），`check_secrets.py` 缺 docker 记 SKIP 而非失败 |
| 未完成 | 2h/24h 长跑只有自然运行（不足 2 小时，INCOMPLETE）；观看者饥饿未在生产复现；主辅码流未做 |
| 本地资源 | 容器峰值 4 个（预算 6），测试录像 3.99 GB（预算 5 GB），`runs/` 合计 5.32 GB |
| 下一轮建议 | 见 §8 |

本轮不以增加功能为目标：代码改动 13 个文件、+894/−44 行，其中产品代码 6 个文件，其余是测试、脚本与文档。

## 2. 生产运行报告

### 2.1 版本与运行窗口

| 项 | 值 |
|---|---|
| 升级前 | `kanjia v0.36.2 (c2d75f1)`，镜像 `sha256:165b2934…` |
| 升级时间 | 2026-12-10 14:49:04（容器重建，一次计划内重启）|
| 升级后 | `kanjia v0.36.3 (496176b) linux/amd64 go1.26.12` |
| 镜像 | `sha256:2e0433a34975486eacca1a814d417152ae722a826c4c648872a58ce67b48e2f7` |
| 启动 | `2026-12-10T06:49:03Z`（= 14:49:03 CST），`restarts=0` |
| 观察窗口 | 14:49 → 15:03（约 14 分钟）；更长的自然运行留待后续会话累计 |
| 健康 | `/api/health` `{"ok":true}`，容器 `Up (healthy)` |
| 资源（稳定态）| CPU ≈61%（单核百分比，即约 0.6 核 / 16 核），RSS 1.13 GiB，pids 482，宿主机 load 2.36 |
| 磁盘 | 695 GB 可用（26% 使用）|

启动日志关键行：

```
msg=starting version="kanjia v0.36.3 (496176b) linux/amd64 go1.26.12" config=… data_dir=/vol5/1000/kanjia
msg="storage: recordings volume verified" … volume="…-0 (btrfs at /vol5/1000/kanjia)"
msg="camera started" ×3    msg="miss: connected" ×4 (quality=hd ×3, sd ×1 via p2p wan)
msg="face scan: worker started" batch=3 idle_wake=5m0s
```

没有 `first administrator created`（空库信号），没有 `storage: identity recorded`（说明是同一存储卷，不是重新记录）。

### 2.2 按镜头状态

| 镜头 | 启用 | 配置录像 | 应当录像 | 升级后 |
|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 是 | 是（continuous，300 s）| 是 | 连接、落盘、分段正常轮转 |
| `14e50f073c83a0d2#2` | 是 | 是 | 是 | 同上 |
| `4f83d53103567a43#1` | 是 | 是 | 是 | 同上 |
| `452e50038cb68949#1` | 是 | **否**（record=0）| 否 | 连接（cloud/p2p），不计入录像缺口 |

升级后 20 分钟内新出现 16 个 `.mp4`；最近闭合分段 `144456.mp4`（4.7 MB）与正在写的 `144905.mp4`（3.17 MB）。分段大小与 300 s 目标一致。

### 2.3 日志审计（v0.36.3 自部署起）

| 模式 | 次数 | 说明 |
|---|---|---|
| `no keyframe since` | 0 | 看门狗未触发 |
| `forcing reconnect` | 0 | 未发生强制重连 |
| `record_gap` | 0 | 无缺口告警 |
| `media recovered` | 0 | 无会话重启，所以没有代次恢复事件 |
| `recorder write failed` | 0 | |
| `level=ERROR` | 0 | |
| `level=WARN` | 3 | 2 条是我自己未鉴权探测新接口的 401，1 条是 `decode: dropped concealment frames count=1` |

覆盖范围说明：`docker logs` 保留上限 20m×5 文件，本次窗口 14 分钟，因此"没有故障日志"在这段时间内是可信的；超出该窗口的历史需要靠 `record_gap` 告警与分段连续性判断，不能据"日志里没有"推断"没发生"。

### 2.4 一个需要下一轮解释的观察

同一台主机上，v0.36.2 稳态测得 3 个 ffmpeg、CPU 26.7%；v0.36.3 启动后稳定在 **9 个 ffmpeg、CPU ≈61%**，6 次采样无一变化，`restarts=0`。

按命令行分类（`/proc/<pid>/cmdline`）：

- 3 个 `-vf fps=2,scale=960:960…`：移动侦测的降采样解码器；
- 6 个 `-flags low_delay -use_wallclock_as_timestamps 1 … -f ogg -i pipe:3`：该参数组合在仓库里只出现在 `internal/runtime/live.go:112`，即**实时/HLS 转码**进程。

结论与限制：这两组数字不是同口径（Round-05 的 26.7% 是部署后 2 小时采样，本轮 61% 是部署后 5–14 分钟采样），我不能据此宣称进步或回退；但 6 个实时转码进程的存在说明"观看者占用 CPU"是真实负担，而这与录像争抢 CPU。本轮未加"ffmpeg 启动原因"日志，因此无法把 6 个进程对应到具体浏览器/播放器，列为下一轮第一件事（见 §8 T1）。

## 3. 关键帧与消费者故障隔离

### 3.1 v0.36.2 的行为（核实结论）

`hub.starvedKeyframe()` 遍历**所有**订阅者，任何订阅者进入 `behind` 且等待关键帧超过 `KeyframeAfter`（30 s），就返回非零等待时间，`pump` 随即取消上游会话。订阅者类型当时只有一种：录像、AI 解码、HLS、RTSP 转发、WHEP、浏览器直播全部走 `Subscribe`。

因此答案是明确的：**升级前，一个普通观看者可以让整台摄像头的会话重启，从而中断同一台摄像头所有镜头的录像。** 证据是代码路径（`internal/hub/hub.go` 中 `starvedKeyframe` 无类型过滤 + 四个观看调用点都用 `Subscribe`），以及 v0.36.2 生产上"解码器掉队触发 38 分钟停录"这一同类事件。

### 3.2 本轮的修法

- `hub.Kind`：`KindRecord`（默认）与 `KindViewer`；`Subscribe` 语义不变，新增 `SubscribeViewer`。
- `starvedKeyframe()` 只统计 `KindRecord`；观看者落后不再触发上游重连。
- 观看路径切换：`internal/runtime/live.go`、`hls.go`、`rtsp.go`、`webrtc.go`；录像与 AI 保持 `Subscribe`（`runtime.go:530`）。
- 代价（明确记录）：观看者卡住时不再有"服务端帮忙踢一脚"。若确实需要踢活摄像头，用 `POST /api/cameras/{id}/restart`，而不是让一个浏览器标签页决定。

### 3.3 回归测试（`internal/hub/consumer_kind_test.go`，8 个）

1. `TestViewerStarvationNeverRestartsTheCamera` — 观看者饥饿 5 秒，上游只打开 1 次；
2. `TestRecordingStarvationStillRestartsTheCamera` — 录像饥饿仍会在门限后重连；
3. `TestViewerStallLeavesTheRecorderRecording` — 观看者停滞时录像仍在收帧；
4. `TestKeyframeReleasesAStalledConsumer` — 关键帧到达后恢复投递；
5. `TestClosedConsumerIsForgotten` — 关闭的消费者不再计入停滞；
6. `TestSubscribeDefaultsToRecordingKind` — 旧调用不会因类型默认值反转行为；
7. `TestRepeatedViewerCongestionDoesNotReopenTheCamera` — 连续拥塞不放大成重连风暴；
8. `TestHubCloseDetachesEveryConsumer` — 关闭时全部消费者解除。

**修复前失败证据**：把 `if sub.kind != KindRecord { continue }` 去掉后，`TestViewerStarvationNeverRestartsTheCamera` 在 1.51 s 失败：`upstream opened 2 times, want 1: a viewer must not restart the camera`。恢复后通过（1.518 s）。

### 3.4 已知限制

- 本地 1 KB/s 慢消费者实验**没有**复现观看者饥饿：`viewers_stalled` 全程 0，ffmpeg 与 socket 缓冲吃掉了 45 秒的数据量。所以隔离性的证据是单元测试，不是该实验；实验本身记录为"未复现"。
- 观看者仍然消耗 CPU（§2.4 的 6 个转码进程），本轮只隔离了"重连"这一种影响，没有隔离 CPU/IO。
- 米家设备没有可靠的"请求关键帧"能力，录像侧拿不到关键帧时仍然只能重连上游。

## 4. 录像索引对账

### 4.1 只读对账（未写库）

方法：`sqlite3` 只读打开（`file:...?mode=ro`），按镜头统计 `segments` 行数，再与该镜头录像目录下的文件数对比；抽样每镜头最近 800 个文件调用 `os.Stat` 验证存在性。

| 镜头 | 索引行 | 文件 | 缺失行 | 抽样存在 |
|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 3329 | 3330 | 0 | 800/800 |
| `14e50f073c83a0d2#2` | 3308 | 3309 | 0 | 800/800 |
| `4f83d53103567a43#1` | 3391 | 3392 | 0 | 800/800 |
| 合计 | 10028 | 10031 | 0 | 2400/2400 |

`PRAGMA quick_check` = ok；录像目录 217,438,174,613 字节。

多出的 3 个文件是三个**正在写**的分段（有文件、未落库，属正常设计：行在分段闭合时写入）。

### 4.2 与 Round-05 的差异

Round-05 报告的"3412 行 / 3276 缺失"来自：按多天时间窗口统计索引行，却只数了当天的目录文件。两者不是同一集合，相减没有意义。本轮用"每镜头一行对一文件"的口径重算，结果为 0 缺失。

**修正记录**：`docs/audits/ROUND-05-REPORT.md` 中该结论作废；后续以本报告 §4.1 为准。Round-05 的索引先行删除顺序（v0.36.1）仍然保留，因为它防的是"崩溃时留下行、丢了文件"这一类未来问题。

### 4.3 是否修改了数据

没有。未删除、未更新任何行，未删除、未移动任何文件；未执行 `ReconcileRecordings` 的写入模式。因此也不需要为对账准备备份（升级备份 `kanjia-20261210-144719.db`，sha256 前 16 位 `24edb4b1c43c0e6f`，供升级回滚使用）。

## 5. 发布与部署记录

| 项 | 值 |
|---|---|
| 代码 commit | `496176b`（代码 `e88f5bc` + 文档 `496176b`）|
| tag | `v0.36.3` |
| Release | https://github.com/lebond2021/kanjia/releases/tag/v0.36.3 |
| 二进制 | `kanjiad-linux-amd64`，20,749,328 B，sha256 `a2cb8d978c90346fb0137ca3064f486b76bdf8485fdf4026836a6aae6703e86e`，`-version` = `kanjia v0.36.3 (496176b) linux/amd64 go1.26.12` |
| 本地镜像 | `kanjia:v0.36.3`，`sha256:0654d314714f27035c46e6cd0a0e2f20648cc6d3d8bfb82055ce2b2fdb55c58a` |
| 分发 | `docker save` + gzip，`kanjia-v0.36.3.tar.gz` 214,054,765 B，sha256 `475bf39d19432a61c8891380070a2bf6e99c4e108d0d9e27b21c402423c3cbfa`；上传后在生产主机实测同一 sha256 |
| 生产镜像 | `sha256:2e0433a34975486eacca1a814d417152ae722a826c4c648872a58ce67b48e2f7`（同一 tar 在不同存储驱动下 config digest 不同，属已知现象，两个 id 都记录）|
| Registry digest | N/A（token 无 `write:packages`）|
| 升级 | 14:49:04，`KANJIA_TAG=v0.36.3` + `docker compose up -d --no-build`；compose 备份 `docker-compose.yml.bak-0363-`（后缀因 PowerShell 命令替换失败为空，文件内容为升级前版本，已验证可读）|
| 前置检查 | `deploy_guard.py pre` 11 项全 PASS，含 `VACUUM INTO` 备份 |
| 后置验收 | `deploy_guard.py post` 16 项全 PASS（版本、restarts、无空库信号、data_dir、模型加载、quick_check、摄像头 3→3、人物 3→3、特征 14→14、标注 3→3、分段 10028→10029、最新分段 0.3 分钟前、近 10 分钟 ERROR 0）|
| 回滚方式 | `.env` 改回 `KANJIA_TAG=v0.36.2`（镜像仍在）|

**本轮新发现的发布工程缺陷**：`docker/entrypoint.sh` 丢弃了传给容器的参数，所以 `docker run <image> -version` 不会打印版本，而是**启动一个守护进程**（对着空库写出默认配置、创建管理员）。这既是 smoke check 失效，也很像 v0.36.0 那次空库事故的同类陷阱。已在 `0a66e25` 修复（有参数则透传），验证：`docker run --rm <image> -version` 正确输出 `kanjia v0.36.3-fix (496176b)` 且不再启动服务。该修复**晚于 v0.36.3 标签**，因此不在本次部署镜像内，随下一个版本发布——不移动已发布 tag。

## 6. 测试报告

| 检查 | 命令 | 结果 |
|---|---|---|
| 编码 | `python3 scripts/check_encoding.py` | 729 文件，0 问题 |
| 凭据 | `python3 scripts/check_secrets.py --all` | 主机 6180 项 / 容器 6178 项，0 findings；容器内 docker CLI 缺失记 SKIP |
| 构建 | `go build ./...` | 通过 |
| vet | `go vet ./...` | 通过 |
| 全量测试 | `go test -count=1 -p 4 ./...` | **584 PASS / 0 FAIL / 6 SKIP** |
| race | `go test -race ./internal/{hub,recorder,runtime,store,httpapi}/` | 全部通过，无 DATA RACE |
| JS 语法 | `python3 scripts/check_js_syntax.py` | 20 文件，0 问题 |
| 真实媒体（ffmpeg 5.1.9）| `go test -run 'TestExtractorDecodes\|TestFrameAt'` | 6/6 PASS（2 解码 + 4 取帧），即上面 6 个 SKIP 在本机环境下确实通过 |

跳过项：6 个都与 ffmpeg 相关（`TestExtractorDecodesH264/HEVC`、`TestFrameAt*`），在未装 ffmpeg 的环境里显式 SKIP 而不是静默通过；本次已在装有 ffmpeg 5.1.9 的镜像里重跑并全部通过（brief §十 要求本轮重验真实媒体路径，已执行）。

未执行：浏览器端 E2E（本轮未改播放器与前端资源，按 §十"若涉及播放器/API 行为才做最小浏览器测试"跳过）；线上 CI 状态未查询（本地门禁与远端 CI 分别记录，本轮只有本地）；`govulncheck` 本轮未重跑（依赖未变，按"合理周期"留到下一轮）。

新增测试：`internal/hub/consumer_kind_test.go`（8 个）。修改测试：无（`check_secrets.py` 的 SKIP 语义调整不涉及测试）。

## 7. 本地资源报告

| 项 | 预算 | 实际 |
|---|---|---|
| CPU | ≤4 核等效 | 未做硬限制。容器构建与测试串行执行；最重的一次是 `go test -race`（store 112 s）。**无法给出整机 CPU 峰值**（未采样），写 N/A |
| 内存 | ≤6 GiB | 未硬限制；媒体实验室（MediaMTX + 2 路合成流 + NVR）实测容器合计约 1.1 GiB。峰值未采样，N/A |
| 容器 | ≤6 | 峰值 4（`kj-rtsp` + `kj-pub1` + `kj-pub2` + `kj-nvr`），结束后全部清理 |
| 合成流 | 1–2 路 | 2 路（H.264 1280×720 + HEVC）|
| 测试录像 | ≤5 GB | 3.99 GB（`runs/` 下 `*.mp4`）|
| 新增磁盘 | ≤10 GB | `runs/` 合计 5.32 GB（含镜像 tar 214 MB）|
| 单次媒体实验 | ≤30 分钟 | `up` + 指标观察 + 慢消费者 45 s + 20 次重连（约 26 分钟），在预算内 |
| 重连次数 | 10–20 | 20 次 |

脚本：新增 `scripts/deploy_guard.py`（生产用，保留）；本轮一次性脚本 `runs/r06/{gate,release_prep,build_binary,media_tests,proc_top,prod_sample,ffmpeg_kinds,secrets_modes}.sh` 留在 `runs/`（git 忽略），未合并进通用工具，因为它们都是"一次性取证"，不适合做成常驻命令。

清理：媒体实验室容器与网络已删除；临时镜像 `kanjia:check-entrypoint` 已删除；本地保留 `kanjia:v0.36.2`（回滚参考）、`kanjia:v0.36.3`（当前发布）、`kanjia:r06`（本轮实验室镜像，可删，未删以免重跑实验需要重建）。其他项目的容器/卷未触碰。

## 8. 风险与下一轮建议

残余风险（按严重度）：

1. **观看者消耗 CPU 未被隔离**（§2.4）：6 个实时转码进程与录像抢 CPU；本轮只隔离了重连。
2. **长跑不足**：v0.36.3 只运行了十几分钟，2h/24h 均为 INCOMPLETE；`KeyframeAfter` 的误触发率需要长时间样本。
3. **入口脚本参数透传缺陷**已修但未随镜像发布（`0a66e25` 晚于 tag）。
4. **主辅码流未做**：仍是 `min(lens.Quality)` 一路给所有消费者。
5. **索引一致性只做了只读对账**，没有墓碑机制，崩溃窗口仍在（概率极低）。

下一轮建议（3–5 项）：

- **T1 给 ffmpeg 启动加原因日志**（`reason=camera/lens/kind`），把 §2.4 的 6 个进程对应到具体消费者；顺带回答"v0.36.2 为什么是 3 个"。
- **T2 观看者资源配额**：每镜头实时转码进程数上限 + 转码分辨率/码率按订阅者分级；录像路径不受观看者进程数影响。验收：4 个观看者同时打开时，录像进程数、录像码率、分段时长不变。
- **T3 发布 v0.36.4**：带上 `0a66e25`（入口透传）与 T1/T2 的修复；一次计划内升级。
- **T4 长跑与重连统计**：在生产累计 ≥24 小时，统计 `media recovered` 的 `down_ms`/`first_frame_ms` 分布与 `KeyframeAfter` 触发次数；本地 20 次重连已建立基线，生产用自然重连。
- **T5 主辅码流**：给订阅者加 `quality` 参数，录像固定主码流，观看者默认辅码流；改 `runtime.go:428-429` 的 `min()` 与 `roleFor`。
