# Round 10 报告：先让画面能起来，再谈省多少 CPU

日期：2026-12-11（Asia/Shanghai）
本轮版本：v0.36.8（commit `cdb9b52`，tag `v0.36.8`）
上一轮版本：v0.36.7（commit `7ee1d0e`）

---

## 一、执行摘要

本轮交付了四件已合入并上生产的改动，一件默认关闭的原型，和一项被实验证伪的历史判断。

| # | 事项 | 状态 | 关键证据 |
|---|---|---|---|
| 1 | 长 GOP 摄像头永远连不上 | 已修（KJ-R10-001） | 修复前重连 11 次不进画面；修复后 1 次进画面，单测前后对照 |
| 2 | 实时起播时 ffmpeg 可能一帧都不解 | 已修（KJ-R10-002） | `-fflags nobuffer` 下读 20 帧 = **0 字节**；删掉后首字节快 700–800 ms |
| 3 | 开 GOP 起播的 4 条 POC 错误归因 | 已定性（KJ-R09-001 改写） | 20/20 会话各 4 条，根因不是 RASL，而是\"丢掉接入点前导帧\"与 `nobuffer` |
| 4 | 录像与 AI 是否互相拖垮 | **证伪**（KJ-R09-003） | 冻结 3 个解码器 90 秒，录像照写，上游零重连 |
| 5 | 删除摄像头后的告警收尾 | 已修（KJ-R09-002） | `resolved_note=subject_deleted`，历史保留 |
| 6 | MISS 退避复位边界 | 已修 | 单帧/纯音频/连上 10 秒不再被误判稳定 |
| 7 | 共享转码原型 | 已合入，**默认关闭** | 3 观看者：135.69% → 64.90% 容器 CPU，x264 3 个 → 1 个 |
| 8 | 观看者端到端恢复（服务端关闭→客户端重连→画面推进） | **未执行** | 只有 Hub 单测，见 §七 |

一句实话：本轮的\"性能\"结论只有一个站得住——**同镜头 3 个兼容观看者共用一个编码器，容器 CPU 少一半**。单个观看者的共享路径反而更贵（冷启动），这个数不藏。

---

## 二、当前生产版本与真实观察窗口

| 项 | 值 |
|---|---|
| 生产镜像 | `kanjia:v0.36.7` → `kanjia:v0.36.8`（2026-12-11 01:05:45 CST 切换） |
| 运行时自报版本 | `kanjia v0.36.8 (cdb9b52) linux/amd64 go1.26.12` |
| 容器重启次数 | 0 |
| 部署前连续运行 | v0.36.7 自 2026-12-10 14:33:24Z 起，约 2 小时 32 分 |
| 部署后观察窗口 | 2026-12-11 01:05:45 → 01:10（本报告写作时约 4 分钟） |
| 长跑判定 | **INCOMPLETE**：同一实例连续运行不足 24 小时 |

观察窗口的诚实边界：部署前 v0.36.7 只跑了 2.5 小时，部署后不足 5 分钟。**任何\"稳定\"结论都不能由这两段窗口得出。** 跨版本累计观察（v0.36.7 + v0.36.8 合计）也不足 3 小时。

---

## 三、开工前与部署后的主动巡检

### 3.1 开工前（v0.36.7，60 分钟窗口）

| 项 | 数值 |
|---|---|
| CPU / 内存 / PID | 96.87% / 1.187 GiB / 491 |
| FFmpeg 进程 | **10 个，其中 7 个 `libx264`**（3 个运动解码 + 7 个观看者转码） |
| 线程 / FD | 35 / 78 |
| `live: session start` / `end` | 12 / 6 |
| `Could not find ref` | **6**（每个会话结束时随 stderr 尾一起打出来） |
| `Duplicate POC` | 0 |
| `queue full` | 1 |
| `record_gap` / `recorder write failed` / `segment closed with an error` | 0 / 0 / 0 |
| `forcing reconnect` / `no frames` / `media recovered` | 0 / 0 / 0 |
| `level=ERROR` | 0 |
| `miss: connected` `dial_ms` | 297 / 405 / 585 / **3363**（p2p 通道） |

进程数是按 `/proc/<pid>/cmdline` 逐个读出来的，不是 `docker top`——Round 09 就是因为 `docker top` 截断命令行，把\"1 个观看者有 0 个 x264\"写进了报告。

