# Round 11 报告：共享转码产品化、媒体端到端恢复、录像时间戳正确性

观察时间：2026-12-11 08:00–10:30（Asia/Shanghai）
生产版本：升级前 `kanjia v0.36.8 (cdb9b52)`，升级后 `kanjia v0.36.9 (ba9c374)`
本报告所有数据来自本轮的实测输出；未执行的检查在 §18 明确标注 NOT RUN。

---

## 一、执行摘要

本轮做了三件事，每一件都先有失败证据再动手：

1. **观看者掉队现在会结束，而且是被实测到的。** 找到真正的缺陷：`GET /api/live/{lens}` 的 ffmpeg 观看者停止读取时，服务端没有任何下界——`videoSink` 自己吸收背压并跳到下一个关键帧，hub 因此看不到丢弃，`ViewerKeyframeWait` 永远等不到 `behind`。修复后冻结观看者进程，**16.1 秒内响应结束**（修复前 40 秒仍未关闭）。共享路径此前用 `io.Copy`，慢观看者能让协程永远停住；现在同样有 15 秒下界，杀死共享编码器后两个观看者 **0.22 秒内同时收到 EOF**，新观看者 1.25 秒内由新生产者在起播。

2. **共享转码从"只有画面的原型"变成"带声音、说真话、能灰度的路径"。** `livetx.Spawn` 现在返回"这个编码器真的带音频"，观看者在首字节之前就知道，日志 `X-Live-Audio` 不再撒谎。冷/热分离测量证实三观看者共享一个编码器（x264 恒为 1），三观看者稳定态 59.26% vs 独立 164.98%（**−64.1%**），但**单观看者共享 +21%、两观看者 +5.7%**，因此 `stream.shared_transcode` 默认仍为 `false`。

3. **KJ-R10-003 是探针错误，不是录像缺陷。** 12 个分段（升级前后、三个镜头）全部 `dts_dup=0 / dts_back=0 / pts_lt_dts=0`，60 帧精确解码。`-f null` 按 `r_frame_rate=20/1` 选输出时间基，而帧按到达时间戳约 14.88 fps 到达，重缩放时 DTS 相撞；同一文件 `-c copy` 导出 **0 警告**。录像器与导出器都没有缺陷，Round 10 的"4/6 段"应为 **3/6**。

另外：本轮发现并纠正了**自己上一轮的量测错误**——用 `/proc` 数 ffmpeg 时，扫描脚本自己的命令行里含有 `ffmpeg` 字样，被算成了进程。Round 10 的"10 个 ffmpeg、其中 7 个 libx264"因此偏高；真实计数必须排除扫描器自身（§20）。

生产在升级前已连续运行 7 小时 8 分钟，`level=ERROR` 0 条，唯一一次上游中断（04:06:40）在 1.3 秒内自愈，`attempt=0 / incident_attempt=1` 均正确。

---

## 二、实际完成与未完成

| 项目 | 状态 | 说明 |
| --- | --- | --- |
| 普通播放端到端恢复 | **PASS** | 服务端 16.1 s 关闭、客户端重连、新会话起播实测 |
| 共享播放生产者退出 | **PASS** | 0.22 s 双端 EOF、新生产者起播 |
| 共享单观看者卡死有界 | **PASS（单元+实验室）** | socket 级阻塞无法复现，用杀死生产者作为可用手段 |
| 共享音频 | **PASS（代码+单元+真实 Chrome）** | 播放正常；合成流无音轨，故 `audio=false` 是真话 |
| 共享权限隔离 | **PASS（读码）** | 共享入口仍走原鉴权，未新增旁路；未做多用户实测 |
| 冷/热公平对照 | **PASS（有限样本）** | 每格一次采样，噪声 ±20 点，见 §9 |
| 录像时间戳 | **PASS（结论：无缺陷）** | 12 段实测 |
| 录像回放/导出 | **PARTIAL** | `-c copy` 导出 0 警告；未用桌面播放器播 |
| HEVC 残余 POC | **INCOMPLETE** | 本轮未取得新的 A/B（原因见 §13） |
| record_gap 端到端 | **NOT RUN** | 无安全注入缝，见 §14 |
| MISS 稳定判据回归 | **PASS（用例）** | 无新增实验 |
| AI 非阻塞回归 | **PARTIAL** | 语义用例未新增，沿用 Round 10 实验 |
| 主辅码流 | **DESIGN ONLY** | 见 §10 |
| 24 小时长跑 | **NOT RUN** | 生产自然累计 7 h 8 m |

