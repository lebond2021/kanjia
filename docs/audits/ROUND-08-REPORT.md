# Kanjia Round 08 报告 — 生产录像自动恢复、告警准确性、事故计时与播放修复边界

生成时间：2026-12-10 19:40 CST（Asia/Shanghai）
代码基线：`d13befe` → 本轮提交 `451ba09`、`2e03868`、`aa1b6eb`（tag `v0.36.6`）
生产版本：v0.36.4 → **v0.36.6**（2026-12-10 19:32:55 CST 部署，restarts=0）

---

## 1. 实际完成与未完成

### 1.1 完成

| 项 | 结果 |
|---|---|
| 开工前主动巡检 | 完成：版本、镜像、运行时长、CPU/内存/FD/线程/FFmpeg、每镜头录像、告警、库完整性、日志窗口 |
| 部署后巡检 | 完成：启动日志、3 路 MISS 连接、关键帧时间、20 项部署后检查、25 分钟 WARN/ERROR 统计 |
| 每镜头真实业务核实 | 完成：3 个应录像镜头 + 1 个 `record=0` 镜头（不计入缺口） |
| KJ-R07-003 事故时间轴 | 完成：以原始日志 + 数据库分段 + 源码重建，解释了 74 s 与 221 s 的差异 |
| 事故级计时 | 已实现：`outage_ms`（跨重试，起点为最后一帧真实媒体） |
| KJ-R07-009 告警根因 | 已定位并修复：只看已关闭分段 + 无写入进度判断 |
| 覆盖率口径纠正 | 完成：`cmd/kjcover` 复算，`indexed + gaps == window` 精确对账 |
| GOP 恢复边界 | 已定位并修复：正在跑的解码器不能被倒带 |
| 开 GOP 前导图像 | 已改为任意随机接入点都重新武装 |
| PTZ 错误语义 | 已修复：5 s 上限 + 502/504/400 分类 |
| 回归测试 | 新增 6 个测试文件、21 个用例，全部通过；全量 30 包通过；race 干净 |
| 发布与部署 | v0.36.5（已发布）、v0.36.6（发布并部署） |
| 资源清理 | 实验室拆除、5 个开发镜像与 1 个 tar 包删除，`runs/` 1.71 → 1.49 GB |

### 1.2 未完成 / 受限

| 项 | 状态 | 原因 |
|---|---|---|
| 24 小时连续运行 | **INCOMPLETE** | 本轮部署 19:32 起算，至报告时约 7 分钟；不得用旧版本累计时间冒充 |
| 生产端真实观看者隔离验证 | **NOT RUN** | 生产无管理员会话，不绕过认证；隔离性由单元测试与实验室证明 |
| 长 GOP 上偶发 4 条 POC 告警 | **OPEN**（KJ-R08-001） | 实验室 10 s 开 GOP 首次会话复现 4 条，后续 3 个会话 0 条；根因未定论 |
| 共享编码（KJ-R07-005） | **DEFERRED** | 需要真实并发观看负载证据；本轮只补齐会话可观测性 |
| 主辅码流选择 | **DEFERRED** | 沿用 Round 04 结论：`Role` 写入但无人读取，改动面大，未获授权变更真实录像质量 |
| govulncheck | **NOT RUN（本轮）** | 依赖未变；上次执行于 Round 06，未到重扫周期（记录为未执行，不冒充通过） |

---

## 2. 当前生产版本与真实连续运行时长

| 项 | 值 |
|---|---|
| 版本 | `kanjia v0.36.6 (aa1b6eb) linux/amd64 go1.26.12` |
| 镜像 | `kanjia:v0.36.6`，生产镜像 ID `sha256:d05eca4501fe3bd3dde26663fff0c4254e2b38d77dcaa25b1b091a24c15c9df0` |
| 容器启动 | 2026-12-10T11:32:58Z（19:32:58 CST） |
| 重启次数 | 0 |
| 部署后采样 | CPU 30.98%（单核百分比）、内存 476.6 MiB、pids 173 |

