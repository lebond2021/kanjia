# 媒体管线技术基线（Round 04 起，滚动修订至 v0.36.11）

本文是跑通之后的“现状说明书”：一条 RTSP/米家视频从摄像头上行到落成可播放文件，中间经过哪些组件、每个组件归谁所有、出问题时哪一层能被观测到。它不提出改造方案，只记录**读源码 + 本地媒体实验室实测**得到的事实，供后续录像可靠性阶段作为对照基线。

- 修订：Round 04 建立（对应 v0.36.0-rc1），Round 06/07/08/09/10/11/13 各追加一次；**每段都标了它属于哪个版本**，不要把 Round 04 的旧事实当成今天的实现。当前代码基线 v0.36.11（commit `d7a8e3e`，2026-12-11）。
- 证据来源：源码（本文件引用到 `path:line`）、`docs/audits/round-04/media-callchain.md`（逐模块调用链，606 行）、`runs/r04/*.csv`（实验室基准）、`runs/r04/decode-ab-*.json`（编解码 A/B）、`runs/r09/*.json`（观看者成本与起播样本）、`runs/r10/*`（起播 A/B、AI 冻结、告警延迟、可播放性抽样）。
- 实验室拓扑：`ffmpeg lavfi → MediaMTX 1.11.3 → Kanjia`，1/4/8 路，H.264 与 HEVC 交替，容器内网 `kj-lab`，不接触任何真实摄像头。

## 1. 一条流的完整路径

```
摄像头/MISS/RTSP
      │  (1) 上行会话
      ▼
internal/source/{misssource,miotsource,rtspsource}
      │  media.Frame（Annex-B，ArrivalMS 为到达时间）
      ▼
internal/hub  ── 每摄像头 1 个 source，GOP 环 + 每订阅者队列
      │
      ├──► internal/runtime/live.go      → 实时页（MSE/HLS/WHEP/RTSP 各自再订阅一次）
      ├──► internal/runtime/motion.go    → internal/decode → ONNX → 事件
      ├──► internal/runtime/face*.go     → 人脸候选（事件抽帧或录像回扫）
      └──► internal/runtime/runtime.go consume → internal/recorder → 分段文件 + segments 行
```

关键结论：

1. **一个逻辑摄像头只有一条上行会话**，与是否有人在看、是否录像、是否开 AI 无关。`runtime.go:522` 无条件 `r.hub.Subscribe(id)`，hub 在第一个订阅者出现时拨号（`hub.go:325-346`）。
2. **主/辅码流在建摄像头时就定了**，不能按消费者分别选择。`handlers_cameras.go:379-384` 写入 `Role`，但没有任何读取方；实际清晰度取 `min(lens.Quality)`（`runtime.go:428-429`）并广播给所有通道（`miotsource.go:147`、`misssource.go:230`）。`hd/sd` 只在 `runtime.go:479-488` 做降级。
3. **MISS 是唯一的例外**：一个通道一条客户端连接（`misssource.go:143-149`），因此“多人看同一台米家摄像头”时上游连接数随通道数增长，与 RTSP 的共享模型不同。

## 2. 会话状态模型（现状）

系统里没有“会话对象”，也没有“已连接但无媒体”这个状态。

- 只有 `r.camStatus map[string]int`（`runtime.go:555-565`），其中 `4` 表示在线（`alerts.go:127`）。
- MISS/miotlib 在**会话建立时**就报 4（`misssource.go:247`、`miotsource.go:152-154`）；只有 RTSP 会等到第一个访问单元（`rtspsource.go:155-160`）。
- 真正的“帧还在不在来”只存在于 `hub.Stats()`（`hub.go:252`），而 `handlers_metrics.go:45` 暴露的是那个整数。

Round 04 之前，这就是运维看到的全部：一个“在线”的摄像头可以十分钟没有一帧，页面和指标都不会变。本轮补的 `GET /api/cameras/health` 直接给出 `last_frame_ms / last_key_ms / first_frame_ms / stalled`（见 §6），但**上游会话状态机本身没有重做**，仍以“重新拨号”作为唯一恢复手段。

## 3. 重连

三层各自重连，互不知情：

| 层 | 位置 | 退避 | 抖动 |
|---|---|---|---|
| hub（RTSP 等） | `hub.go:369-406` | 表 `{200ms…30s}`，之后 `minInt(extra+1,8)` 倍增，封顶 2 分钟（`hub.go:64-77`） | 无 |
| MISS 内层 | `misssource.go:178-203` | 1 s 起倍增，封顶 30 s | 无 |
| miotlib/tutk | `tutk/conn.go:167-190` | 不在本项目代码内 | — |