### 3.2 部署后（v0.36.8，5 分钟窗口）

| 项 | 数值 |
|---|---|
| 线程 / FD | 23 / 42 |
| FFmpeg | 4 个：3 个运动解码 + 1 个观看者转码（当时有 1 人在看） |
| `media keyframe` `first_key_ms` | 422 / 567 / 589 |
| `miss: connected` `dial_ms` | 376 / 384 / 565 / 3409 |
| `live: session start` 之后的 `Could not find ref` | 0（窗口内无会话结束） |
| `level=ERROR` | 0 |

3.2 与 3.1 的 FFmpeg 数量不能直接比：3.1 有 7 个观看者，3.2 只有 1 个。**人数不同，进程数当然不同。**

---

## 四、应录像镜头的真实状态（部署前 DB 快照）

| 镜头 | 录像开关 | 段数 | 写入错误 | 最后一段结束于 |
|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 开 | 3312 | 0 | 188 秒前 |
| `14e50f073c83a0d2#2` | 开 | 3292 | 0 | 188 秒前 |
| `452e50038cb68949#1` | **关** | 0 | 0 | — |
| `4f83d53103567a43#1` | 开 | 3375 | 0 | 176 秒前 |

最后 15 段时长 300.1–305.7 秒、2.7–5.8 MB、`hevc 640x360` / `hevc 864x480`、`closed=1`、`error` 为空。
`quick_check=ok`；cameras 3 / lenses 4 / segments 9979 / events 10062 / persons 3 / faces 14 / labels 3。
告警：部署后 0 条新告警；**1 条历史未解决** `camera_offline` id=16，subject 为已删除的摄像头（`806888cf6fd24e07`，count=63）——见 KJ-R09-002。

---

## 五、录像与 AI 的故障耦合：证伪

外部复审建议把 KJ-R09-003 提升为 P1。本轮先做实验，再决定改不改。

**实验**：实验室 2 路合成流、2 秒 GOP、v0.36.7。对 3 个运动解码器进程发 `SIGSTOP`，冻结 90 秒。

```json
{"decoders": [330, 38, 39], "queue_full_delta": 2, "forcing_reconnect_delta": 0,
 "upstream_ended_delta": 0, "segments_delta": 4.0, "bytes_delta": -6143904.0,
 "motion_frames_delta": 75.0,
 "verdict": "recording continued while the decoder was blocked"}
```

**代码依据**（不是猜测，是读出来的）：

- `internal/decode/decode.go:182` `Write` 先拷贝帧，再 `select { case e.in <- buf: default: skipping = true }` —— 非阻塞，队满就丢。
- 写 ffmpeg stdin 的是另一条 goroutine（`internal/decode/decode.go:314-334`），不持锁，卡住的解码器无法阻塞 Hub 的 `consume`、Recorder 或看门狗。

**结论**：AI 与录像共用 `KindRecord` 订阅者，但 AI 有自己的有界队列，**不构成录像风险**。加 `KindAI` 只会多一层代码，行为不变。KJ-R09-003 标记 **DISPROVED**。

未做：`TestWriteNeverBlocksOnAStuckDecoder` 单测（只有代码阅读 + 生产/实验观测支撑）。这条缺口写在审计册里。

---

## 六、HEVC 随机接入：真正的原因

### 6.1 先把证据摆开

附录：`runs/r10/hevc_au.py`（切访问单元）、`poc_probe.py` / `strip_rasl.py`（构造起播片）、`live_probe.py`（实测首字节与字节数）。

- 实验室 x265 开 GOP 流里**没有 IDR**，第一帧是 CRA；每个 CRA 后恰好 1 个 `RASL_N`，随后是 `TRAIL_R/TRAIL_N`。
- 完整文件连续解码：0 条错误。从 CRA 直接解码：0 条。丢掉 RASL 后从 CRA 解码：0 条。
- 加 `-flags low_delay`：0 条。加 `-use_wallclock_as_timestamps 1`：0 条。两者 + libx264：0 条。
- **加 `-fflags nobuffer`：4 条。** 同一文件、同样命令，`-fflags nobuffer` 下读 20 帧得到 **0 字节**（`md5 = d41d8cd9…`，空输出），不加得到 18,432,000 字节。

### 6.2 两个独立的原因，别混