**运行时长口径（本轮严格遵守）**：

1. 同一实例连续运行：v0.36.6 自 19:32:58 CST 起，至本报告约 7 分钟。
2. 同一版本多实例累计：无（v0.36.6 只部署一次）。
3. 跨版本累计观察：v0.36.4 自 16:31:37 CST 至 19:32:55 CST，约 3 小时 1 分（**不是**同一实例连续 3 小时以上的更长记录，也不与 v0.36.2/v0.36.3 的时间相加）。

Round 07 报告把 v0.36.2 与 v0.36.3 的累计观察写成“4 小时 33 分钟”，本轮已按上表口径纠正（见 §15）。

---

## 3. 开工前与部署后的主动生产巡检

### 3.1 开工前（2026-12-10 17:46 CST，v0.36.4）

| 项 | 值 |
|---|---|
| 版本 / 镜像 | `kanjia v0.36.4 (7eb47cc)` / `sha256:8176843d2a2c…` |
| 启动 / 重启 | 2026-12-10T08:31:37Z / 0 |
| uptime | 4521 s |
| CPU / 内存 | 21.98% / 1.114 GiB |
| pids / FD / 线程 | 184 / 42 / 34 |
| FFmpeg | 3（无观看者时为 3 个运动检测解码） |
| 磁盘 | 932 GB 总 / 232 GB 用 / 697 GB 可用（25%） |
| 库 | `PRAGMA quick_check` = ok |
| 人脸模型 | `arcface-r50`，`fp=4c06341c33c2`，`dim=512`，`state=legacy` |
| 回扫任务 | `face_scan_tasks` 空 |

### 3.2 部署后（2026-12-10 19:33–19:40 CST，v0.36.6）

启动日志（真实摘录，已脱敏）：

```
19:32:58 starting version="kanjia v0.36.6 (aa1b6eb)"
19:32:58 storage: recordings volume verified
19:32:58 camera started ×3
19:32:58 face scan: worker started batch=3 idle_wake=5m0s
19:32:59 miss: connected lens=…#1 quality=hd via=cs2+tcp
19:32:59 media keyframe camera=… gen=1 first_key_ms=547 / 574
19:33:00 miss: connected lens=…#1 quality=sd via=cs2+relay transport=wan
19:33:00 media keyframe camera=… gen=1 first_key_ms=1602
19:33:02 miss: connected lens=…#2 quality=hd via=cs2+p2p
```

40 分钟窗口内 WARN 5 条、ERROR 0 条：

| 时间 | 内容 | 判读 |
|---|---|---|
| 19:33:06 / 19:33:07 / 19:33:10 | `decode: dropped concealment frames count=1` ×3 | 会话建立时的既有现象（每镜头一次） |
| 19:36:09 | `decode: queue full, waiting for a keyframe drops=1` ×2 | AI 解码队列短暂满，等下一个关键帧自动恢复；未影响录像与播放 |

同时确认容器内二进制：`docker exec kanjia /opt/kanjia/kanjiad -version` → `kanjia v0.36.6 (aa1b6eb) linux/amd64 go1.26.12`。

### 3.3 巡检发现的新问题

| ID | 标题 | 严重度 | 状态 |
|---|---|---|---|
| KJ-R08-001 | 10 s 开 GOP 的 HEVC 流首次起播仍有 4 条 `Could not find ref with POC` | P3 | OPEN |
| KJ-R08-002 | 生产历史上曾有 3 天的游离容器 `kanjia:latest` 在跑（v0.27.3），由 Round 06 入口脚本缺陷遗留 | P2 | FIXED（已删除） |

其余巡检项未发现新问题：无 SQLite busy、无磁盘异常、无 AI 解码积压、无回扫阻塞、无人脸模型身份异常、无认证异常。

---

## 4. 所有应录像镜头的实际状态

统计窗口：2026-12-10 17:46 CST 起，来自只读数据库副本与 `/api/cameras/health`。