断流判据是 `StallAfter`（默认 10 s 无帧即强制重连），本轮在 `hub.Stats` 里把它显式化成 `Stalled` 字段，避免“看起来在线其实没帧”。

## 4. 流共享与背压

- GOP 环每镜头 16 MiB（`hub.go:83-84`），订阅者队列 256 帧（`hub.go:80-81`）。
- 慢订阅者**不阻塞**发布者：队列满时丢弃，并跳到下一个关键帧（`hub.go:597-624`）。
- 订阅者分两类（v0.36.3）：`KindRecord`（录像、AI 解码，默认）与 `KindViewer`（HLS、RTSP 转发、WHEP、浏览器直播）。只有 `KindRecord` 参与关键帧看门狗——观看者落后不会重启上游会话，否则一个看画面的手机就能把整台摄像头的录像打断（v0.36.2 的看门狗就是这种"谁落后都重连"的形态）。
- **录像与 AI 仍走同一条订阅者路径**（`runtime.go:609`），录像不是特权消费者；好处是实现简单，代价是队列策略同时决定录像完整性。这是"录像优先"工作的入口。
- 断流计时按会话代次：上一代最后一帧 → 本代会话建立（`down_ms`）→ 本代第一帧（`first_frame_ms`）→ 本代第一个**可解码关键帧**（`first_key_ms`，v0.36.4 起）。本地合成 RTSP 流实测 20 次：`down_ms` 566–620 ms，`first_frame_ms` 5.7 s，合计约 6.3 秒。不要再用"录像字节数停止增长"猜断流——字节只在分段闭合时变化，旧口径把 6.3 秒报成 0.02 秒。
- 观看者的本地恢复（v0.36.4）：掉队超过 `ViewerReseedAfter`（默认 2 秒）后，Hub 把缓存 GOP 重放进该订阅者队列（`reseedStalledViewers`），等价于播放器重连后拿到的东西，**不碰上游会话**；缓存 GOP 装不进队列则断开该订阅者，让播放器重连并从同一份缓存播种。生产日志里对应 `viewer recovered from the cached GOP reseeded=… dropped=…`。
- 实时转码的起播点（v0.36.4）：HEVC 开 GOP 的关键帧是 CRA，从 CRA 接入时 RASL 前导图像引用接入点之前的帧，解码器必然报 `Could not find ref with POC`。`live.go` 在起播与掉帧重对齐后丢弃 NAL 8/9，**包括缓冲区里已攒着的那批帧**——只改循环不改缓冲区，实验里仍会剩 4 次错误。
- **倒带只对播放器有效，对 ffmpeg 无效（v0.36.6 修正）**：`reseedStalledViewers` 把缓存 GOP 重放进订阅者队列，对"播放器重连"是等价的；但实时预览 / HLS / WHEP / RTSP 转发这四个路径的消费者是一个**已经在解码**的 ffmpeg 进程，重放会让它看到时间戳与 POC 都倒退的帧，实验室实测出现 `Duplicate POC in a sequence`。因此新增 `Subscriber.noReseed`（`SubscribeViewerNoReseed`），这四条路径掉队后改为"等下一个关键帧"，由播放器自己重连；`KindRecord`（录像、AI 解码）与普通 viewer 的语义不变。代价是长 GOP 摄像头（10 秒）上观看者最多多等一个 GOP，换来的是不再有重复 POC 与错图。
- **RASL 过滤按"任意随机接入点"武装（v0.36.6）**：`raslFilter` 不再只在会话第一帧判断，而是每遇到开 GOP 的随机接入点（CRA/BLA）就重新武装，丢弃 RASL/RADL 直到出现只引用本 GOP 的帧。实验用 10 秒开 GOP、连续 3 个会话验证：POC 告警 0、重复 POC 0；首次会话仍偶发 4 条，登记 KJ-R08-001（未定论）。
- **断流计时的口径（v0.36.6）**：`down_ms` 只覆盖"上一代最后一帧 → 本代第一帧"，一次事故跨多个失败代次时会严重偏小——生产实测 6 次重连后 `down_ms=71184`，而实际录像缺口是 221.6 s / 232.1 s。新增 `outage_ms`：起点是最后一帧真实媒体，且**不被后续失败会话覆盖**，直到某代真正收到第一帧才结算。三者关系固定为：媒体中断 ≤ 关键帧中断 ≤ 录像中断，报告里不得互相替代。
- **"此刻是否在录"的唯一可信字段（v0.36.6）**：`last_write_ms`（Recorder 每次成功写帧后更新，指标 `kanjia_recorder_last_write_age_seconds`）。索引里的"最后一段结束时间"天然滞后一个分段（300 s），拿它判断实时状态必然误报——生产上就出现过"告警说 23 分 57 秒没录像，其实 12 分钟前已在写"。
- **"等下一个关键帧"必须有期限（v0.36.7）**：`noReseed` 观看者掉队后既不重播也不关闭，而米家摄像头一个会话通常只发一次 IDR，于是它可能永远等下去——服务端保持一个零字节的响应，浏览器靠自己的看门狗（`player.js`：有字节时 12 秒、无字节时 45 秒）重连所以看起来正常，ffmpeg / RTSP 转发 / 第三方播放器就是真黑屏。新增 `Options.ViewerKeyframeWait`（默认 15 秒，负数关闭）：到期以 `ErrViewerStarved` 关闭该订阅者，客户端拿到 EOF 后重连并从同一份缓存 GOP 播种；会话结束原因多一个 `starved`，指标 `kanjia_hub_viewers_expired`。只作用于 `KindViewer`，录制消费者不受影响。
- **视频帧才是录像的证据（v0.36.7）**：`last_video_ms` 只在非音频帧写入后更新。摄像头丢画面但音频仍在时，`last_write_ms` 会持续前进，用它判断"正在录"会把事故吞掉。连续录像镜头 45 秒没有视频帧即告警（`alertVideoGrace`），motion 镜头不受这条实时约束；设计上限约 105 秒（45 秒门限 + 1 分钟评估周期），是算术上限不是实测值。
- **开 GOP 起播的前导图像不一定是 RASL（v0.36.7 实测）**：实验室 10 秒开 GOP 的合成流，CRA 之后的前导图像是 **TRAIL_N（HEVC NAL type 0）**，按 NAL 类型过滤看不到它们，20/20 次会话每次固定 4 条 `Could not find ref with POC`。正确做法是解析 SPS 的 `log2_max_pic_order_cnt_lsb_minus4` 与 slice header 的 POC，丢弃 POC 小于 CRA 的图像（**该修法在 v0.36.8 被证伪，见下**）。同时修掉一个真 bug：起播缓冲区里"关键帧之前"的帧会解除过滤器武装（`joinFrames`）。
- **那 4 条错误的真正来源（v0.36.8 实测，取代上一段的"解析 SPS POC"修法）**：①`-fflags nobuffer` 关掉探测缓冲，从文件读 20 帧实测 **0 字节**输出，且该 flag 单独就产生 4 条；②丢弃接入点之前的前导帧（RASL 过滤器）同样断掉一条 4 帧的引用链，错误数不变还多丢能用的画面。现在的实现：ffmpeg 不带 `nobuffer`，不过滤任何前导帧，只在 `keepFrame` 里丢空帧，起播点打 `live: session starts at a keyframe`（`bytes/nals/open_gop/pre_join_frames`）。首字节 2.5–3.3 秒 → 1.7–2.0 秒。诚实边界：H.264 与 IDR 起播 0 条，**无 IDR 的开 GOP 流每个会话仍 4 条**（画面可用）。
- **共享编码（v0.36.8，默认关闭）**：`internal/livetx` 一个编码器带多个观看者。共享键 = 镜头 + 源编码 + 目标高度 + 码率 + 帧率 + 低带宽档 + 音频参数，任一不同不共享；迟到者拿初始化段（ftyp+moov）+ 最近一个完整分片（moof+mdat），不必等下一个关键帧；每个观看者有界队列（默认 64），满了丢到最新分片，**不阻塞生产者**；最后一个观看者离开 5 秒后回收编码器；生产者异常退出让所有客户端拿到 `ErrProducerClosed`。开关 `stream.shared_transcode` / `KANJIA_LIVE_SHARED_TRANSCODE`，生产未启用。配对实测：2 观看者 −31%、3 观看者 −52%；单观看者那一跑是冷启动，未做冷热分离，不下结论。
- **MISS 的"稳定"判据（v0.36.8）**：30 个视频帧且存活 ≥2 秒，音频帧不算；`incident_attempt` 与退避阶段分开计数，复位不清事故累计；`miss: connected` 记 `dial_ms`，断开记 `attempt/lived_ms/frames/retry_in/incident_attempt/video_frames/audio_frames`。
- **"等下一个关键帧"还需要一个写侧下界（v0.36.9）**：`ViewerKeyframeWait` 只作用于 hub 队列，而 `live.go` 自己的 `videoSink`（深度 24，低带宽 90）会把背压吃掉并跳到下一个关键帧，hub 因此看不到丢弃、`behindSince` 永不置位——上一条的 15 秒界对 ffmpeg 消费者从未生效。新增 `liveStallBound = 15s`：超过 15 秒没有成功写入就以 `reason=starved` 结束，关键帧写入带 `context.WithTimeout`，两条分支都先 `cancel()`（否则延迟的 `cmd.Wait()` 会等一个不读数据的 ffmpeg，响应继续挂着）。实测：冻结观看者进程后 **16.13 秒**响应结束，修复前 40 秒仍在。共享路径的 `io.Copy` 同样无界，改为 `copyBoundedWithin`（32 KB 分块 + 15 秒界，`errWriteStalled`），另加 `deadlineWriter` 每次写设截止。
- **共享编码器会说实话（v0.36.9）**：`livetx.Spawn` 返回 `(io.ReadCloser, bool, error)`，第二个值是"这个编码器真的带音频"，`Client.Audio(ctx)` 在首字节之前把答案交给 `liveShared`，因此 `X-Live-Audio` 不再靠猜。有音频时 `-map 0:v:0 -map 1:a:0 -c:a aac -b:a 64k -ar 48000 -ac 1`，音频从 `pipe:3`（ogg）喂入；无音频 `-an` 并如实告知。冷/热分离后：3 观看者共享一个编码器 −64.1%（59.26% vs 164.98%），2 观看者 +5.7%，单观看者 **+21.1%**，故开关默认仍关闭。
- **DTS 警告是探针造成的（v0.36.9，取代上一条 KJ-R10-003 的猜测）**：12 段生产录像 `dts_dup/dts_back/pts_lt_dts` 全为 0、60 帧精确解码，`r_frame_rate=20/1` 而实际按到达时间戳约 14.88 fps。`-f null` 按 `r_frame_rate` 选输出时间基，把 14.88 fps 塞进 20 fps 重缩放，DTS 相撞；同一文件 `-c copy -video_track_timescale 90000` 导出 **0 警告**。检测方法从此固定为 `-c copy` 或 `framemd5`，不要再用 `-f null` 判断录像质量。
- **数 ffmpeg 不要用 `docker top`，也不要用会匹配到自己的探针（v0.36.9 纠正）**：镜像内没有 `ps`，只能读 `/proc/<pid>/cmdline`；但扫描脚本自己的命令行里就含 `ffmpeg` 字样，会被算成一个进程——Round 10 的"10 个 ffmpeg、7 个 x264"就是这么来的。正确做法：只统计第一 argv 恰为 `ffmpeg` 的进程，并排除扫描器自身；无观看者时基线是 3 个动作解码器。
- **没有声音的源不该声明音轨（v0.36.11）**：`Recorder` 原来只有一个全局 `Options.Audio`，于是 RTSP 镜头（取流命令带 `-an`，`rtspsource.go:91`）的分段里也写着一条 opus 轨：实测 0 个包、声明时长 107 秒。现在 `Options.AudioFor func(lens string) bool` 按镜头来源判定（`store.CameraSourceOfLens`），RTSP → 不声明音轨，米家 → 跟随全局开关；查询失败时保留全局开关并打 `recorder: audio capability unknown`。`writeAudio` 也改成拒绝写入没有音轨的分段，避免"初始化段说没有、后面硬塞包"。历史分段不重写。**这条只影响"声明"，不代表 RTSP 能取到声音**——真正的音频直通仍登记为 KJ-R12-002。


