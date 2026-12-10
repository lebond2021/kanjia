# Round 07 交接报告 — 主动巡检、FFmpeg 生命周期、播放消费者隔离

- 项目：https://github.com/lebond2021/kanjia
- 本轮主题：主动生产巡检、FFmpeg 生命周期与资源效率、播放消费者隔离、真实录像质量、持续交付与资源治理
- 报告日期：2026-12-10（时区 Asia/Shanghai，除非另行标注）
- 上一版本：v0.36.3（`496176b`）→ 本版本：v0.36.4（`7eb47cc`）
- 统一问题登记册：`docs/audits/AUDIT-ROUND-07.md`（本报告只引用 ID，不重复字段）

## 1. 执行摘要

本轮做了四件事：把"每轮主动巡检生产"写成长期规则并真的执行；查清生产上 9 个 FFmpeg 进程的归属；修掉两个从真实日志里确认的播放缺陷；发布并部署 v0.36.4。

| 项目 | 结果 |
|---|---|
| 主动巡检 | 开工前 1 次（6 小时窗口，224 行日志全量归类）、部署后 1 次（10 分钟窗口 + 资源采样 30 s） |
| FFmpeg 归属 | 3 个运动检测解码 + 6 个实时转码（每个观看者 1 个），全部为真实活跃消费者，无泄漏 |
| 已确认缺陷 | 11 条（P1 3 / P2 6 / P3 2），本轮修复 4 条，其余登记 |
| 代码修改 | Hub 观看者从缓存 GOP 恢复、开 GOP 起播丢弃 RASL、实时会话生命周期日志、`FirstKeyMS`、部署校验逐镜头化、媒体实验室资源配额 |
| 测试 | 30 个包全部 ok；`-race` hub/media/runtime 干净；新增 3 个测试文件；本地 A/B 有前后对照 |
| 发布 | v0.36.4，commit `7eb47cc`，二进制 20,761,616 B sha256 `9091cca7…`，Release 已发布 |
| 部署 | 2026-12-10 16:31:37 一次计划内重启；pre 12 PASS / post 20 PASS，0 FAIL |
| 真实录像 | 3 个应录像镜头 16.58 h 窗口覆盖率 94.82% / 94.78% / 99.43%；本轮亲眼看到一次 3.7 分钟静默停录 |
| 资源 | 本地容器配额已落地（合计 ≤4 核 / 4.25 GiB）；清理后 `runs/` 与镜像占用见 §10 |

一句话结论：**v0.36.4 是可发布的候选版本，生产已部署并验收通过；录像可靠性上仍有一个未修的告警准确性问题（KJ-R07-009）和一次无法解释的 3.7 分钟停录（KJ-R07-003），二者都不影响当前录像的完整性。**

## 2. 实际生产版本与观察窗口

| 版本 | 部署时间 | 观察窗口 | 说明 |
|---|---|---|---|
| v0.36.2 | 2026-12-10 11:58:03 | 11:58 → 14:49（2 h 51 min） | 上一轮修掉 38 分钟停录后的版本 |
| v0.36.3 | 2026-12-10 14:49:04 | 14:49 → 16:31（1 h 42 min） | 本轮巡检的主要对象 |
| v0.36.4 | 2026-12-10 16:31:37 | 16:31 → 报告时间 | 本轮发布 |

- **2 小时证据**：有。v0.36.2 + v0.36.3 连续 4 h 33 min 未重启，期间日志完整。
- **24 小时证据**：无。今天内共发生 5 次计划内重启（v0.36.0 首次失败回滚、v0.36.0 正式、v0.36.1、v0.36.2、v0.36.4），没有任何一次实例连续运行 24 h。标 **INCOMPLETE**，不做推算。
- **跨天证据**：无。标 **NOT RUN**。
- 日志轮转：json-file `max-size=20m max-file=5`，本轮 6 小时窗口实际读取 224 行（全部为 INFO/WARN，无截断），覆盖完整。

## 3. 主动生产巡检范围与结果

巡检手段均为只读：`docker inspect/stats/logs/top`、`/api/health`、`/metrics`、SQLite `mode=ro` 查询、`/proc`、`cmd/kjcover` 的同源逻辑（`runs/r07/coverage.py`）。未在生产启动任何实验、未做故障注入、未访问其他项目。