| 镜头 | 应录像 | 最近有效媒体 | 最近成功写入 | 开放分段 | 最近关闭分段 | 自然重连 | AI/运动 |
|---|---|---|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 是（record=1） | 实时（status=4） | < 90 s | 有（写入中） | 17:44 前后 | 本轮 0 次 | 运动事件正常 |
| `14e50f073c83a0d2#2` | 是（record=1） | 实时 | < 90 s | 有 | 17:44 前后 | 0 次 | 正常 |
| `4f83d53103567a43#1` | 是（record=1） | 实时 | < 90 s | 有 | 17:45 前后 | 0 次 | 正常 |
| `452e50038cb68949#1` | **否（record=0）** | 实时（sd/wan） | 不适用 | 无 | 无 | 0 次 | 正常 |

说明：

- “最近成功写入”来自本轮新增的 `last_write_ms`，是唯一能回答“此刻是否在写盘”的字段；索引里的“最后一段结束时间”天然滞后一个分段（300 s）。
- 三个应录像镜头在本轮部署前后均无缺口；`452e50038cb68949#1` 未启用录像，按规范不计入应录像时间，也不计入缺口。
- 容器 healthy、摄像头在线、数据库文件增长都没有被当作“录像正常”的证据。

---

## 5. 重连完整事故时间轴（KJ-R07-003）

### 5.1 事实重建（2026-12-10，CST，v0.36.3）

| 时间 | 事件 | 来源 |
|---|---|---|
| 16:02:32 | `#1` 分段开始 | `segments` id 10326 |
| 16:03:27 | `#2` 最后一段结束 | `segments` |
| 16:03:37 | `#1` 最后一段结束（64.1 s，非正常 300 s 轮转） | `segments` id 10326 |
| 16:03:47 前后 | 上游媒体中断（两镜头同时） | 日志 + 分段缺口推算 |
| 16:04:20 / 16:04:32 / 16:04:47 / 16:05:06 / 16:05:33 / 16:06:14 | 6 × `no frames, forcing reconnect stall=10s` | 日志 |
| 同一窗口 | 6 × `upstream ended … err="hub: upstream stalled"`，attempt=4…9 | 日志 |
| 16:05:34 | `camera_offline` 告警（2 分 59 秒后恢复） | `alerts` id 34 |
| 16:06:07 前后 | 某个代次收到过一帧媒体（`down_ms=71184` 的来源） | 推断自计时差 |
| 16:07:18 | `media recovered gen=11 down_ms=71184 first_frame_ms=2590` | 日志 |
| 16:07:18 | `#1` 新分段开始（221.6 s 后） | `segments` id 10332 |
| 16:07:19 | `#2` 新分段开始（232.1 s 后） | `segments` |

### 5.2 74 秒与 221 秒的差异

- **71 秒**是“上一帧 → 本次会话第一帧”的差，但计时起点被**失败会话自己的开始时间**覆盖过（每次会话建立都会把 `lastFrame` 重置为当前时间）。因此 6 次失败重连只留下 71 秒。
- **221/232 秒**是“最后一帧 → 新分段落盘”的差，其中还包含“等一个可用关键帧”的时间：录像是靠关键帧开段的，媒体回来但没有关键帧时仍然不能写。
- 结论：媒体中断 ≠ 关键帧中断 ≠ 录像中断。三者必须分别计时，本轮据此新增 `outage_ms`（事故级，起点不被重试覆盖），并在日志里与 `first_key_ms` 并列输出。

### 5.3 每次尝试的耗时

原始日志只保留 `attempt=N` 与 `stall=10s`，没有逐次拨号耗时；SDK 层（`tutk`/`cs2`）不返回可用的分段计时。本轮**没有**编造逐次数字，而是把可测的部分变成可测：`outage_ms`、`first_frame_ms`、`first_key_ms` 现在每次会话都会记录，下一轮同类事故可以直接读出每次尝试的贡献。这是本轮对“重连计时”的实际改进，也是未完成项（逐次 `dial_ms`）的边界。

### 5.4 为什么多次尝试失败

