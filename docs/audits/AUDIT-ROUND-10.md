# AUDIT-ROUND-10 — 统一问题登记册

范围：Round 10（2026-12-10 23:30 → 2026-12-11 01:10 CST）在生产 v0.36.7 上的主动巡检、实验室复现、源码审计与发布验收。
状态口径：**OPEN / INVESTIGATING / FIXED / OBSERVING / DEFERRED / DISPROVED / NOT VERIFIED**。
证据等级：**生产确认 / 复现确认 / 源码推断 / 可疑现象 / 未验证**。

---

## 一、本轮新增

### KJ-R10-001 — 长 GOP 摄像头永远连不上

| 字段 | 内容 |
|---|---|
| ID | KJ-R10-001 |
| 标题 | 关键帧间隔 10 秒的摄像头反复被\"卡死\"判定，永远进不了画面 |
| 发现来源 | 实验室（Round 10 建台时，2 路合成流，10 秒 GOP） |
| 环境 | `kanjia:v0.36.7`，合成 MediaMTX 推流，端口 18660 |
| 观察窗口 | 2026-12-10 23:40–23:52 CST，约 12 分钟 |
| 发生次数 | H.264 镜头连续 11 次 `no frames, forcing reconnect`，上游 11 次 `hub: upstream stalled`；同台 HEVC 镜头正常 |
| 预期行为 | 摄像头 10 秒没发关键帧时给宽限，等第一个 IDR 到达 |
| 实际行为 | 每次都在 10 秒整被判卡死，重连后又是 10 秒——恰好卡在第一个 IDR 应到的时刻 |
| 业务影响 | 只要摄像头关键帧间隔 ≥10 秒（低带宽/省流配置常见），该镜头**永久不可用**：无预览、无录像、无 AI。P2（不造成数据损坏，但功能全废，且看起来像\"摄像头坏了\"） |
| 严重度 | P2 |
| 证据等级 | 复现确认 |
| 证据 | 实验室 A（`--gop 250` = 10 秒）：H.264 镜头 11 次重连不进画面；实验室 B（`--gop 50` = 2 秒）：两路都正常，`motion_frames_total` 132/113，`recorder_open 1`，零条 stall |
| 根因 | `internal/hub/hub.go` 在会话开始时执行 `s.lastFrame.Store(time.Now().UnixNano())`（为事故计时用），于是\"本会话一帧都没收到\"分支（`if last == 0`，宽限 3×stall）**永远不可达**；10 秒卡死判据从会话开始算，不是在等首帧 |
| 状态 | **FIXED** |
| 修复 | 新增 `delivered atomic.Bool`：会话开始置 false，`dispatch` 首次派发置 true；看门狗在 `!delivered` 时给 3 倍宽限（`3*stall`）才判卡死 |
| 验收标准 | 10 秒 GOP 镜头一次进画面；2 秒 GOP 行为不变；一帧都不给的会话仍在宽限后被替换 |
| 验证 | `internal/hub/first_frame_grace_test.go` 两个用例；前后对照：改回 `s.lastFrame.Load() == 0` → `upstream opened 3 times, want 1: a session waiting for its first keyframe is not stalled` |

### KJ-R10-002 — 实时转码的 `-fflags nobuffer` 让解码器\"一帧都不解\"