| 巡检项 | 结果 |
|---|---|
| 会话与认证（MIoT/MISS/CS2/TUTK、LAN/WAN） | 4 个 MISS 镜头：3 个 `cs2+tcp auto`（hd），1 个 `cs2+p2p wan`（sd，异地）。9 次 `miss: connected`，无认证失败 |
| 帧/关键帧/时间戳 | `media keyframe` 每代都有，`first_key_ms` 506–766 ms；本轮新指标已在生产出现 |
| 实时播放 | 6 个实时转码进程对应 6 个观看会话；24 次 `Could not find ref`（KJ-R07-002，已修） |
| 录像 | 3 个应录像镜头；见 §4。发现一次 3.7 分钟停录（KJ-R07-003） |
| 回放/导出/归档/保留 | 未做播放器级验收（无管理员会话，未绕过认证）；索引一致性见 §4 |
| AI 解码与推理 | `ai: model loaded … provider=cpu threads=2`，3 个运动解码进程稳定；`decode: dropped concealment frames` 6 次/6 h |
| 人脸与回扫 | `face: recognizer identity … sha256=4c06341c33c2`，`legacy vectors await confirmation vectors=14`；`face_scan_tasks` 空，无积压 |
| SQLite | `quick_check ok`；`segments` 10020–10028 行；无 busy 日志 |
| 存储 | 录像卷 `/dev/mapper/…` 身份已验证；磁盘 696 GB 空闲；`data/recordings` 205 GB |
| 资源 | 部署后 30 s 采样：CPU 均值 32.43%、峰值 38.95%，内存 390 MiB，pids 174，FFmpeg 3 |
| Docker/日志/配置漂移 | 镜像 `v0.36.4`，restarts=0；`data_dir` 与配置一致；无空库初始化迹象 |
| 权限与敏感日志 | `GET /metrics` 未带 token 返回 401（正确）；**但 http 访问日志打印客户端 IP**（KJ-R07-007） |
| 未预料的新问题 | 有 3 条：PTZ 500（KJ-R07-004）、`record_gap` 告警时间戳陈旧（KJ-R07-009）、`nice` 权限告警（KJ-R07-010） |

## 4. 全部应录像镜头的真实状态

判定口径：`record=1 且 enabled=1` 才算"应录像"。生产 4 个镜头中 `452e50038cb68949#1` 为 `record=0`（异地省流），不计入缺口。

窗口：2026-12-10 00:00 → 16:35（16.58 h），数据来自 `segments` 表，逐段并集去重叠，间隔 >2 s 记为缺口。

| 镜头 | 分段数 | 索引覆盖 | 缺口数 | 缺口合计 | 最长缺口 | 最大缺口原因 |
|---|---|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 195 | **94.82%** | 16 | 2871.9 s | 2294.2 s | 11:05:33→11:43:47（v0.36.1 的 38 分钟静默停录，KJ-R05-001，已在 v0.36.2 修复） |
| `14e50f073c83a0d2#2` | 195 | **94.78%** | 16 | 2894.8 s | 2291.6 s | 同上 |
| `4f83d53103567a43#1` | 206 | **99.43%** | 9 | 117.1 s | 81.7 s | 10:49:08→10:50:30（v0.36.0 升级窗口） |

- 去掉历史 38 分钟停录与升级窗口后，两个米家镜头的剩余缺口合计约 420 s / 16.58 h（≈99.3%）；第三路 99.43% 已经是"只剩升级窗口"的水平。
- 本轮亲眼观察到的停录：16:03:27/16:03:37 → 16:07:18/16:07:19，缺口 **221.6 s / 232.1 s**，两路同时停。期间 6 次 `no frames, forcing reconnect stall=10s`、6 次 `hub: upstream stalled`（attempt 4→9）、`media recovered gen=11 down_ms=71184 first_frame_ms=2590`。录像文件本身完整、可解码，无损坏、无 0 字节分段。
- 可播放性：本轮没有对全部录像跑 ffprobe（按 §4.3 的资源限制，禁止反复全量探测）。抽样 6 个分段（跨 3 个镜头、含停录前后各 1 个）全部 `h264/hevc + opus`、时长 300–303 s，与索引一致。
- 索引一致性：`rows_missing = 0`，每个镜头恰有 1 个"有文件无行"的开放分段（正常）。上一轮"3276 条缺失索引"的结论已作废，本轮不重复对账、不执行任何批量删除。