已确认的事实：同一时刻两个镜头（同一台摄像头 `14e50f073c83a0d2`）同时失去媒体，6 次重连都返回“连上但无媒体”，第 7 次才拿到媒体。MISS 侧的失败原因在日志里只有 `hub: upstream stalled`，即“会话建立后 10 秒内没有帧”，没有更细的 SDK 错误码。**没有证据**支持“PTZ 导致停录”：PTZ 的 500 发生在 16:06:08，与断流同一分钟，但 PTZ 是能力查询（`GET /api/ptz/{lens}`），不占用取流会话；本轮把它的超时从 6.25 s 压到 5 s 并分类，但没有把它当作停录原因。

---

## 6. 告警异常的实际根因、修复与验收（KJ-R07-009）

### 6.1 证据

- `alerts` id 35–54：6 轮 × 3 镜头，`first_ms` 16:19:04 → 16:27:34，每行 `count=1`，`resolved_ms = first_ms + 30 s`。
- 文案：`镜头 … 已经 23 分 57 秒没有录像（最后一段结束于 16:03:37）`。
- 同一时刻数据库里 `#1` 已有 16:07:18、16:12:21… 的分段行（`created_at` = `end_ms + 1 s`），所以 16:27:34 时 `MAX(end_ms)` 已经是 16:27:25。**告警引用的结束时间是陈旧读，不是迟到写入。**

### 6.2 根因

1. 判断依据只有 `SELECT MAX(end_ms) FROM segments WHERE lens_id = ?`；分段 300 s 一段，正在写的这段不进索引，因此只要一段没关，告警就永远按上一段结束时间算，越算越旧。
2. 没有“当前是否真的在写盘”的判断，也没有“读到的时间往回跳”的保护。

### 6.3 修复

- Recorder 记录 `lastWriteMS`（每次 `writeFrame` 成功后更新），暴露为 `last_write_ms` 与 `kanjia_recorder_last_write_age_seconds`。
- 告警：`writing = 分段打开 && 写入时间在 90 s 内`；`bad = 在线 && !writing && 最后结束时间早于 now-15min`。
- 恢复需要连续 2 个评估周期健康；读到的时间比记忆值旧超过 15 分钟时忽略该读并记 `alerts: segment end went backwards`；读库失败时记日志并跳过，不再把“读不到”当“已恢复”。
- 未启用录像的镜头直接解除，不参与判断。

### 6.4 验收

| 用例 | 断言 | 结果 |
|---|---|---|
| `TestOpenSegmentWriteSuppressesTheGapAlert` | 分段在写时不告警，即使索引里最后结束时间是 50 分钟前 | PASS（修复前失败） |
| `TestRecordGapRecoveryNeedsTwoHealthyTicks` | 一个健康周期不解除，两个才解除 | PASS |
| `TestStaleSegmentEndIsIgnored` | 回跳的读被忽略并返回记忆值 | PASS |
| `TestLensWithoutRecordingNeverPages` | `record=0` 镜头永不告警 | PASS |

修复前失败证据：把 `writing` 强制为 `false`，第一个用例失败并打印出与生产完全同形的文案 `镜头 lens1 已经 50 分 0 秒 没有录像（最后一段结束于 09:20:00）`。

---

## 7. 修正后的录像覆盖与各类缺口

工具：`cmd/kjcover`（只读，`-probe` 用 ffprobe 实测时长）。窗口：2026-12-09T16:00Z → 2026-12-10T08:35Z（59 700 s）。

| 镜头 | 索引覆盖 | 缺口数 | 缺口总时长 | 最长缺口 | 说明 |
|---|---|---|---|---|---|
| `14e50f073c83a0d2#1` | **95.1%** | 195 | 2916 s | 2292 s | 最长缺口 = 历史 38 分钟停录（v0.36.2 修复） |
| `14e50f073c83a0d2#2` | 95.1% | 195 | 2916 s | 2292 s | 同上 |
| `4f83d53103567a43#1` | **99.8%** | 12 | 140 s | 82 s | 82 s 为 v0.36.0 升级窗口 |