| 字段 | 内容 |
|---|---|
| ID | KJ-R10-002 |
| 标题 | 实时预览的 ffmpeg 带 `-fflags nobuffer`，最坏情况解码输出 0 字节，并凭空多出 4 条缺失参考帧错误 |
| 发现来源 | 实验室 HEVC 起播实验（Round 10 §六），在 `kj-nvr` 内直接测 ffmpeg 5.1.9 |
| 环境 | 合成 HEVC 1280x720、10 秒开 GOP；容器内 ffmpeg |
| 观察窗口 | 2026-12-10 23:56–00:12 CST |
| 发生次数 | 每次起播 4 条 `Could not find ref with POC …`；文件读取 20 帧时输出 0 字节 |
| 预期行为 | 起播后尽快出第一帧，解码器有足够探测缓冲 |
| 实际行为 | `-fflags nobuffer` 关闭探测缓冲：读 20 帧得到 0 字节（`md5 d41d8cd98f00b204e9800998ecf8427e`），去掉后得到 18,432,000 字节（20×921,600）；同时该 flag 单独就产生 4 条缺失参考帧错误 |
| 业务影响 | 观看者点开实时预览看到黑屏或长时间无画面；每条会话在日志里留下 4 条 POC 错误，长期掩盖真正的问题（生产 60 分钟 6 条，全部来自会话结束时的 stderr 尾） |
| 严重度 | P2 |
| 证据等级 | 复现确认 |
| 证据 | 解码矩阵：`-f null` 0 条 / `-flags low_delay` 0 / `-use_wallclock_as_timestamps 1` 0 / 两者+libx264 0 / **`-fflags nobuffer` 4 条**；首字节 2.5–3.3 s → 1.7–2.0 s |
| 根因 | `internal/runtime/live.go` 的 ffmpeg 参数里带 `-fflags nobuffer`，意图是降低延迟，实测代价是丢探测缓冲 |
| 状态 | **FIXED** |
| 修复 | 删除该 flag；参数注释写明实测的 0 字节与 4 条错误 |
| 验收标准 | HEVC 开 GOP 起播首字节 <2 秒；H.264/IDR 起播无回归；不再有\"解码 0 帧\"的可能 |
| 验证 | `runs/r10/live_probe.py` 5 次×6 秒：1654–2036 ms，655–852 KB/6 秒 |

### KJ-R10-003 — 录像文件的时间戳不严格单调

| 字段 | 内容 |
|---|---|
| ID | KJ-R10-003 |
| 标题 | 生产录像抽样 6 段，4 段出现 `Application provided invalid, non monotonically increasing dts` |
| 发现来源 | 生产可播放性抽样（本轮新增动作） |
| 环境 | 生产 v0.36.8，三个应录像镜头，2026-12-11 00:58–01:03 CST 录制的分段 |
| 观察窗口 | 抽样 6 段，30 帧解码 |
| 发生次数 | 4/6 段（`14e50f073c83a0d2/1/005849`、`.../2/005849`、`4f83d53103567a43/1/005853`、`4f83d53103567a43/1/010354`） |
| 预期行为 | 分段内 dts 严格单调递增 |
| 实际行为 | 30 帧解码 `rc=0`（画面可解），但 ffmpeg 报时间戳非单调 |
| 业务影响 | 实时预览与本地播放不受影响；**导出/转封装/第三方播放器**可能拒绝或时间轴错乱。P3，未观察到实际故障 |
| 严重度 | P3 |
| 证据等级 | 生产确认（日志级），未复现到具体成因 |
| 证据 | `runs/r10/playability.txt` 六段 ffprobe + 解码记录 |
| 根因 | **未确认**。最可疑：上游 `-use_wallclock_as_timestamps 1` 的采集时间戳与录制器重打时间戳（`internal/recorder`）叠加，出现 1 帧级回退 |
| 状态 | **OPEN** |
| 修复或建议 | 在录制器写入时做单调性夹紧（dts 只增不减），或改为纯增量时间基；先取一段带警告的分段做逐帧时间戳 dump 定位 |
| 验收标准 | 抽样 10 段 0 条非单调警告；导出 mp4 后 ffprobe 无警告；解码帧数不变 |

---

## 二、历史问题状态变化