1. **`-fflags nobuffer` 让解码器丢掉探测缓冲。** 最坏情况一帧都不出，并且凭空制造 4 条缺失参考帧错误。**已删**（KJ-R10-002）。
2. **起播时丢掉接入点之前的前导帧，会断掉一条 4 帧的引用链。** RASL 引用接入点之前的最后一帧，RASL 之后的几帧又引用 RASL，所以任何\"把这段去掉\"的做法都会报 4 条。Round 08/09 的 RASL 过滤器正是在做这件事：**错误数不变，还多丢了能用的画面**。已删除。

### 6.3 实测（5 次 × 6 秒，HEVC 镜头，`codec=h264`）

| 版本 | 首字节 | 6 秒字节数 | `Could not find ref` |
|---|---|---|---|
| v0.36.7（`nobuffer` + RASL 过滤） | 2538–3345 ms | 524–721 KB | 20（4/会话） |
| 只删 `nobuffer`，过滤还在 | 1815–2296 ms | 720–852 KB | 20 |
| 删 `nobuffer` + 禁用过滤（临时补丁） | 1738–1835 ms | 720–786 KB | **0** |
| 最终代码（删 `nobuffer`，删过滤，丢接入点前帧） | 1654–2036 ms | 655–852 KB | 20 |

最后一行说明：**丢接入点之前的前导帧同样会断链**，所以最终版保留这批帧、只丢空帧（`keepFrame`）。

### 6.4 诚实结论

- H.264 起播、IDR 起播：**0 条**。
- 从不发 IDR 的开 GOP 流起播：**每个会话 4 条缺失参考帧日志，画面可用**。
- 首字节从 2.5–3.3 秒降到 1.7–2.0 秒。
- 20 次独立起播样本的旧结论（20/20 × 4 条）**依然成立**，但归因改了：不是\"必须按 POC 过滤\"，而是\"不要把接入点的前导帧切掉\"。

---

## 七、观看者端到端恢复：未执行，只有单测

v0.36.7 的 `ViewerKeyframeWait`（15 秒）只有 Hub 单测证明\"超期关闭\"。本轮**没有**跑通\"服务端关闭 → 客户端重连 → 画面推进\"的端到端链路。

原因写清楚：合成推流器每 2 秒一个关键帧，造不出\"长时间没有随机接入点\"；用 `docker pause` 制造静默，Hub 的 10 秒卡死看门狗会先重连上游，走的是另一条路径。要真做，需要给推流器加\"只发 P 帧\"的模式，本轮预算没排上。

所以：
- 服务端有界结束：**单测证明**（`internal/hub/viewer_starve_test.go`，4 个用例，含前后对照）。
- 客户端自动重连：**代码阅读**（`player.js` 的 `watchdog` 12 秒/24 秒、`fetchLoop` 退避）。
- 端到端恢复：**NOT RUN**。
- 共享转码路径的恢复行为：**NOT RUN**。

浏览器播放本身本轮验过：真实 Chrome（`channel=chrome`），`readyState 4`、`videoWidth 1280`、`currentTime 1.595 → 5.343`、`playing=true`。Playwright 自带的 Chromium 没有 H.264，用它测会假阴性。

---

## 八、共享转码：架构与实际生产者数量

**代码**：`internal/livetx`（新包）
- 共享键：镜头 + 源码流编码 + 目标高度 + 码率 + 帧率 + 低带宽档 + 音频参数。任一不同就不共享。
- 生产者：一个 ffmpeg，`-movflags +frag_keyframe+empty_moov+default_base_moof`。
- 观看者：各自有界队列（默认 64 帧），满了丢最旧的、只保留最新分片，**不阻塞生产者**。
- 迟到者：初始化段（ftyp+moov）+ 最近一个完整分片（moof+mdat），因此不必等下一个关键帧。
- 回收：最后一个观看者离开 5 秒后停编码器；停掉时从 Hub 表里摘除。
- 错误：生产者退出 → 所有客户端拿到 `ErrProducerClosed`，不是静默黑屏。

**开关**：`stream.shared_transcode: true` 或 `KANJIA_LIVE_SHARED_TRANSCODE=1`，**默认关闭**。
**边界**（写在 Release Notes 里，不藏）：只有视频、没有音频；视频参数不同不共享；原型证据只在实验室。