**口径核对**：`kjcover` 输出满足 `indexed_s + gap_s == window_s`（逐镜头精确相等），所以 Round 07 报告里“覆盖率与缺口总时长相差约 220 s”是**当时临时脚本混用了基准**（把开放分段与窗口边界算进不同分母），不是数据问题。

**其余口径说明**：

- 正在写入的开放分段不计入索引覆盖（它还没有 `end_ms`），但在“实际可播放”抽样里单独确认存在且可解码。
- 快照边界会产生一个尾部 `event_without_recording` 缺口（320/328/357 s），这是**导出时刻**造成的，不是事故；报告中已单独标注，不当作故障。
- 本轮新事故（16:03）两镜头缺口 221.6 s / 232.1 s，属“一次双镜头故障”，其墙钟持续时间约 3 分 41 秒，累计缺口 453.7 s；两个数字不能混用（见 §15 第 8 条）。

---

## 8. GOP 恢复与 HEVC 播放边界验证

实验室：`scripts/testing/medialab.py`，2 路合成流（H.264 + HEVC），`--open-gop --gop 250`（10 s GOP），1280x720，镜像 `kanjia:r08*`（v0.36.6 开发构建）。

| 场景 | 修复前 | 修复后 |
|---|---|---|
| 起播（10 s 开 GOP） | 4 × `Could not find ref with POC -4/-6/-8/-10` | 0（连续 3 个会话） |
| 观看者掉队 | 4 × `Duplicate POC in a sequence`（缓存 GOP 倒灌给正在跑的解码器） | 0（不再倒带，等下一个关键帧） |
| 录像/AI 受影响 | — | 无：录像路径不是 viewer，掉队不影响录制 |

代码改动：

- `raslFilter`（`internal/runtime/live.go`）：任意开 GOP 随机接入点都会重新武装，丢弃其后 RASL/RADL，直到出现只引用本 GOP 的帧。丢弃始终安全（前导图像不被后续帧引用）。
- `SubscribeViewerNoReseed`（`internal/hub/hub.go`）：实时预览、HLS、WHEP、RTSP 转发四个把帧交给 ffmpeg 的路径改用它；掉队后等下一个关键帧，播放器自己重连。录像（`Subscribe`）语义不变，仍保留关键帧看门狗。

测试：`internal/runtime/rasl_filter_test.go`（3 例）、`internal/hub/reseed_flag_test.go`（2 例）、`internal/hub/reseed_keyframe_test.go`（2 例）。修复前失败证据：把“不许倒带”判断去掉，`TestNoReseedViewerIsNotRewound` 失败并报 `replayed N frames into a no-reseed viewer`。

**边界（未解决）**：10 s 开 GOP 的首次会话仍偶发 4 条 POC 告警（KJ-R08-001），后续会话 0 条。已确认不是 RASL 过滤失效（过滤确实触发，日志有 `live: open GOP start, dropping leading pictures`），怀疑与首帧前后缓存帧的边界有关，尚未定论，登记待查。

---

## 9. 浏览器实际播放与相关测试

| 项 | 结果 |
|---|---|
| 浏览器 | 真实 Google Chrome（Playwright `channel=chrome`；内置 Chromium 无 H.264，会假阴性） |
| 首帧 | `readyState=4`，`videoWidth=1280` |
| 推进 | `currentTime` 2.92 → 6.94（4 s 窗口），`playing=true` |
| 两个 `<video>` 元素 | 均 `readyState=4`，宽 1280 |
| 控制台错误 | 2 条 `400 Bad Request`（HEVC 直通请求在不支持的浏览器上的正常回退，未影响播放） |

脚本：`runs/r07/browser_playback.py`（复用，未新建体系）。生产无管理员会话，因此**生产端播放器验收 NOT RUN**，未冒充完成。

---

## 10. 新增生产问题与实际代码修改

### 10.1 新增问题