| ID | 历史标题 | 本轮变化 | 依据 |
|---|---|---|---|
| KJ-R09-001 | HEVC 开 GOP 起播 20/20 各 4 条 POC 错误 | **INVESTIGATING → DISPROVED（原归因）**：不是\"必须按 POC 过滤 RASL\"，而是①`-fflags nobuffer` ②丢弃接入点前导帧断链。过滤器已删除，`nobuffer` 已删 | §六：连续解码 0 条；仅 `nobuffer` 4 条；保留前导帧 + 删 `nobuffer` 后 H.264/IDR 为 0，开 GOP 无 IDR 流仍 4 条（画面可用） |
| KJ-R09-002 | 已删除摄像头的永久 OPEN 告警（id=16，subject `806888cf6fd24e07`，count=63） | **FIXED（代码路径）** | 新增 `alerts.resolved_note` 与 `ResolveAlertsForSubject`；删除摄像头时收尾 `camera_offline` + 各镜头 `record_gap`，note=`subject_deleted`，UPDATE 不 DELETE。**生产那条历史行未动**（无数据处理授权），仍在册 |
| KJ-R09-003 | 录像与 AI 共用 `KindRecord`，担心 AI 掉队触发录像看门狗 | **DISPROVED** | 冻结 3 个解码器 90 秒：录像继续（`segments_delta 4`），上游零重连，`queue_full_delta 2` 仅 2 条；`decode.go:182` 入队非阻塞 |
| KJ-R07-001 | 观看者掉队后黑屏（服务端无界） | **FIXED（服务端）**，端到端仍 **NOT VERIFIED** | v0.36.7 `ViewerKeyframeWait` 15 秒 + `ErrViewerStarved`；本轮**没有**跑通\"关闭→重连→画面推进\" |
| KJ-R07-003 | 事故计时 `down_ms` 只覆盖最后一跳 | **FIXED**，本轮无回归 | `outage_ms` 字段自 v0.36.5 起在生产日志出现；本轮未见异常 |
| KJ-R07-004 | PTZ 能力读取 6 秒挂起后 500 | **FIXED**，本轮无回归 | 5 秒 ctx 已透传至 SDK 的 `http.NewRequestWithContext`（`miotspec.go:166`）；生产无 PTZ 500 |
| KJ-R07-005 | 每个观看者一个 x264 | **OPEN（有原型）** | 共享转码已合入但默认关闭；生产当前 7 个观看者 = 7 个 x264 |
| KJ-R07-007 | 访问日志记录客户端 IP | **DEFERRED**（运维数据，报告脱敏即可） | 日志只对 4xx/5xx 记 query，且经 `queryForLog` 脱敏截断 |
| KJ-R07-009 | `record_gap` 引用陈旧 `LastSegmentEnd` | **OPEN** | 本轮无新增生产样本；实验室造不出 `record_gap`（10 秒看门狗先换会话） |
| KJ-R07-010 | 镜像里 `nice: cannot set niceness` | **FIXED 已生效** | v0.36.8 `-version` 无该警告 |
| KJ-R07-011 | v0.36.0 tag 不含 `docker/` | **DEFERRED**（历史记录，不改 tag） | — |

---

## 三、本轮证伪的历史结论

| # | 原结论 | 证伪方式 | 新结论 |
|---|---|---|---|
| D1 | \"AI 与录像共用订阅者，AI 掉队可能触发录像级关键帧看门狗\" | 冻结解码器 90 秒实验 + 读 `decode.go:182` | AI 入队非阻塞，AI 卡住不影响录像 |
| D2 | \"开 GOP 起播必须按 POC 过滤 RASL/前导帧\" | 20 次样本 + 连续解码对照 | 过滤反而断链；真正原因是 `nobuffer` 与丢弃前导帧 |
| D3 | \"v0.36.7 停录 45 秒就会报警\" | 实测 80.2 秒 | 45 秒门限 + 60 秒 tick = 45–105 秒 |
| D4 | \"`docker top` 可以数编码器个数\" | 同一时刻 `/proc` 计数与 `docker top` 对比 | 命令行被截断，只能读 `/proc/<pid>/cmdline` |
| D5 | \"Round 08 的覆盖窗口是 6 小时\" | 59700 秒 = 16 小时 35 分 | 窗口标称错误，数据本身正确 |

---

## 四、未验证 / 未执行（不构成\"没问题\"的证明）