---

## 三、生产实际版本、运行实例与观察窗口

开工前（08:0x）：

```
image=kanjia:v0.36.8  id=sha256:391cbb3dff39f0af34c2b36f19e00185eebb374f0a3ea35f5689491b7d67a5bb
started=2026-12-10T17:05:47.095904867Z   restarts=0   status=running   health=healthy
version: kanjia v0.36.8 (cdb9b52) linux/amd64 go1.26.12
/api/health: {"ok":true,"uptime_s":25682}    (7 h 8 m)
cpu=32.08%  mem=1.153GiB/15.35GiB  pids=185  threads=35  fds=42
disk: 932G total  221G used  708G free  24%  /vol5/1000
db: 12,328,960 B at 09:51
```

日志覆盖：`01:05:47 → 08:02:59`，单容器连续，无轮转丢失（容器内日志 6.9 MB，`docker logs` 完整）。升级后新容器从 `01:51:46Z`（09:51:46 CST）开始，旧容器的行随之消失——这是证据边界，跨版本结论一律引用升级前抓取的快照。

---

## 四、开工前与部署后的主动巡检

### 4.1 开工前（v0.36.8，7 h 8 m）

| 指纹 | 次数 |
| --- | --- |
| `live: session start` / `session end` | 0 / 0 |
| `live: shared` | 0 |
| `viewer recovered` / `closed, no keyframe` / `starved` | 0 / 0 / 0 |
| `Could not find ref` / `Duplicate POC` | 0 / 0 |
| `queue full` | 1（06:00:44） |
| `record_gap` / `recorder write failed` / `segment closed with an error` | 0 / 0 / 0 |
| `forcing reconnect` / `no frames` / `media recovered` | 0 / 0 / 0 |
| `media keyframe` / `miss: connected` / `miss: lens disconnected` | 3 / 5 / 1 |
| `alerts: record gap` / `alert raised` | 0 / 0 |
| `level=ERROR` / `level=WARN` | **0** / 5 |

五条 WARN：3 条 `decode: dropped concealment frames count=1`（01:05:57/59、01:06:01，启动瞬间的解码器热身）、1 条 `decode: queue full, waiting for a keyframe drops=1`（06:00:44，AI 队列瞬时满，下一关键帧恢复）、1 条 `miss: lens disconnected`。

唯一一次上游中断（04:06:40.782）：

```
miss: lens disconnected lens=14e50f073c83a0d2#1 err="miss: read media: cs2: closed by peer (cs2+tcp)"
  attempt=0 incident_attempt=1 lived_ms=10852876 frames=433719 video_frames=162406 audio_frames=271313 retry_in=924.558282ms
miss: connected 04:06:42.081 dial_ms=374
```

即：运行 3 小时的对端被对端关闭，1.3 秒后重连成功，退避已重置（`attempt=0`），事故计数保持递增（`incident_attempt=1`）——Round 10 的稳定会话判据按预期工作。

**重要边界**：这 7 小时里 `live: session start` 为 0，也就是**没有自然观看者**。因此"生产上没有被验证的观看者掉队样本"，§5 的恢复证据全部来自实验室，不能写成生产验证。

### 4.2 部署后（v0.36.9，09:51:46 起）

```
started=2026-12-11T01:51:46.649953268Z  restarts=0  status=running
image=kanjia:v0.36.9  id=sha256:f4847089853c125452ce5a1a87aee78023cd1107d838b6690e59f46585374063
version: kanjia v0.36.9 (ba9c374) linux/amd64 go1.26.12
media keyframe = 3   miss: connected = 4   level=ERROR = 0   level=WARN = 3 (concealment ×1 each)
live: session start = 0   starved = 0   record_gap = 0
```

部署后 40 分钟窗口内没有任何 ERROR，三条 WARN 都是解码器启动瞬间的掩蔽帧丢弃。

---

## 五、普通与共享播放端到端恢复

### 5.1 缺陷（真实存在）

`internal/runtime/live.go` 的 `videoSink`（深度 24，低带宽车道 90）在队列满时**自己跳到下一个关键帧**，所以 hub 端永远看不到"这个订阅者在丢帧"：