## 5. FFmpeg 进程清单

七个 spawn 点，全部 `exec.CommandContext`：

| 用途 | 位置 | 说明 |
|---|---|---|
| RTSP 拉流 | `rtspsource.go:115` | `-c:v copy` + 本轮新增的 `-bsf:v dump_extra=freq=keyframe` |
| 解码取帧 | `decode.go:278` | `-f rawvideo`，本轮改为按首包嗅探选择 `h264`/`hevc` 解复用器 |
| 实时页转码 | `live.go:165` | 仅在需要转码时 |
| HLS 切片 | `hls.go:184` | |
| WHEP | `whep.go:286` | |
| 转码工具 | `transcode.go:66` | |
| 移动侦测降采样 | `motion.go:561` | |
| ffprobe | `rtspsource.go:208`、`reconcile.go:294` | 建摄像头探测、录像对账 |

实验室 8 路 640x360 稳态下是 16 个 ffmpeg（每路 1 个拉流 + 1 个解码），与“每路会话共享”一致。分段切换瞬间会短暂多出若干进程（`segments` 增长时 `pids` 从 17 跳到 23），来自分段索引与探测路径，属于已知的进程churn，本轮未改。

生产实测（Round 07，v0.36.3，`docker top` 两次采样）：3 个运动检测解码常驻，实时转码**每个观看者 1 个**——6 个观看会话就是 6 个 `-c:v libx264 … -f mp4 -movflags +frag_keyframe+empty_moov` 进程，CPU 时间 0:12–5:55，etime 01:51–45:16。它们都是真实活跃会话（采样中第 7 个在 00:40 出现、随后消失），不是泄漏；代价是同一路画面被重复编码 N 次，CPU 随观看人数线性增长。合并编码属于架构改造（一个编码器 + N 个分发订阅者），登记为 KJ-R07-005，不在本轮实施。