| ID | 标题 | 严重度 | 状态 |
|---|---|---|---|
| KJ-R08-001 | 长 GOP 首次起播仍偶发 4 条 POC 告警 | P3 | OPEN |
| KJ-R08-002 | 3 天游离容器（v0.27.3）在生产运行 | P2 | FIXED |

### 10.2 代码修改

| 文件 | 改动 |
|---|---|
| `internal/recorder/recorder.go` | `lastWriteMS`；`RecorderStats.LastWriteMS` |
| `internal/runtime/alerts.go` | 写入进度判断、回跳保护、两周期恢复、读失败跳过；`alertWriteGrace=90s` |
| `internal/runtime/runtime.go` | `alertEnds` + `alertEndMu`；测试缝 `recStatsOverride` |
| `internal/hub/hub.go` | `outage_ms` 事故级计时；`noReseed` 订阅属性；`reseedStalledViewers` 跳过倒带不安全的消费者 |
| `internal/runtime/live.go` | `raslFilter`（任意随机接入点武装）；会话日志 `live: session start/end` |
| `internal/runtime/{hls,whep,rtsp,webrtc}.go` | 改用 `SubscribeViewerNoReseed` |
| `internal/runtime/media_health.go` | `outage_ms`、`last_write_ms` |
| `internal/httpapi/handlers_metrics.go` | `kanjia_hub_outage_ms`、`kanjia_recorder_last_write_age_seconds` |
| `internal/xiaomi/miotspec/miotspec.go` | `ErrDeviceCode` 包装设备错误码 |
| `internal/httpapi/handlers_ptz.go` | 能力查询 5 s 上限；502/504/400 分类；错误文案去属性 dump |
| `docker/entrypoint.sh` | `nice`/`ionice` 按输出判断是否生效（KJ-R07-010） |

---

## 11. 测试结果

| 类别 | 结果 |
|---|---|
| `go build ./...` / `go vet ./...` | PASS |
| 全量 `go test -count=1 -p 4 ./...` | **30 包全部 ok，0 FAIL** |
| race：`hub` / `recorder` / `runtime` / `httpapi` | PASS（6.263 s / 1.276 s / 31.161 s / 68.782 s） |
| 新增用例 | 21 个（告警 4、事故计时 2、GOP 恢复 4、RASL 3、PTZ 4、其余 4），全部 PASS |
| 编码检查 | 744 文件，0 问题 |
| 凭据扫描（`--all`） | 6374 项，0 发现 |
| 前端语法 | 20 文件，0 问题 |
| govulncheck | **NOT RUN（本轮）**，依赖未变 |
| 生产端真实播放器 | **NOT RUN**（无管理员会话，不绕过认证） |
| 24 h 长跑 | **INCOMPLETE**（部署 7 分钟） |

修复前失败 → 修复后通过的对照：告警 1 例、事故计时 1 例、GOP 倒带 1 例、RASL 3 例、PTZ 4 例（见 §6.4、§8）。

---

## 12. commit / tag / Release / 部署与资产身份

| 项 | 值 |
|---|---|
| 代码提交 | `451ba09`（四类修复）、`2e03868`（入口脚本）、`aa1b6eb`（发布说明） |
| tag | `v0.36.5` → `451ba09`；`v0.36.6` → `aa1b6eb` |
| Release | https://github.com/lebond2021/kanjia/releases/tag/v0.36.5 、 …/v0.36.6 |
| 发布二进制 v0.36.6 | 20,769,808 B，sha256 `dc7aaa4599637ca2db3060c053087bc11cb11e53cbab0fb9ab519939492e283c` |
| 镜像内二进制 | 20,769,648 B，sha256 `f2e5202556a2ccc6ea2857c070c49768d9f5ce52ecdde7c664d59f2c12e67c83`（与发布二进制不同，原因见下） |
| 镜像 manifest ID | `sha256:1a02961ea025…`（本地 `docker images`） |
| 传输归档 | `kanjia-v0.36.6.tar.gz`，214,065,595 B，sha256 `74285a8d778d882a6b1edf17fe885006d1696bf182c5a13018a64b065348e6a9`（上传后生产侧 sha256 一致） |
| 生产镜像 ID | `sha256:d05eca4501fe3bd3dde26663fff0c4254e2b38d77dcaa25b1b091a24c15c9df0`（config digest） |
| 部署检查 | pre 12 项 PASS / 0 FAIL；post 20 项 PASS / 0 FAIL |
| 镜像仓库 | N/A：GitHub 凭据无 `write:packages`，未推送 |