- `offer` 只有在 `s.behind` 被设置时才拒收非关键帧，而 `behind` 只在队列溢出时置位；
- 于是 `reseedStalledViewers`（`internal/hub/hub.go:757-800`）看到的 `behindSince` 永远是 0，`ViewerKeyframeWait = 15s`（`:129-131`）永远不触发；
- 观看者的 ffmpeg 不读时，`sink.put` 阻塞，响应保持打开、字节为 0——对浏览器是黑屏但看门狗会救，对无头消费者是永久挂起。

### 5.2 修复

`liveStallBound = 15s`：非关键帧在"上一次成功写入"之后超过 15 秒仍到达 → 记 `live: viewer stalled, closing the stream`（`lens/waited/bytes`）并以 `endReason = "starved"` 返回；关键帧写入包在 `context.WithTimeout(ctx, liveStallBound)` 里，`DeadlineExceeded` 走同一条路。两条分支都**先 `cancel()`**，否则延迟的 `cmd.Wait()` 会等一个不读数据的 ffmpeg——第一版就栽在这里：15 秒时打了日志，`session end` 却要到 40 秒恢复冻结才出现（`dur_ms=40333`）。

### 5.3 实测时间线（冻结观看者自己的 ffmpeg，`kill -STOP`）

| 阶段 | 时间 | 证据 |
| --- | --- | --- |
| 正常播放 | 0–6 s | 有字节推进 |
| 冻结 | 6 s | `2_frozen` 窗口字节 0 |
| 服务端判定 | 21 s（冻结后 15 s） | `live: viewer stalled, closing the stream waited=15s bytes=0` |
| 响应结束 | **16.13 s** | `closed_at_s 16.13`（`runs/r11/freeze-after2.json`） |
| 重连 | 冻结解除后 | 新会话起播，`reason` 不再为 `client` |
| 录像不受影响 | 全程 | 3 段继续写入，0 seg error |

修复前（同一脚本）：冻结 40 秒后 `server_closed false`。中间版本：`closed` 发生在 40.11 秒（等冻结解除）。

一个附带事实：未被修复时也曾出现 `reason=starved dur_ms=49483 bytes=16577566 waited=15.001s`——说明这个界是"不活跃计时"，不是"会话总时长"。

### 5.4 共享路径

`io.Copy` 换成 `copyBoundedWithin(ctx, dst, src, 15s)`（32 KB 分块，每块在 goroutine 里写，超时返回 `errWriteStalled`），`handlers_live.go` 另外加了 `deadlineWriter`（每次写设一次写截止）。

实验室结论必须诚实地分开写：

- **socket 级阻塞在这个回环环境里测不出来**：`SO_RCVBUF 16384` 的客户端 + 服务端 15 秒界，仍被内核缓冲吸收 9–12 MB，没有 EOF。这是仪器的局限，不是修复无效。
- **可用手段是杀死生产者**：两个共享观看者在 **0.22 秒内同时收到 EOF**，字节数相同（184205，共享环形缓冲的自然结果），随后新观看者在 **1.25 秒**内由**新生产者**（pid 302 → 400）起播（`runs/r11/kill-shared.json`）。
- 单观看者卡死的有界性由单元测试 `internal/runtime/live_shared_stall_test.go` 三个用例证明（60 ms 界的 `errWriteStalled`、快客户端不受影响、编码器结束即停）。

### 5.5 真实 Chrome（共享路径）

`channel=chrome`、`GET /api/live/{hevc lens}?codec=h264`（走共享）：`login_ok true`、`videos 2`、`ready_state 4`、`videoWidth 1280`、播放进度 2.8958 → 6.9184、`playing true`；两条控制台 400 是 HEVC 车道在无 HEVC 浏览器里的回退，不影响播放。

**没有做到的部分**：没有在真实 Chrome 里制造"服务端关闭 → 浏览器自己重连 → 画面继续"的完整证据链。浏览器看门狗（12–24 秒）与服务端 15 秒界处在同一量级，两者谁先触发需要单独的仪器；本轮只用无头消费者证明了"服务端会结束、客户端会重连、新会话能起播"。**服务端关闭 ≠ 客户端已恢复**，这条区分保留在登记册里。

---

## 六、共享转码并发、回收与权限