**实际生产者数量**（`/proc/<pid>/cmdline` 计数，不是 `docker top`）：

| 观看者 | 每观看者路径 x264 峰值 | 共享路径 x264 峰值 |
|---|---|---|
| 1 | 1 | 1 |
| 2 | 2 | **1** |
| 3 | 3 | **1** |

---

## 九、共享前后配对对照

同一镜像（`kanjia:r10d` = v0.36.8-dev）、同一合成输入（HEVC 1280x720、10 秒 GOP）、同为 18 秒、只切换开关。容器 CPU 为 `docker stats` 采样均值。

| 观看者 | 每观看者 CPU 均值 / 峰值 | 共享 CPU 均值 / 峰值 | 变化 |
|---|---|---|---|
| 1 | 44.86% / 55.92% | 64.18% / 89.27% | **+43%（变差）** |
| 2 | 85.76% / 106.14% | 59.02% / 62.32% | **−31%** |
| 3 | 135.69% / 186.00% | 64.90% / 80.71% | **−52%** |

字节数：共享路径每个观看者拿到完全相同的量（3 观看者各 3,080,192 B），每观看者路径各 2,686,976 B。

**单观看者为什么更贵？** 这一跑是冷启动：首字节 1359 ms，而后两次共享跑的首字节是 11 ms 和 9 ms（生产者已在跑）。冷启动的编码器初始化 + 流预热都在采样窗口里。这个差异是测量条件造成的，**不能**当成\"共享更费 CPU\"的结论，也不能反过来声称单观看者没有回退——**没有做冷/热分离的对照，本轮不下结论**。

对照 Round 09 的旧数（62.28 / 107.75 / 149.30）：绝对值和本轮不同，因为合成流参数变了（旧的是 2 秒 GOP、无 `--gop`），**两轮的数不能直接比，只能看斜率**。本轮斜率：每观看者 +50 个百分点/人，共享 +0.4 个百分点/人。

---

## 十、MISS 退避复位边界

旧判据：\"收到过媒体 **或** 活了 10 秒\"。会把以下情况当成稳定并把退避重置回 1 秒：只收到 1 帧、只有音频、连上但没画面。反过来，一次长故障把退避涨到 30 秒后，**永远不会复位**——这正是 Round 09 修的那个\"以后每次抖动都等 30 秒\"。

新判据：**30 个视频帧且存活 ≥2 秒**。音频帧不参与。新增 `incident_attempt`，只增不清，日志里同时给 `attempt`（当前退避阶段）与 `incident_attempt`（本次事故累计尝试次数）。

单测 4 个用例（单帧、纯音频 30 秒、10 秒无帧、稳定后复位），失败前抓到的真实输出：

```
reconnect_test.go:31: single video frame: stableSession(1 video frames, 50ms) = true, want false
reconnect_test.go:31: audio only for 30 s: ... = true, want false
reconnect_test.go:31: ten seconds with no frames: ... = true, want false
reconnect_test.go:62: incident after a stable session = 0, want 5: a reset must not clear it
```

残余风险：30 帧 / 2 秒是固定门槛，低于 ~15 fps 的慢镜头在 2 秒内凑不满 30 帧，退避会一路涨到 30 秒上限。方向安全（越等越久但不会无限快），慢镜头重连会变慢。

---

## 十一、告警的实际检测与解除延迟

设计值：视频写入门限 45 秒，评估 tick 60 秒 → **真实检测窗口 45–105 秒**，不是\"45 秒立即告警\"。Round 09 的 Release Notes 里\"停录 45 秒就会报警\"这个说法**不准确**，本轮在 v0.36.8 的 Release Notes 里改成\"45 秒门限、最多约 105 秒发现\"。

**实测**（实验室，冻结推流器，让摄像头\"在线但不写入\"）：

```json
{"known_alerts": 0, "detect_s": 80.2, "kind": "camera_offline",
 "detail": "镜头 lab-2 已经 1 分 24 秒没有录像（状态码 0）"}
```

- 检测耗时 **80.2 秒**：60 秒离线宽限 + tick + 5 秒轮询粒度。
- 升起来的是 `camera_offline` 而不是 `record_gap`：因为上游在 10 秒卡死看门狗处就被重连了，`online` 变 false，`record_gap` 的前提（在线但没在写）不成立。
- 解除：**未观察到**。`docker pause` 之后推流器容器在解冻时退出（`--rm`），摄像头没回来，告警按预期保持打开（count 涨到 12）。这不是\"告警不解除\"的证据，是\"摄像头确实没回来\"。