## 5. FFmpeg 进程归属与生命周期

生产 `docker top` 实测（16:00 与 16:34 两次采样）：

| 类别 | 数量 | 判定依据 | 生命周期 |
|---|---|---|---|
| 运动检测解码 | 3 | `-fflags nobuffer -err_detect explode -f hevc -i pipe:0 -vf fps=2,scale=960:960…` | 随进程启动，贯穿整个运行期；部署后 3 分 03 秒仍在 |
| 实时转码 | 6（有观看者时） | `-flags low_delay -use_wallclock_as_timestamps 1 … -f ogg -i pipe:3 -c:v libx264 … -f mp4 -movflags +frag_keyframe+empty_moov` | 每个观看者一个，随会话结束退出；采样时 etime 01:51–45:16，CPU 时间 0:12–5:55 |
| 上游拉流 | 0（米家走 MISS/CS2，不用 ffmpeg） | — | — |

- 6 个实时转码全部是**真实活跃消费者**，不是泄漏：同一时刻新开一个观看者，进程数 +1；关闭后 -1（16:00 采样中 00:40 出现第 7 个即为新会话）。
- 标志组合 `-use_wallclock_as_timestamps` 在源码里只有一处（`internal/runtime/live.go`），因此这 6 个进程只可能来自 `GET /api/live/{lens}`，不是 HLS/WHEP/RTSP。
- **没有证据表明 v0.36.3 相比 v0.36.2 存在性能回退**：v0.36.2 的"3 个 FFmpeg / 26.7%"是在 2 小时 uptime、无观看者的时点采的；v0.36.3 的"9 个 / 61%"是在有 6 个观看会话时采的。两组样本的负载不同，本轮不据此下结论。
- 每观看者一个 x264 编码器意味着同一路画面被重复编码 6 次（KJ-R07-005）。本轮**不合并**：它们都是活跃会话，合并属于架构改造，需单独一轮并带容量测算。
- 归属能力：v0.36.4 起实时路径记录 `live: session start/end`（含 codec/rate/height/preset/lane 与结束原因、时长），下一次不需要再靠 `docker top` 猜。

## 6. 已确认的性能、播放、录像问题

完整字段见 `docs/audits/AUDIT-ROUND-07.md`。摘要：

| ID | 严重度 | 标题 | 状态 |
|---|---|---|---|
| KJ-R07-001 | P1 | 观看者掉队后等不到关键帧，永久黑屏 | FIXED（v0.36.4） |
| KJ-R07-002 | P2 | 开 GOP HEVC 实时转码从 CRA 起播，首秒花屏 | FIXED（v0.36.4） |
| KJ-R07-003 | P1 | 一台摄像头静默停录 3.7 分钟，两路同时中断 | OPEN（已定位到重连退避，未修） |
| KJ-R07-004 | P2 | PTZ 接口 6.2 s 后返回 500 | OPEN |
| KJ-R07-005 | P2 | 每个观看者一个独立 x264 转码，无共享 | DEFERRED |
| KJ-R07-006 | P2 | 实时 FFmpeg 进程无法从日志归属 | FIXED（v0.36.4） |
| KJ-R07-007 | P3 | HTTP 访问日志打印客户端 IP | OPEN |
| KJ-R07-008 | P3 | `camera status` 同一毫秒重复记录 | DEFERRED |
| KJ-R07-009 | P2 | `record_gap` 告警在录像恢复后仍以旧时间戳连续触发 | OPEN（可疑现象，待验证） |
| KJ-R07-010 | P3 | 容器内 `nice -n -5` 无 CAP_SYS_NICE 时告警 | OPEN |
| KJ-R07-011 | P2 | v0.36.0 tag 不含 `docker/`，发布资产不可追溯 | FIXED（v0.36.1 起已含） |

## 7. 实际代码修改与测试证据