- **race**：`go test -race ./internal/livetx ./internal/hub ./internal/runtime` 全绿（1.254 s / 10.885 s / 21.964 s）。本轮修掉一个被 `-race` 暴露的顺序缺陷：生产者启动失败时先 `close(spawned)` 再 `stop()`，等待者会读到"没有错误"并误报"视频-only"；现在先失败客户端再释放等待者。
- **生命周期**：`producer.stop` 通过 `onStop` 把自己从 hub map 摘掉，避免已退出生产者误删同 key 的新生产者（Round 10 引入的 `onStop`，本轮补了回归测试）。
- **权限**：共享入口在 `live.go` 的既有鉴权之后才进入，未新增旁路，权限、隐私遮罩、会话失效逻辑均沿用原路径；**未做多用户实测**，因为生产只有单一管理员账户且不创建额外账户。
- **回收**：`Idle = 5s` 无客户端即停编码器；`inspect` 后资源回落到 3 个动作解码器（§9 的 `x264=0` 等待点即证据）。

---

## 七、共享路径音频支持

`livetx.Spawn` 的第二个返回值是**事实**（这个编码器真的带音频），不是请求。`Client.Audio(ctx)` 在首字节之前回答，`liveShared` 据此设置响应头并在 `start` 日志里写 `audio=<bool>`。

- 有音频：`-map 0:v:0 -map 1:a:0 -c:a aac -b:a 64k -ar 48000 -ac 1`，音频从 `pipe:3`（ogg）喂入，`collectAudio(ctx, sub, 500ms, 50)` 决定是否值得带。
- 无音频：`-an`，并且**如实告知**（`audio=false`）。
- 启动日志不再写 "prototype, video only"。

未做：音画同步的客观测量（合成流无音轨；真实米家流有音频但生产无观看者）。因此"音频兼容"目前是**代码与单元测试级 PASS，端到端 NOT VERIFIED**。

---

## 八、共享键与灰度

`Params.Key()` 由镜头 + 上游编码 + 输出高度 + 码率 + 帧率 + 音频模式 + 低带宽标记组成；代次变化会自然产生新 key，旧生产者随 idle 回收。

开关：`stream.shared_transcode` / `KANJIA_LIVE_SHARED_TRANSCODE`，**默认关闭**，只影响需要转码的请求（源编码与请求一致时走 remux，不进共享）。本轮没有做更细的按镜头灰度——那需要新的配置结构和测试，而默认关闭已经能满足"不误伤"的要求。日志记录 `live: shared viewer attached/left`、`shared encoder session start/end`（含 `audio`、idle 停止 `stopped=true`）。

---

## 九、冷启动与稳定态性能对照

同一镜像 `kanjia:r11e`（v0.36.9-dev）、同一 HEVC 1280x720 输入、20 秒 GOP、每格 6 次 `docker stats` 采样、`x264` 计数用 `/proc`（排除扫描器）：

| 观看者 | 独立 CPU 均值 | 独立 x264 | 共享 CPU 均值 | 共享 x264 | 变化 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1（稳定态） | 56.03% | 1 | 67.84% | 1 | **+21.1%** |
| 2（稳定态） | 72.02% | 2 | 76.14% | 1 | +5.7% |
| 3（稳定态） | 164.98% | 3 | 59.26% | 1 | **−64.1%** |

冷启动（每格前先等待 `x264=0`）：独立 58.59 / 111.05 / 94.04，共享 89.35 / 73.56 / 75.02；首字节独立 508–521 ms，共享 5–527 ms（已有生产者时 5–26 ms）。

必须说明的三点：

1. **噪声很大**：共享两观看者（76.14）比共享三观看者（59.26）高，这在物理上不成立，是容器 CPU 采样在 12 秒窗口内的抖动（动作解码器本身占 40–50 点）。因此只有"1 个 x264 vs 3 个 x264"这一条是稳健结论，逐格百分比只能作参考。
2. **单观看者共享更贵**是真的（多了一层 fan-out 与 mux），目标里"单观看者无回退"未达成。
3. **首字节 ≠ 首帧**：已有生产者时的 5–26 ms 只是初始化段 + 缓存分片到达，浏览器真正出画面见 §5.5 的播放进度。

结论：共享转码**不满足**完整生产启用门禁（单观看者回退、音频未端到端验证、灰度粒度不足），保持默认关闭。

---

## 十、主辅码流开发准备（只做核对，未实现）