`record_gap` 的端到端触发本轮**没有**造出来——实验室里造\"在线但不写\"比造\"离线\"难，因为 Hub 的看门狗会先把会话换掉。这条留给下一轮，或等生产自然复现。

`LastSegmentEnd` 陈旧读取的根因**仍未确认**（KJ-R07-009），本轮没有新增证据，保持 OPEN。

---

## 十二、录像覆盖与可播放性抽样

### 12.1 覆盖

部署前快照（`cmd/kjcover`，窗口 2026-12-09T16:00Z → 2026-12-10T08:35Z，16 小时 35 分）：

| 镜头 | 覆盖率 | 空洞数 | 最长空洞 | 归因 |
|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 95.1% | 195 | 2292 秒 | 主要是 v0.36.1 的 38 分钟停录（v0.36.2 已修），其余为升级窗口 |
| `14e50f073c83a0d2#2` | 232 秒空洞 | — | — | 同上 16:03 那次 3.7 分钟事件 |
| `4f83d53103567a43#1` | 99.8% | — | 82 秒 | v0.36.0 升级窗口 |

工具自校验：`indexed + gaps == window` 精确成立。Round 07 报告里 A1/A2 的 221 秒 / 232 秒差异，来自那个临时脚本混用了\"开放段 + 窗口边缘\"两种基准，**不是数据问题**——本轮用同一窗口、同一工具复核。

### 12.2 可播放性（6 段，三个应录像镜头各 2 段）

区分四件事：文件存在 / 索引有效 / ffprobe 能读元数据 / 能解码真实帧。本轮做到第 4 层。

| 段 | 索引时长 | 字节 | ffprobe | 解码 30 帧 |
|---|---|---|---|---|
| `14e50f073c83a0d2/1/20261211/010350.mp4` | 116.0 s | 2,205,314 | hevc 640x360, 116.77 s | rc=0 |
| `14e50f073c83a0d2/1/20261211/005849.mp4` | 300.6 s | 5,526,039 | hevc 640x360, 302.42 s | rc=0（1 条 dts 警告） |
| `14e50f073c83a0d2/2/20261211/010350.mp4` | 116.0 s | 2,194,103 | hevc 640x360, 116.86 s | rc=0 |
| `14e50f073c83a0d2/2/20261211/005849.mp4` | 300.6 s | 5,563,268 | hevc 640x360, 302.21 s | rc=0 |
| `4f83d53103567a43/1/20261211/010354.mp4` | 112.3 s | 1,046,300 | hevc 864x480, 112.50 s | rc=0（2 条 dts 警告） |
| `4f83d53103567a43/1/20261211/005853.mp4` | 300.2 s | 2,697,753 | hevc 864x480, 300.66 s | rc=0（2 条 dts 警告） |

6/6 解得出帧。**4/6 出现 `Application provided invalid, non monotonically increasing dts`** —— 时间戳不严格单调，解码仍成功，但导出/转封装可能受影响。登记 **KJ-R10-003（P3，OPEN）**。

**真实播放器**：浏览器播放验过（§七），但**没有用桌面播放器（VLC/MPV）打开过录像文件**。这条写 NOT RUN。

---

## 十三、本轮新增问题

见 `docs/audits/AUDIT-ROUND-10.md` 的统一登记册。本轮新增：

| ID | 严重度 | 标题 | 状态 |
|---|---|---|---|
| KJ-R10-001 | P2 | 长 GOP 摄像头永远连不上（10 秒卡死门限卡在第一个 IDR 该到的时刻） | FIXED |
| KJ-R10-002 | P2 | `-fflags nobuffer` 让实时转码可能一帧都不解，并制造 4 条缺失参考帧错误 | FIXED |
| KJ-R10-003 | P3 | 录像文件时间戳不严格单调（4/6 样本），导出/转封装有风险 | OPEN |

状态变化：KJ-R09-001（HEVC POC）→ 归因改写 + 部分修复；KJ-R09-002（孤儿告警）→ FIXED；KJ-R09-003（AI 耦合）→ DISPROVED；KJ-R07-003（事故计时）→ 保持 FIXED，本轮无回归；KJ-R07-009（陈旧 `LastSegmentEnd`）→ 保持 OPEN。