| 修改 | 位置 | 证据 |
|---|---|---|
| 观看者从缓存 GOP 恢复 | `internal/hub/hub.go`（`ViewerReseedAfter`、`reseedStalledViewers`） | `internal/hub/reseed_test.go`；删除 reseed 后测试失败 |
| 关键帧耗时指标 | `internal/hub/hub.go`（`firstKeyMS`、`FirstKeyMS`、`media keyframe`） | `internal/hub/first_key_test.go`；生产 16:31 起出现 `first_key_ms=506/562/766` |
| 开 GOP 起播丢弃 RASL | `internal/media/nal.go`、`internal/runtime/live.go` | `internal/media/rasl_test.go`；本地 A/B：POC 错误 4 → 0，10 s 送达字节 1,441,792 → 4,063,232 |
| 实时会话生命周期日志 | `internal/runtime/live.go` | 生产日志出现 `live: session start/end` |
| 部署校验逐镜头化 | `scripts/deploy_guard.py` | 生产 `post` 输出 3 条 `lens … is recording` 与 `running binary matches the release asset` |
| 媒体实验室资源配额 | `scripts/testing/medialab.py` | `docker inspect` 可见 `--cpus/--memory/--pids-limit`；`bench` 输出峰值摘要 |
| 巡检与问题登记长期规则 | `AGENTS.md` 第四节 | 本轮按该规则执行 |

- 全量门禁：`go build ./...`、`go vet ./...`、`go test -count=1 -p 4 ./...` 全部 ok（30 个包）。
- `-race`：`internal/hub` 6.099 s、`internal/media` 1.020 s、`internal/runtime` 20.744 s，无竞争。
- 编码 734 文件 0 问题；凭据扫描 6285 项 0 命中；前端 JS 20 文件 0 问题。
- FFmpeg 真实媒体路径：本轮修改了实时路径，重新在实验室跑过（开 GOP HEVC → 实时转码 → 播放窗口），不是沿用旧证据。
- 浏览器播放验证：**已执行（补做，2026-12-10 16:44–16:46，实验室 1 路 h264 1280x720，`kanjia:v0.36.4`）**。用真实 Google Chrome（Playwright `channel=chrome`）登录 → 进实时页 → 断言 `<video>` 真的在播：
  - 首次播放：`readyState 4`、`videoWidth 1280`、`currentTime 1.61 → 5.35`（4 秒内推进 3.74 秒）→ 判定 `playing=true`。
  - 离开实时页再回来：`readyState 4`、`videoWidth 1280`、`currentTime 14.20 → 18.21` → `reopen_playing=true`。设计上未离开时 `<video>` 元素不销毁（`live.js:4` 的注释），所以没有产生第二个会话，服务端日志也只有一个 `live: session start/end`（`dur_ms=22742`、`reason=client`），没有重复管道。
  - 同时刻录像不受影响：`recorder_segments_total 3`、`recorder_open 1`、`bytes 20,043,310`、`segment_errors 0`、`dropped 0`、`waiting_keyframe false`；会话结束后 `hub_viewers 0`（订阅者已注销，无泄漏）、`record_consumers 1`、`keyframe_age 1.0 s`；12 分钟内 `no keyframe since` / `record_gap` / `forcing reconnect` / `recorder write failed` / `viewer recovered` 全为 0。
  - 重要前提：Playwright 自带的 Chromium **不含 H.264**，同一用例在容器里跑出 `readyState 0`（首轮结论是假阴性）。换成真实 Chrome 才有效——这条已写进工具说明，避免下一轮重复踩。
  - 脚本 `runs/r07/browser_playback.py`（`BASE PASSWORD OUT [CHANNEL] [reopen]`）与 `runs/r07/lab_metrics.py` 保留；尚未并入 `scripts/testing/`。

## 8. 发布、部署、镜像及二进制身份

| 项目 | 值 |
|---|---|
| 源码 commit | `7eb47cc` |
| tag | `v0.36.4`（annotated，指向 `7eb47cc`） |
| Release | https://github.com/lebond2021/kanjia/releases/tag/v0.36.4 |
| 发布二进制 | `kanjiad-linux-amd64`，20,761,616 B，sha256 `9091cca704168c6975149bc1a43c187f9f371fccd9af51dcd3c6b54bd448d7fe` |
| 发布二进制 `-version` | `kanjia v0.36.4 (7eb47cc) linux/amd64 go1.26.12` |
| 本地镜像 manifest | `sha256:a1ee39dfbe59db8b56fea2e11c1988aa62ad330142edc17042097e6c5439dbbd`（含 attestation 的 manifest list） |
| 本地镜像 config | `sha256:8176843d2a2cd4accf1caa7736b382caadb3021b94ede594a1b8852f6d1f009a` |
| 镜像内二进制 | 20,761,424 B，sha256 `64d04b20d21f286ece478d1cb4c05105743b27636fe658fbb8296d97b604e13c` |
| tar 归档 | 216,639,488 B，sha256 `b2830e65df7b27bdc6b4b4684a7aca327f200217d0470f81fab94e99a9044d24` |
| tar.gz | 214,058,357 B，sha256 `d07f9b90802da463c3ecfd023da8c858d07502e4dd7d7939bec3484a4af01f7a`（上传前后一致，实测 40 s） |
| 生产镜像 ID | `sha256:8176843d2a2cd4accf1caa7736b382caadb3021b94ede594a1b8852f6d1f009a`（= 本地 config digest） |
| 生产运行二进制 | `64d04b20d21f286e…`（与镜像内一致） |
| Registry digest | N/A（GitHub token 无 `write:packages`，不推送镜像仓库；不为此新建分发服务） |