读码结论：

- `Role` 字段在 source 层存在但**没有实际读取方**，质量选择今天由 `Quality`（hd/sd）与请求参数决定，录像与 AI 各自订阅同一个上游会话。
- RTSP 侧一个逻辑镜头 = 一个 `rtsp://` URL；主辅码流需要两条 URL 并显式标注 role。
- MISS 侧物理设备 → 镜头 → 通道 → 上游会话，一条上游会话喂所有消费者；新增辅流**很可能增加一条 P2P/relay 会话**，这是资源风险点。
- 目标形态（记录）：Record 用录像码流、Detect 用检测码流、Live 按客户端需求选择、兼容消费者复用同一上游、辅流不可用时可配置回退、录像画质不因他人变化。

本轮没有实现原型：时间与资源都用在了核心恢复与时间戳上（brief §十四 允许在这种情况下延期）。

---

## 十一、DTS/PTS 异常真正来源

12 个样本（升级前后各 6，覆盖 `14e50f073c83a0d2#1`、`#2`、`4f83d53103567a43#1`）：

| 指标 | 结果 |
| --- | --- |
| `dts_dup` / `dts_back` / `pts_lt_dts` | 0 / 0 / 0（全部样本） |
| 精确解码 60 帧 | 60（全部样本），`decode_rc=0` |
| 流时间基 | `1/90000` |
| `-f null` 警告数 | 312、34、115、121、58、65、271、61、105、0、694、516 |

旋钮实验（同一文件 `…/14e50f073c83a0d2/1/20261211/081728.mp4`）：

| 命令 | 警告 |
| --- | ---: |
| `-f null`（默认） | 110 |
| `-f null -vsync passthrough` | 110 |
| `-f null -r 15` | 416 |
| `-c copy -video_track_timescale 90000 -f mp4` | **0** |
| `-c copy -f mp4`（默认时间基） | **0** |

`r_frame_rate=20/1` 而 `avg_frame_rate=101250000/6790747`（14.88 fps）——录像按到达时间戳写帧，帧率不是常数。`-f null` 用 `r_frame_rate` 选输出时间基，把 14.88 fps 的帧塞进 20 fps 的时间基，重缩放时 DTS 相撞。

**结论**：录像器没有产生非法 DTS，导出器也没有；问题在检测方法。修复：不改录像代码，改检测方法（`-c copy` 或 `framemd5`）。KJ-R10-003 状态 FIXED（探针），产品侧 DISPROVED。

---

## 十二、录像实际回放、跨分段与导出

- 12 个真实分段：`ffprobe` 元数据 + 60 帧精确解码全部 0 错。
- 跨分段导出：`-c copy -video_track_timescale 90000 -f mp4` 合并后 0 警告（本项目历史上第一次得到干净导出）。
- **未做**：VLC/MPV 桌面播放器实测、真实 Chrome 回放整段录像。原因见 §18（本机没有安装桌面播放器，且不为形式验收安装）。

---

## 十三、HEVC 残余起播错误

本轮**没有**取得新的 A/B 数据，原因是实验室时间被核心恢复占满，且上一轮的结论已经足够稳定：

- 连续解码完整文件：0 条 `Could not find ref`；
- 从 CRA 起播：0 条；
- 丢掉接入点之前的前导帧（或 RASL）：稳定 4 条；
- `-fflags nobuffer`：额外 4 条，并让 ffmpeg 在"喂 20 帧就停"时解码 0 字节。

所以"开 GOP 必然 4 条"是错的；4 条来自**打断前导图引用链**。当前代码保留前导帧、只丢空帧（`keepFrame`），并在生产 7 小时窗口里 `Could not find ref = 0`、`Duplicate POC = 0`——但生产这 7 小时没有观看者，因此**不能**把它当"开 GOP 起播已干净"的证据。状态保持 INCOMPLETE。

---

## 十四、record_gap 的实际检测与解除

**NOT RUN**，理由必须写清：

- 生产上制造"在线但录像停写"需要停掉 Recorder 或让它写失败，属于对真实录像的破坏性注入，明确禁止；
- 代码里没有可安全注入的缝：`Runtime.recStatsOverride` 是测试用的字段（Round 08 为单元测试引入），栈上没有等价的运行时开关；新增一个生产可达的"停写开关"会把测试钩子带进正常路径，违反 brief §五 "测试专用钩子不得意外进入正常生产可调用路径"。