| # | 项 | 原因 | 标签 |
|---|---|---|---|
| U1 | 观看者端到端恢复（服务端关闭 → 客户端重连 → 画面推进） | 合成推流器每 2 秒一个关键帧，造不出\"长时间无随机接入点\"；`docker pause` 会被 10 秒看门狗改写成重连路径 | **NOT RUN** |
| U2 | 共享转码路径的观众恢复行为 | 同上，且共享路径默认关闭 | **NOT RUN** |
| U3 | 24 小时长跑 | 本轮会话时长限制 | **INCOMPLETE** |
| U4 | 桌面播放器（VLC/MPV）打开录像 | 未安装/未排期 | **NOT RUN** |
| U5 | race（`-race ./internal/...`） | 本轮只跑全量单测 | **NOT RUN** |
| U6 | `govulncheck` | 依赖未变，按分层门禁延后 | **NOT RUN** |
| U7 | 在线 CI 触发记录 | 未查 GitHub Actions | **NOT RUN** |
| U8 | 生产 v0.36.8 的 `Could not find ref` 复现情况 | 部署后窗口只有 5 分钟、0 个会话结束 | **NOT VERIFIED** |
| U9 | 单观看者共享路径的冷/热开销拆分 | 没有做冷启动对照 | **NOT VERIFIED** |
| U10 | `record_gap` 端到端触发与解除 | 实验室造不出（看门狗先换会话） | **NOT RUN** |

---

## 五、复现命令（脱敏）

```bash
# 1) 建台（2 路合成流，10 秒开 GOP）
py -3 scripts/testing/medialab.py up --streams 2 --image IMAGE --port PORT --open-gop --gop 250

# 2) 起播实测（每会话 6 秒，HEVC 镜头转 H.264）
py -3 runs/r10/live_probe.py PORT CAMERA_ID 6 h264

# 3) 访问单元 / NAL 类型
py -3 runs/r10/hevc_au.py SAMPLE.h265 40

# 4) `nobuffer` 代价（容器内）
ffmpeg -fflags nobuffer -f hevc -i SAMPLE.h265 -frames:v 20 -f null -   # 0 帧输出
ffmpeg            -f hevc -i SAMPLE.h265 -frames:v 20 -f null -         # 20 帧

# 5) AI 冻结实验
py -3 runs/r10/ai_block.py PORT 90

# 6) 告警延迟（冻结推流器）
py -3 runs/r10/alert_latency2.py PORT STREAM 120 5

# 7) 生产可播放性抽样
py -3 runs/r10/playability.sh   # 需 KANJIA_HOST / KANJIA_SSH_PASS 在环境中

# 8) 生产进程归属（不用 docker top）
docker exec CONTAINER sh -c 'for p in /proc/[0-9]*; do tr "\\0" " " < $p/cmdline 2>/dev/null | grep -q ffmpeg && echo "$p $(tr "\\0" " " < $p/cmdline)"; echo; done'
```

---

## 六、数字 → 证据索引

| 数字 | 出处 |
|---|---|
| 10 ffmpeg / 7 x264（v0.36.7） | `runs/r10/prod-probe-1.txt`（`/proc` 扫描） |
| 6 条 `Could not find ref` / 60 分钟 | `runs/r10/prod-probe-2.txt` |
| 20 次样本 × 4 条 = 80 条 | Round 09 实验记录 + 本轮复算 |
| 首字节 1654–2036 ms | `runs/r10/live_probe.py` 五轮输出 |
| `nobuffer` 下 0 字节 | 容器内 ffmpeg 实测（§六.1） |
| 3 观看者 CPU 135.69 → 64.90 | `docker stats` 配对采样（§九） |
| 检测延迟 80.2 秒 | `runs/r10/alert_latency2.py` |
| 6/6 解码、4/6 dts 警告 | `runs/r10/playability.txt` |
| 13 项前置 / 20 项后置检查 | `runs/r10/pre-check-0368.json` + 部署守卫输出 |
| 30 个测试包 0 FAIL | `go test -count=1 -p 4 ./...` |