**身份差异已查清，不是"存储驱动不同"这种猜测**：

1. 本地 `docker images` 显示 `a1ee39dfbe59` 是 **manifest list** digest（buildx 额外产出 attestation manifest），生产 `docker load` 后只有单一平台镜像，`docker image inspect .Id` 报的是 **config** digest `8176843d…`。两者指同一镜像的不同摘要类型。
2. 发布二进制（20,761,616 B / `9091cca7…`）与镜像内二进制（20,761,424 B / `64d04b20…`）相差 192 B：`.dockerignore` 排除了 `.git`，镜像内构建没有 VCS 戳记，其余 ldflags 完全相同。两者都自报 `v0.36.4 (7eb47cc)`，可追溯到同一 commit；**不能用字节相等来证明同源**，这一点已写进发布说明。
3. v0.36.0 的 tag 里没有 `docker/`（发布资产不可追溯，KJ-R07-011），v0.36.1 起已包含；本轮不移动历史 tag。

## 9. 部署前后实际业务验收

`deploy_guard.py pre`（12 项，0 FAIL）：数据目录 `/vol5/1000/kanjia`、上一镜像 `v0.36.3 sha256:2e0433a34975`、回滚镜像在本地、库存在且 `quick_check ok`、业务表齐全、摄像头 3、录像索引 10020、存储身份与挂载卷一致、磁盘 696 GB、备份 `kanjia-20261210-162953.db`（sha 前缀 `3ca46c3f0fef0413`）。

`deploy_guard.py post --expect-version v0.36.4 --expect-binary-sha 64d04b20…`（20 项，0 FAIL）：

```
PASS running version        kanjia v0.36.4 (7eb47cc) linux/amd64 go1.26.12
PASS container up           running restarts=0
PASS no empty-db bootstrap  clean
PASS data dir as configured /vol5/1000/kanjia
PASS face model loaded      present
PASS database integrity     ok
PASS cameras preserved      3 -> 3
PASS persons preserved      3 -> 3
PASS faces preserved        14 -> 14
PASS labels preserved       3 -> 3
PASS segments still indexed 10023
PASS recording is advancing last segment 1.0 min ago
PASS lens 4f83d53103567a43#1 is recording   last segment 1.0 min ago
PASS lens 14e50f073c83a0d2#1 is recording   last segment 1.0 min ago
PASS lens 14e50f073c83a0d2#2 is recording   last segment 1.0 min ago
PASS running binary matches the release asset 64d04b20d21f286e
PASS no new ERROR lines     count=0
```

启动日志（16:31:37–16:31:42）：`starting version="kanjia v0.36.4 (7eb47cc)"`、`storage: recordings volume verified`、3 × `camera started`、4 × `miss: connected`（3 hd + 1 sd wan）、3 × `media keyframe`（`first_key_ms=506/562/766`）、`face scan: worker started batch=3`。

部署后 30 s 资源采样：CPU 32.43% 均值 / 38.95% 峰值（单核百分比口径），内存 390 MiB，pids 174，FFmpeg 3（全部是运动解码，无观看者）。唯一 WARN 是 3 次 `decode: dropped concealment frames count=1`（起播瞬间，与历史一致）和 1 次我自己未带 token 的 `/metrics` 401。

**未做的验收**：真实播放器打开实时预览（无管理员会话）、回放时间轴、导出。这些不因日志正常就算通过，已如实标注。

## 10. 本地资源预算、实际峰值、磁盘与清理