## 6. 可观测性（本轮新增）

`GET /api/cameras/health`（`requireAuth`，只读）返回：

- 每摄像头：`online`（配置/会话层面）、`running`、`stalled`、`codec`、`subs`、`record_subs`、`viewers`、`viewers_stalled`、`viewers_expired`、`viewer_wait_ms`、`frames`、`resets`、`reconnects`、`drops`、`last_frame_ms`、`last_key_ms`、`keyframe_age_ms`、`first_frame_ms`、`down_ms`、`outage_ms`、`last_error`。
- 每镜头：`recording`、`open`、`bytes`、`segments`、`segment_errors`、`dropped`、`last_end_ms`、`last_write_ms`、`last_video_ms`、`waiting_key`、`mode`。
- 存储：`root`、`volume`（挂载身份）、`ok`、`why`。

指标保持低基数：没有 event id、镜头 id、错误原文进标签。`kanjia_recorder_segment_errors_total` 与 `segments.error` 列为同一事实的两个出口：一个是速率，一个是可查询的历史。

## 7. 时间戳与分段

- 帧的 PTS 一律取**到达时间**（`miotsource.go:199`、`misssource.go:301-339`、`rtspsource.go:165`）；设备时间只写入 `SrcTS` 供诊断。
- 录像自己维护 `dts` 累加器（`recorder.go:663-677`），重连导致时间不连续时以 `Close("gap")` 结束当前分段（`recorder.go:364-368`），不会把两段拼成一个坏文件。
- 分段文件用**最终文件名**直接创建（`recorder.go:527`），`Sync()` 后 `Close()`（`:749-754`），再写 `segments` 行。文件先于行存在，由 `reconcile.go:43-149` 的 90 秒冷却期覆盖这段窗口。
- 本轮补的两点：`Sync/Close` 失败不再被当成正常分段（`SegmentInfo.Error` + `segments.error` 列 + `segment_errors` 计数）；单个摄像头重连只重置**自己**的镜头（`Manager.ResetLens`），不再切断全站录像。