---

## 十四、实际代码变更

commit `cdb9b52`（23 个文件，含 4 个新测试文件、1 个新包）：

| 区域 | 文件 | 变更 |
|---|---|---|
| 实时起播 | `internal/runtime/live.go` | 删 `-fflags nobuffer`；删 RASL 过滤；`keepFrame` 只丢空帧；接入点日志带 `pre_join_frames` |
| 实时起播 | `internal/media/nal.go` | `IsRASL` 注释改为\"不要用它过滤实时流\"，附实测代价 |
| 连接 | `internal/hub/hub.go` | `delivered` 标志，首帧前给 3 倍宽限 |
| 重连 | `internal/source/misssource/misssource.go` | `stableSession` 需 30 视频帧 + 2 秒；`incident` 计数独立；`dial_ms` / `video_frames` / `audio_frames` 入日志 |
| 告警 | `internal/store/{schema.sql,store.go,alerts.go}` | `alerts.resolved_note` 列 + `ResolveAlertsForSubject` |
| 告警 | `internal/httpapi/handlers_cameras.go` | 删除摄像头时收尾其未解决告警 |
| 共享转码 | `internal/livetx/`（新） | 生产者/客户端/环形缓存/ISO BMFF 分帧 |
| 共享转码 | `internal/runtime/live_shared.go`（新） | 共享路径接入、ffmpeg 参数复用 |
| 共享转码 | `internal/config/config.go` | `stream.shared_transcode` + `KANJIA_LIVE_SHARED_TRANSCODE` |
| 实验室 | `scripts/testing/medialab.py` | `--gop`、`--shared` |

删除：`internal/runtime/rasl_filter_test.go`、`internal/runtime/join_frames_test.go`（被证伪的过滤器连同它的测试一起走）。

---

## 十五、测试结果

| 项 | 结果 |
|---|---|
| `go build ./...` | PASS |
| `go vet ./...` | PASS |
| `go test -count=1 -p 4 ./...` | **30 个包全部 ok，0 FAIL** |
| `internal/livetx` 连跑 3 次 | ok（0.699 s） |
| race（hub / recorder / runtime / httpapi / store） | 本轮未单独重跑 → **NOT RUN** |
| `check_encoding.py` | 757 文件，0 问题 |
| `check_secrets.py --all` | 6518 项，0 发现 |
| `check_js_syntax.py` | 20 文件，0 问题 |
| `govulncheck` | **NOT RUN**（依赖未变，按分层门禁可延后） |
| 部署前置检查 | 13 项 PASS，0 FAIL（含游离实例检查、备份 `b0d134f4ed0d82a0`） |
| 部署后验收 | **20 项 PASS，0 FAIL** |
| 真实媒体解码 | 6/6 段解出 30 帧 |
| 真实 Chrome 播放 | PASS（`readyState 4`，1280 宽，时间推进 1.595→5.343） |
| 端到端观众恢复 | **NOT RUN** |
| 24 小时长跑 | **INCOMPLETE** |

新增测试（8 个文件级改动）：

- `internal/hub/first_frame_grace_test.go`：首帧宽限（前后对照：旧条件 → `upstream opened 3 times, want 1`）
- `internal/runtime/live_start_test.go`：前导帧不被过滤、空帧被丢
- `internal/source/misssource/reconnect_test.go`：稳定判据 4 例 + incident 计数
- `internal/store/alerts_test.go`：按 subject 收尾且保留历史
- `internal/httpapi/handlers_cameras_test.go`：删摄像头收尾相机级与镜头级告警
- `internal/livetx/livetx_test.go`：共享、参数不同不共享、迟到者播种、慢观看者不阻塞、生产者退出、闲置回收、关闭、分帧、损坏长度

---

## 十六、发布、部署与资产身份