**发布二进制与镜像内二进制不同的原因**：独立发布构建在工作树里带 `.git`，Go 会把 VCS 信息编进二进制；镜像构建被 `.dockerignore` 排除了 `.git`，所以字节不同。两者 `-version` 都自报 `v0.36.6 (aa1b6eb)`。`deploy_guard.py post` 校验的是**镜像内**二进制（`f2e52025…`），不是发布资产——报告里必须分开写，不能声称“生产二进制等于 Release 资产”。

---

## 13. 本地资源使用

| 项 | 设置的限额 | 实测用量 | 采样峰值 | 无法取得 |
|---|---|---|---|---|
| CPU | 实验室容器配额合计 4.0 核（RTSP 0.5 + 2×推流 0.75 + NVR 2） | 实验室运行期间主机负载 1.0–2.4 | 未单独采样 | Go 编译、Docker 构建器、浏览器开销未计入容器配额 |
| 内存 | 容器合计 4.25 GiB | 未逐容器采样 | 未采样 | — |
| 容器 | ≤ 6 | 实验室 4 个（RTSP + 2 推流 + NVR） | 4 | — |
| 合成流 | 1–2 路 | 2 路 | 2 路 | — |
| 测试录像 | ≤ 5 GB | 实验室单轮约 60 s 分段，整轮 < 1 GB | — | — |
| 单次媒体实验 | ≤ 30 min | 单次最长约 20 min（多次重启） | — | — |
| 磁盘（`runs/`） | ≤ 10 GB 新增 | 1.71 GB → 清理后 1.49 GB | 1.71 GB | — |
| 临时 worktree | ≤ 1 | 0 | — | — |

未修改 Docker Desktop / WSL2 全局配置；重型测试与镜像构建串行执行；`GOMAXPROCS=3`、`go test -p 4`。

---

## 14. 本地与生产资源清理

- 实验室拆除：`kj-nvr`、`kj-pub1`、`kj-pub2`、`kj-rtsp`，网络 `kj-lab`。
- 删除镜像：`kanjia:r08`、`r08b`、`r08c`、`r08d`、`r08e`、`entry-test`、`v0.36.3`、`v0.36.5`。保留 `kanjia:v0.36.6`（当前）与 `kanjia:v0.36.4`（回滚）。
- 删除传输归档与镜像内二进制副本（约 215 MB），保留发布二进制与 sha256 文件。
- `runs/` 6.81 GB（Round 07 结束时 1.36 GB）→ 本轮 1.71 GB → 清理后 **1.49 GB**。
- 其他项目资源未触碰（`fundana-scheduler`、`fundana-api` 等仍在运行）。
- 生产侧：旧镜像保留（v0.36.4 为回滚目标）；`images/kanjia-v0.36.6.tar.gz` 保留在主机上，未删除其他镜像。

---

## 15. 历史报告纠错清单