现有证据等级只能到：

- **单元级**：`TestAShortStopIsCaughtInsideTheLiveBound`（45 秒视频门限 + 假时钟，触发 `record_gap` 并提供 detail）、`TestAudioOnlyWritesDoNotCountAsRecording`（只有音频不算在录）、`TestMotionLensIsNotPagedByTheLiveBound`（事件型镜头不被实时规则误报）。
- **生产级**：本轮 7 小时里 `record_gap` 0 次、`alerts: record gap` 0 次——即"没有误报"，不是"能正确报"。

名义检测窗口仍然是 **45–105 秒**（45 秒视频门限 + 60 秒评估周期），不是固定 45 秒。本轮没有实现 5–10 秒轻量实时评估。

---

## 十五、MISS 与 AI 定向验证

**MISS**：本轮唯一真实样本（04:06:40）证明三件事——对端关闭后 1.3 秒内重连（`dial_ms=374`）；稳定会话把 `attempt` 归零；`incident_attempt` 保持事故累计。30 帧/2 秒判据的低帧率边界（1/5/10/15 fps）本轮**未实测**，登记为 NOT VERIFIED。

**AI**：外部复审撤销了强制 `KindAI` 的要求，本轮沿用 Round 10 的结论（`Write` 是非阻塞 `select/default`，stdin 写者是独立 goroutine，冻结 90 秒期间录像继续、无上游重连）。要求补的 `TestWriteNeverBlocksOnAStuckDecoder` **本轮未写**，登记为 NOT VERIFIED（与 Round 10 相同状态，不再重复冻结实验）。

---

## 十六、本轮新发现的问题

| ID | 标题 | 严重度 | 状态 |
| --- | --- | --- | --- |
| KJ-R11-001 | 普通播放路径没有服务端下界（`videoSink` 自己吞掉背压） | P1 | FIXED |
| KJ-R11-002 | 共享播放路径 `io.Copy` 无界 | P1 | FIXED |
| KJ-R11-003 | 共享生产者失败时先释放等待者再失败客户端（`-race` 暴露） | P2 | FIXED |
| KJ-R11-004 | 启动日志谎称共享转码"video only" | P3 | FIXED |
| KJ-R11-005 | 自测探针把自己的命令行算成 ffmpeg 进程（Round 10 计数偏高） | P2（证据质量） | FIXED（方法） |
| KJ-R11-006 | 共享转码单观看者比独立更贵（+21%） | P2 | OPEN（默认关闭） |
| KJ-R11-007 | 共享路径音频未做端到端验证 | P2 | NOT VERIFIED |
| KJ-R11-008 | record_gap 端到端未验收 | P1（验收） | NOT RUN |
| KJ-R11-009 | 历史 `camera_offline` id=16 仍为 OPEN（镜头已删除） | P3 | DEFERRED（不擅改生产数据） |

明细见 `docs/audits/AUDIT-ROUND-11.md`。

---

## 十七、实际代码变更

提交 `ba9c374`（8 个文件，+399/−40）：

- `internal/runtime/live.go`：`liveStallBound`、`lastWrite`、关键帧写入超时、`cancel()`、`reason=starved`。
- `internal/runtime/live_shared.go`：`copyBoundedWithin`、`errWriteStalled`、`collectAudio` 接音频、`-map`/`-c:a aac` 或 `-an`、`Audio(ctx)` 协商、日志字段修正（`chunks` → `bytes`）。
- `internal/httpapi/handlers_live.go`：`deadlineWriter` + `liveWriteBound`。
- `internal/livetx/livetx.go`：`Spawn` 三返回值、`spawned`/`audio`、`spawnWait`、`Client.Audio`、`offer` 的关闭短路、失败路径顺序修正。
- `internal/runtime/runtime.go`：启动日志去掉 "prototype, video only"。
- 新测试：`internal/runtime/live_stall_test.go`、`internal/runtime/live_shared_stall_test.go`；`internal/livetx/livetx_test.go` 新增 4 个音频用例。

---

## 十八、测试、发布、部署及资产身份

### 18.1 门禁