| 项 | 值 |
|---|---|
| commit | `cdb9b52` |
| tag | `v0.36.8` |
| Release | https://github.com/lebond2021/kanjia/releases/tag/v0.36.8 |
| Release 二进制 sha256 | `4a83e21b8455527e4563362e3628ee2b7e682247a2c356caadc0fb3432e7df34`（20,835,472 B） |
| 本地镜像 | `kanjia:v0.36.8`，`docker image inspect .Id` = `sha256:bd6ab95655fe895c45bcf9d987b62189f64d9d67e0aa7a52a4f47daad65264b5` |
| 传输归档 | 214,090,090 B，sha256 `455d558261cbb6318df3112ed0f20adc2a47ac51bef477f9d27e6238a647a0fc`（gz，上传后远端 `sha256sum` 一致） |
| 生产镜像 config digest | 以 `-version` 自报 `v0.36.8 (cdb9b52)` 证明身份 |
| 在线 CI | **未核实**（本轮未查 GitHub Actions 触发记录） |

manifest digest 与 config digest 是不同对象；`docker images` 显示的 ID 在 save/load 后可能变（传输层），**不能**拿两个不同种类的摘要对比然后说\"内容不一致\"。

---

## 十七、本地资源与清理

| 项 | 预算 | 实际 |
|---|---|---|
| 容器 | ≤6 | 峰值 5（kj-nvr + 2 pub + kj-rtsp + 1 个 Go 构建） |
| 媒体实验室 | 同时 1 套 | 1 套 |
| 合成摄像头 | 默认 1–2 路 | 2 路 |
| 单次媒体实验 | ≤30 分钟 | 单次最长约 6 分钟，累计 4 次 |
| 构建/测试 | GOMAXPROCS=3、`-p 4` | 遵守 |
| 测试录像 | ≤5 GB | 实验室录像按轮清理 |

清理：实验室容器与网络已拆除；开发镜像 `kanjia:r10d` 待删；保留 `kanjia:v0.36.8`（当前生产）与 `kanjia:v0.36.7`（回滚）。

**回滚能力核对**：本地保留 v0.36.8 / v0.36.7；生产主机上 v0.36.7 镜像仍在（部署守卫 \"rollback image present\" 通过）。本地清理不等于生产镜像丢失——但要提醒：生产的 v0.36.6 及更早镜像已不在，回滚只能回一跳。

---

## 十八、历史报告纠错

1. **Round 09 \"停录 45 秒立即告警\"** → 实际是 45 秒门限 + 60 秒 tick，窗口 45–105 秒；本轮实测摄像头侧 80.2 秒。
2. **Round 09 的\"20 次样本 80 条错误 / 加 joinFrames 后 84 条\"** → 84 那条是\"额外调试样本\"混入，正式样本仍是 20 次 × 4 = 80 条；两者不能相加当总量。
3. **Round 09/10 早期把 POC 错误记作\"当前图像 POC\"** → ffmpeg 打印的是**缺失参考帧**的 POC，不是当前图像的 POC。本报告已按此改写。
4. **\"文件存在 / 索引有效\"曾被当成\"可播放\"** → 本轮区分四层，只对 6 段做到\"真实解码\"。
5. **Round 08 的 59700 秒 \"6 小时窗口\"** → 实为 16 小时 35 分。
6. **A1/A2 完全相同缺口的旧解释** → 已用逐镜头实际输出复核，差异来自脚本基准混用。
7. **`docker top` 数进程** → 从 Round 10 起改用 `/proc/<pid>/cmdline`；旧结论（\"1 个观看者 0 个 x264\"）作废。
8. **生产 4 个会话启动 vs 6 个转码进程** → 统计口径不同（会话是连接，转码是进程），不能相减；旧报告未说明，本轮已注明。

---

## 十九、下一轮最值得做的 5 件事

1. **观看者端到端恢复**（§七唯一缺口）：给合成推流器加\"只发 P 帧\"模式，跑通服务端关闭 → 浏览器/FFmpeg 重连 → 画面推进，并覆盖共享转码路径。
2. **共享转码的冷/热分离与生产灰度**：先把单观看者的 +43% 解释清楚（冷启动 vs 真开销），再在一个真实镜头、一个客户端上开开关观察一天。
3. **时间戳单调性（KJ-R10-003）**：找出 `non monotonically increasing dts` 的来源（`-use_wallclock_as_timestamps` + 录制器重打时间戳的组合最可疑），影响导出。\n4. **`LastSegmentEnd` 陈旧读取的根因**：最有价值的一条长期 OPEN，需要生产自然复现时的即时快照。
5. **24 小时长跑 + 真实播放器抽检**：VLC/MPV 打开 6 段录像，把\"可播放\"从 ffmpeg 层提到用户层。