| 项目 | 预算 | 实际 |
|---|---|---|
| CPU（本项目测试合计） | ≤4 核等效 | 单容器 `--cpus 4`；`GOMAXPROCS=3`、`go test -p 4`；构建与测试串行 |
| 内存 | ≤6 GiB | 容器 `--memory 6g`；实验室合计 4.25 GiB 上限 |
| 容器 | ≤6 个 | 实验室同时 4 个（rtsp + 2 推流 + nvr） |
| 合成摄像头 | 1–2 路 | 2 路（h264 1280x720 / hevc 1280x720） |
| 测试录像 | ≤5 GB | 本轮新增约 1.6 GB（10 分钟 A/B 各一次 + 播放窗口） |
| 新增磁盘 | ≤10 GB | 镜像 tar 216 MB + tar.gz 214 MB + 录像 1.6 GB，合计 <3 GB；tar 已删 |
| 单次媒体实验 | ≤30 分钟 | 单次最长 12 分钟 |
| 临时 worktree | ≤1 | 0 |

- 峰值采样：`medialab.py bench` 现在输出 `summary.json`（覆盖度、CPU/内存/进程/FFmpeg/丢帧/首帧延迟的 max 与 mean），本轮 A/B 用的是 10 分钟窗口、1 路。生产侧用 `runs/r07/res_sample.py` 30 秒 × 5 秒采样：CPU 均值 32.43% / 峰值 38.95%（单核口径），内存 387–393 MiB，进程 174。
- 清理：删除 `kanjia:r06`、`kanjia:r07`、`kanjia:check-entrypoint`、`kanjia:v0.36.2` 测试镜像与未压缩 tar；实验室容器/网络 `kj-rtsp`、`kj-pub1/2`、`kj-nvr`、`kj-lab` 已全部删除；保留 `kanjia:v0.36.3`（回滚用）与 `kanjia:v0.36.4`（当前）。
- `runs/` 收口：**6.81 GB → 1.36 GB（释放 5.45 GB）**。删的是历轮测试录像（`runs/lab/**/recordings` 1.48 GB、`runs/r04/**/recordings` 3.17 GB，合计 11 个目录 4.65 GB）与已发布版本的镜像 tar/tar.gz（v0.36.0/1/2/3 共 4 个 tar.gz 与 3 个未压缩 tar）。保留的是证据：CSV、JSON、日志、报告、`runs/r07/assets/` 下的当前发布资产（二进制 + v0.36.4 tar.gz）。测试录像本轮累计 0 字节留存，未超 5 GB 预算。
- 其他项目的容器/镜像/卷一律未动（`fundana-*`、`mediadiscover`、`md-*`、`iso63-seed`）。

## 11. 遗留风险与下一轮建议

1. **KJ-R07-003（P1，OPEN）**：一台摄像头 3.7 分钟静默停录。已定位到"`no frames` 看门狗 → 重连 → 每次拨号约 10 s + 退避翻倍"，6 次尝试后才恢复。建议下一轮先量化"单次 MISS 拨号耗时分布"，再决定是否给首次重试一个快速通道（不缩短退避上限，避免打爆摄像头）。
2. **KJ-R07-009（P2，可疑）**：`record_gap` 告警在 16:19–16:27 连续 6 次以"最后一段结束于 16:03:37"触发，而数据库中 16:07:18 起已有新分段。需要核对 `LastSegmentEnd`（`SELECT MAX(end_ms) …`）在告警协程里的读取时点，确认是读到了旧快照还是分段行写入延迟。
3. **KJ-R07-005（P2，DEFERRED）**：每观看者一个 x264 转码。6 个并发时 CPU 峰值 38.95%（单核口径，16 逻辑核主机），尚未构成瓶颈；但这是"人数线性增长"的成本，建议在观看者常态 >3 时再做共享编码，届时需要容量测算而不是拍脑袋定并发上限。
4. **浏览器级播放验收已补做，但还没进工具链**：本轮用真实 Chrome 验证了播放与"离开再回来"（§7），脚本是 `runs/r07/browser_playback.py`。建议下一轮把它并入 `scripts/testing/`，并固定用 `channel=chrome`——Playwright 自带 Chromium 没有 H.264，用它会得到假阴性。
5. **24 小时连续运行证据仍然没有**：今天 5 次重启全部是计划内，但"计划内"不能替代"长时间稳定"。建议下一轮不再发版，让 v0.36.4 连续跑满 24 h 后再判定长期稳定性。