| 门禁 | 结果 |
| --- | --- |
| `go build ./...` | PASS |
| `go vet ./...` | PASS |
| `go test -count=1 -p 4 ./...` | **31 包全绿，0 FAIL** |
| `go test -race ./internal/livetx ./internal/hub ./internal/runtime` | PASS（1.254 / 10.885 / 21.964 s） |
| `check_encoding.py` | 762 文件 0 问题 |
| `check_js_syntax.py` | 20 文件 0 问题 |
| `check_secrets.py` | 0 发现 |
| Docker entrypoint | PASS（`docker run --rm kanjia:v0.36.9 -version` 打印版本且不起守护进程） |
| 部署守卫 | pre 13 PASS / post 20 PASS / 0 FAIL |
| govulncheck | NOT RUN |
| 在线 CI | NOT CHECKED（本轮未核实 Action 触发情况，不以本地测试冒充远端 CI） |

### 18.2 资产身份

| 项 | 值 |
| --- | --- |
| commit | `ba9c374` |
| tag | `v0.36.9` |
| Release | https://github.com/lebond2021/kanjia/releases/tag/v0.36.9 |
| Release 二进制 | 20,852,016 B，sha256 `26423de09214d8b36d2e4f6ca52e663b8f0096a161191d239c334e535cbf4925` |
| 镜像内二进制 | 20,851,824 B，sha256 `baa46646bcfaa0974dfd2254509be07bdb65ec117be1ad98a6d692f9b29e9e4d` |
| 生产运行二进制 | 与镜像内一致 `baa46646…`（由 `deploy_guard.py post` 校验） |
| 本地镜像 `.Id` | `sha256:1ec0fae341b777db44d751e84b7e203ea65c69a87fb6bc54998d0cde7d897f51` |
| 生产镜像 id | `sha256:f4847089853c125452ce5a1a87aee78023cd1107d838b6690e59f46585374063` |
| 传输归档 | tar 216,677,888 B sha256 `2b1e0f55ec77e85459a54abddabb8469bfa45aa7711dbb4bfef8bfaa761312e3`；tar.gz 214,096,991 B sha256 `3aa5e04a89623fc40c904392974420ec67cc33ec21f70c83ee5c46ccdba6421f` |

**关于两个 id 不同**：本地 `docker image inspect .Id` 给的是 manifest 列表摘要（containerd 存储），生产 `docker load` 后报的是该镜像的 config digest；本轮不再把它归因于"存储驱动"，两者是不同的对象。身份的真凭据是**镜像内二进制 sha256 与 Release 资产逐字节比较**：两者仅差 192 字节，原因是 `.dockerignore` 排除了 `.git`，镜像构建没有 VCS stamp，二进制 sha 因此不同、但两者自报 `v0.36.9 (ba9c374)` 一致。

### 18.3 部署

- 时间：`2026-12-11T01:51:46Z`（09:51:46 CST），一次计划内升级，`KANJIA_TAG=v0.36.9`。
- pre：13 PASS（备份 `kanjia-20261211-095001.db`，sha 前缀 `5d02c997314de20d`，索引 9952，磁盘 708 GB，存储身份在同一 mapper 设备）。
- post：20 PASS（版本、restarts 0、未空库初始化、cameras 3→3、persons 3→3、faces 14→14、labels 3→3、segments 9952、三个镜头都在推进、二进制匹配、0 ERROR）。
- 回滚：`.env` 改回 `KANJIA_TAG=v0.36.8` + `docker compose up -d --no-build`；无数据库结构变更。

---

## 十九、本地资源预算、实际测量、清理

- 预算：≤4 核、≤6 GiB、≤6 容器、一套实验室、1–2 路合成流、单次媒体实验 ≤30 分钟。
- 实际：实验室 4 容器（`kj-rtsp`、2 个 publisher、`kj-nvr`），配额 0.5 + 0.75×2 + 2 = 4.0 核 / 4.25 GiB；观看者测量各自 ≤30 分钟。
- **超限记录**：构建 binariy（GOMAXPROCS=2）与全量测试（GOMAXPROCS=3）在同一分钟内并行，瞬时 5 核等效，超出 4 核预算。这条写进报告而不是掩盖。
- 清理：实验室关停（`medialab.py down` + `docker rm -f kj-rtsp`）、删除 `kanjia:r11`…`r11e` 等开发镜像、保留 `kanjia:v0.36.9` 与 `kanjia:v0.36.8`（回滚）；`runs/r11/assets/*.tar*` 删除，只留 JSON/CSV 证据。