## 8. 本轮的三个确证缺陷（详见 ROUND-04-REPORT.md）

1. **KJ-R04-001**：RTSP 源用 `-c:v copy -f h264` 输出，SPS/PPS 留在 extradata，裸流复用器不写 extradata，录制器在关键帧里找不到参数集，**RTSP 摄像头一条录像都写不出来**。修复：`-bsf:v dump_extra=freq=keyframe`。
2. **KJ-R04-002**：解码器硬编码 `-f hevc`，H.264 流被 hevc 解复用器吞掉且不报错，**H.264 镜头永远 0 帧、0 移动事件**；异常被 `tailWriter` 吞掉，日志只有一句“ffmpeg exited, restarting”。修复：按首包嗅探选解复用器，并把 stderr 尾行带进错误。
3. **KJ-R04-003**：任一摄像头 `reset` 会调用 `Manager.Reset()`，关闭**所有**摄像头的当前分段，一次闪断让全站录像碎成多段。修复：`ResetLens(lens)`。

## 9. 尚未解决的部分

- 分段大小上限只在 v0.36.1 加过字节阈值（`max_segment_mb`，默认 1024），但"一直不产生 IDR"的流仍要等到阈值才切；真正的根因是上游不给关键帧。
- 保留策略删除与播放索引之间没有“已删但仍在播放列表里”的显式状态；v0.36.1 改成先删索引后删文件，缩小了窗口，但没有墓碑。
- 会话级“请求关键帧”没有实现（设备侧不可靠），录像侧拿不到关键帧时的唯一手段仍是重连上游。
- MISS 每通道一条连接，多客户端场景下上游连接数线性增长。
- 模型内容指纹只做隔离，不做重算；不重写特征库（见 ROUND-04-REPORT.md §7）。
- 观看者隔离只有单元测试证据：本地 1 KB/s 慢消费者实验没有把缓冲吃穿，`viewers_stalled` 始终为 0，未复现真实饥饿。
- 带载性能只测了本地合成流，真实米家设备与生产负载未测。