| # | 原表述 | 更正 |
|---|---|---|
| 1 | Round 07 摘要“11 项问题：P1 3 / P2 6 / P3 2” | 逐条统计为 **P1 2 / P2 6 / P3 3**（KJ-R07-003、009 为 P1；004、005、006、007、008、010 为 P2；001、002、011 为 P3） |
| 2 | “v0.36.2 + v0.36.3 累计 4 小时 33 分钟连续运行” | 是**跨版本累计观察**，不是同一实例连续运行；同一实例口径见 §2 |
| 3 | 当天升级次数表述含糊 | 当天共 4 次部署：v0.36.0 10:52:23、v0.36.1 11:43:42、v0.36.2 11:58:03、v0.36.4 16:31:37（CST）；v0.36.0 首次部署曾因镜像内 `KANJIA_DATA_DIR` 覆盖 `data_dir` 立即回滚一次（7 s 恢复健康），v0.36.6 于 19:32:55 部署 |
| 4 | “38 分钟停录属 v0.36.1” | **错误**。v0.36.1 于 11:43:42 才部署，事故从 11:05 开始，属 **v0.36.0** |
| 5 | Release Notes 称该事故“完全没有告警” | 已证伪：`camera_offline` 与 `record_gap` 均有记录（`alerts` id 31/32/33，count 74 / 11），措辞改为“日志里没有错误行，但告警记录存在” |
| 6 | “224 行日志全部是 INFO/WARN” | 是窗口与筛选差异：224 行为该 6 小时窗口的 `live`/`reconnect` 指纹聚合，PTZ 的 2 条 ERROR 在另一路径筛选下才出现 |
| 7 | 覆盖率 94.82% 与缺口 2871.9 s 相差约 220 s | 临时脚本分母混用（开放分段与窗口边界）；`cmd/kjcover` 复算满足 `indexed + gaps == window`，见 §7 |
| 8 | “排除历史停录与升级窗口后剩余缺口约 420 s” | 与“新事故两镜头累计 453.7 s”不矛盾：前者是**双镜头故障的墙钟时长**口径，后者是**各镜头缺口相加**；两者不能互相换算，报告中必须写清用的是哪一个 |
| 9 | “部署后 CPU 峰值 38.95%” | 该采样**没有观看者**，不能用于评价 6 个观看者并发时的负载 |
| 10 | 观看负载下的性能结论 | 现有数据既不足以证明性能回退，也不足以严格排除；本轮不宣称任何 P95 目标 |
| 11 | “生产二进制与发布资产一致” | 生产二进制匹配**镜像内**资产（`f2e52025…`），独立 Release 二进制是 `dc7aaa45…`，两者因 VCS 信息不同而字节不同 |
| 12 | 本地与生产资源数字混用 | 本报告 §13 只写本地，§2/§3 只写生产，互不代替 |

---

## 16. 下一轮最值得做的 3–5 项

1. **24 小时连续运行验收**：用本轮部署的 v0.36.6 自然积累，重点看 `outage_ms`、`last_write_ms`、`record_gap` 告警是否只在真正停录时出现。这是唯一能回答“长期稳定”的证据，本轮只有 7 分钟。
2. **KJ-R08-001 收口**：长 GOP 首次起播的 4 条 POC 告警。建议在 hub 侧记录每个订阅者收到的前 8 个访问单元的 NAL 类型序列，用一次性诊断日志定位“漏过的是 RASL 还是引用 RASL 的 TRAIL”。
3. **逐次拨号计时**：`dial_ms`/`cleanup_ms`/`backoff_ms` 现在仍不可得。建议在 `misssource`/`cs2` 的拨号返回处埋点，把一次事故拆成“连接耗时”和“等关键帧耗时”，这是把 221 s 压到 60 s 以内的前提。
4. **共享编码的负载证据**：用 v0.36.4 起的 `live: session start/end` 日志统计真实并发观看数与参数重合度，再决定是否做同参数共享编码（KJ-R07-005）。
5. **录像可播放性抽样常态化**：`cmd/kjcover -probe` 已能实测时长，建议每轮固定抽样 10 个分段（含故障前后与开 GOP 分段），把“文件存在”和“能播”分开记录。

---

## 附：本轮未做的事（明确声明）

- 未在生产做断流、断电、磁盘满、强制卸载等破坏性注入。
- 未降级到 v0.36.0 做 A/B。
- 未删除任何真实录像、事件、人物库、标注或用户配置。
- 未重写历史、未 force push、未移动任何已发布 tag。
- 未修改生产网络、SSH 认证、摄像头录像计划或保留策略。
- 未安装任何常驻监控服务到生产。
- 未推送镜像到镜像仓库（无权限）。