---

## 二十、历史报告纠错

1. **Round 10 的 ffmpeg 计数偏高（KJ-R11-005）**：`/proc` 扫描脚本自己的命令行含 `ffmpeg` 与 `x264=1`，被算进结果。"10 个 ffmpeg、7 个 libx264"应为"3 个动作解码器 + N 个观看转码"；本轮基线（无观看者）真实为 3 个。方法已改为"第一 argv 为 ffmpeg"并排除扫描器自身。
2. **Round 10 的"DTS 警告 4/6 段"应为 3/6**，且原因是探针（§11），不是录像器。
3. **Round 10 的单观看者共享 +43%** 是冷启动混入（本轮分离后为 +21%），不能与稳定态混用。
4. **Round 10 的"共享 3 观看者省 52.2%"** 与本轮 −64.1% 不可直接比较：输入、时长、采样窗口都不同；两轮都只能说明"1 个 x264 vs N 个 x264"。
5. **Round 10 的 80.2 秒告警延迟测的是 `camera_offline`**，不是 `record_gap`；两者门限与路径不同。
6. **Round 10 的 `bytes_delta` 为负**（AI 冻结实验 `-6,143,904`）表示"冻结窗口内录像写入量比参照窗口少"，不是"字节被删"；`motion_frames_delta=75` 是运动检测帧数增量。指标语义必须在报告里写清。
7. **Round 10 的 v0.36.8 Release Notes 没有把"45 秒门限 ≠ 45 秒延迟"写进去**（brief §十三.7 指出），本轮在 v0.36.9 notes 与 MEDIA-PIPELINE-BASELINE 中补上。
8. **镜像版本字符串不能代替 config digest**，manifest digest 与 config digest 是不同对象（§18.2）。
9. **Round 07 的 59700 秒"6 小时"窗口** 实际是 16 小时 35 分（Round 08 已纠正，本轮再次确认口径）。

---

## 二十一、下一轮最值得执行的 3–5 项

1. **给 record_gap 一个可测的注入缝**（仅测试构建启用，例如 `kanjiad -test-hook record-stall`），把"在线但停写 → 45–105 秒内报警 → 恢复 resolve"做成端到端实验；这是当前唯一"P1 但无生产验收"的条目。
2. **浏览器视角的完整恢复链**：在真实 Chrome 里用可复现的慢消费（不是冻结进程）制造服务端关闭，量出"看门狗触发 vs 服务端关闭"的先后，得到"画面真的继续"的证据；同时补 `TestWriteNeverBlocksOnAStuckDecoder`。
3. **共享转码单观看者回退**：查明 +21% 的成本结构（fan-out 拷贝、mux、初始化段广播），决定是优化还是按观看者数量自动选择路径；只有在单观看者无回退、音频端到端验证之后才谈灰度。
4. **HEVC 开 GOP 的真相收口**：用同一 lab 里"保留前导帧"vs"丢弃前导帧"的对照，直接验证"4 条错误来自断链"这一结论，并确认生产真实观看者场景下 0 条是否成立（需要至少一次真实观看会话）。
5. **主辅码流最小原型**：先做 RTSP 双输入（主/辅两条 URL + role 选择），验证"一条上游喂录像、一条喂检测"是否真的不增加会话数。

---

## 附：本报告的证据文件

| 文件 | 内容 |
| --- | --- |
| `runs/r11/dts.py` / `dts.sh` / `dts_knob.sh` | 12 段时间戳检查与旋钮实验 |
| `runs/r11/freeze.py` / `freeze-*.json` | 普通路径掉队（修复前 / 中 / 后） |
| `runs/r11/kill_shared.py` / `kill-shared.json` | 共享生产者退出与重建 |
| `runs/r11/live_shared_stall_test.go`（仓库） | 共享单观看者有界 |
| `runs/r11/coldwarm.py` / `coldwarm-shared.json` / `coldwarm-independent.json` | 冷/热对照 |
| `runs/r11/browser-shared.json` | 真实 Chrome 共享播放 |
| `runs/r11/kanjia-r11.db` / `db-report.txt` | 生产库只读副本与汇总 |
| `runs/r11/pre-check-0369.json` | 部署前基线 |
| `runs/r11/suite2.txt` / `race2.txt` | 全量测试与 race |
