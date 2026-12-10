# 媒体链路事实地图（kanjia · round-04）

本文只从源码推导，不引用 README 与 docs。所有结论都给出 `path:line`；凡代码里没有的东西一律写「未实现」，并说明代码实际做了什么。

行号基于审计当时的工作区状态（含未提交改动）。审计过程中 `internal/source/rtspsource/rtspsource.go` 被并发修改（新增 `-bsf:v dump_extra=freq=keyframe` 及其注释，文件从 245 行变为 263 行），本文所有 rtspsource 的引用都按**修改后**的版本给出（`exec.CommandContext` 在 `:115` 与 `:208`）。

阅读顺序：先看 §0 结论，再看 §1 拓扑，§2 是逐模块的八项记录，§3 回答 A–H，§4 是风险清单，§5 是证据索引。

---

## 0. 结论先行

1. **一路相机 = 一个上游会话**。`hub` 的包注释就是承诺：`keeps exactly one upstream session per camera and fans frames out to any number of consumers`（`internal/hub/hub.go:1-8`）。录像、直播、HLS、WebRTC、RTSP 重发布、AI，全部是同一个 `hub.source` 的不同订阅者。
2. **上游会话数与消费者数量无关**。`startCamera` 无条件 `r.hub.Subscribe(id)`（`internal/runtime/runtime.go:522`），所以只要相机是启用的，上游就在跑，哪怕没有任何人在看、没有任何镜头在录。
3. **主辅码流只在建相机时按通道号决定角色**（`roleFor`，`internal/httpapi/handlers_cameras.go:379-384`），真正拉流用的清晰度是「整个相机一个 quality」——取所有镜头 `Quality` 的最小值（`internal/runtime/runtime.go:418,428-429`）。**两个消费者无法为同一镜头要不同档位**，代码里没有这条路径。
4. **状态模型只有一个 `int`**（`r.camStatus`），`4` 被当作「在线」（`internal/runtime/alerts.go:127`）。**没有「TCP/SDK 连上但没帧」的独立状态**——MISS 与 miotlib 都在会话建立时立刻报 `4`（`misssource.go:246-248`、`miotsource.go:152-154`），只有 RTSP 是收到第一个 AU 才报 `4`（`rtspsource.go:155-160`）。
5. **重连是两层叠加**：hub 一层（指数表 + 无抖动 + 2 分钟上限，`hub.go:64-77,373-406`），MISS 源内部还有一层（每镜头 1s→30s，`misssource.go:178-203`）。同一相机不会有两个 hub 重连协程，但 MISS 的每个通道各有一个自己的重连协程。
6. **慢订阅者不阻塞、不断开，只丢帧**：非阻塞投递 + `behind` 标志 + 等到下一个关键帧再恢复（`hub.go:597-624`）。
7. **参与媒体的 ffmpeg 子进程共 7 处**（RTSP 拉流、运动检测解码、直播 MP4、HLS、WHEP、回放转码、事件切片），另有 3 处辅助（编码器探测、导出、抓帧）。逐条见 §3.F。
8. **PTS 全部是「到达时刻」**（`media.Frame.PTS` 注释即 `microseconds of arrival`，`internal/media/frame.go:56-73`）；录像不使用它做时间轴，自己按 90000 时基累加 DTS（`recorder.go:663-677`）。重连后时间基不连续，新段从 0 重新开始。
9. **录像段直接写最终文件名，没有临时文件、没有 rename**（`recorder.go:508-527`）；顺序是 `Sync` → `Close` → `OnSegment` → `InsertSegment`（`recorder.go:749-754`、`561-571`、`runtime.go:646`）。崩溃窗口 = 文件有内容、库里没有行，靠 `ReconcileRecordings` 在 90 秒后收养（`reconcile.go:94,104-112`）。
10. **三处值得立刻处理**：`recorder.Manager.Reset()` 会关掉**所有**相机的段（`recorder.go:265-275`），而 `Recorder` 明确声明非并发安全（`recorder.go:323-324`）；`decode` 的输入格式硬编码 `-f hevc`（`decode.go:263-269`），H.264 相机走这条路必然解不出帧；hub 的上游 ctx 是 `context.Background()` 派生（`hub.go:298-300`），不随 `Runtime.ctx` 取消。

---

## 1. 拓扑（一路相机的实际调用链）

```
store.Camera ──► Runtime.startCamera            runtime.go:404
                   │  hub.Register(id, Opener)   runtime.go:520
                   │  hub.Subscribe(id)          runtime.go:522   ← 无条件
                   ▼
              hub.source.run  (1 goroutine/camera)              hub.go:325
                   │  open() → newSource()                       runtime.go:460-517
                   ├── rtspsource.Source   (ffmpeg 子进程)        rtspsource.go:98
                   ├── misssource.Source   (每通道 1 个 client)   misssource.go:137
                   ├── engineFallback{miss, miotlib}             engine.go:67
                   └── miotsource.Source   (miotlib.Camera)      miotsource.go:104
                   ▼  pump → dispatch                            hub.go:411,470
              ┌────┴───────────────┬──────────────┬───────────────┐
        cameraRun.sub        LiveMP4 sub      HLS sub         WHEP/RTSP sub
        runtime.go:522       live.go:43       hls.go:132      webrtc.go:68 / rtsp.go:26
              │
        Runtime.consume (1 goroutine/camera)                    runtime.go:582
              ├─ recorder.Manager.Write(f)                      runtime.go:609
              └─ lensMotion.ext.Write(f.Data, f.Keyframe)       runtime.go:615
                        │
                  decode.Extractor (每镜头 1 个 ffmpeg)          motion.go:231
                        └─ motionLoop → lensAI.offer             motion.go:424
```

---

## 2. 模块记录（八项）

### 2.1 `internal/source/miotsource`（闭源库路径）

1. **入口/持有**：`New(cfg)`（`miotsource.go:76-79`），`Run(ctx, emit)`（`:104`）。由 `Runtime.miotSource`（`engine.go:18-30`）构造，只被 hub 的 `Opener` 闭包持有（`runtime.go:516,520`）。
2. **生命周期**：一次 `Run` 对应一个 `miotlib.Camera`，随 hub 的一次重连而生、随 `up.Close()` 而灭（`hub.go:349-366`）。`Close()`（`:92-100`）只 `close(s.stop)`，真正的 `cam.Stop(); cam.Close()` 在 `Run` 的 defer（`:127-133`）。
3. **ctx**：hub 在 `pump` 里派生的 `sctx`（`hub.go:411-416`），取消来源是 hub 的 `cancel` 或 stall 看门狗。
4. **goroutine**：自身 0 个。帧回调 `onFrame` 由库线程**同步**调用（`miotlib.go:587-616`），所以 `onFrame` 必须非阻塞——它确实是非阻塞投递（`:212-216`）。
5. **缓冲**：`ch chan media.Frame`，容量 `Queue`，默认 **512**（`:45-55,76-79`）；满了直接丢并 `drops++`（`:212-216`）。
6. **锁**：`mu sync.Mutex`，只保护 `closed`（`:58-73,92-100`）。没有其它共享可变状态。
7. **子进程**：无（`dlopen` 的是 .so，不是进程）。
8. **退出/异常**：空 IP → `fmt.Errorf("%w: %w", hub.ErrTerminal, ErrNoLocalIP)`（`:110-112`）；其它错误来自库的 status 回调。`ErrTerminal` 让 hub 把等待抬到 `BackoffCap`（`hub.go:383-390`）。

### 2.2 `internal/source/misssource`（云端 MISS 路径）

1. **入口/持有**：`New`（`:103-106`），`Run`（`:137`）。由 `runtime.go:493-506` 构造。
2. **生命周期**：一次 `Run` 内 **每通道一个 `runLens` 协程**，各自持有自己的 `miss.Client`（`:142-149,215-276`）。`Close()` 只 `close(stop)`（`:118-121`）。
3. **ctx**：同 2.1，hub 的 `sctx`；另加 `s.stop` 作为第二条取消通道（`:151-161`）。
4. **goroutine**：`1 + Channels`（`Run` 本体 + 每通道 1 个 `runLens`），另有 `lensOnce` 内每连接 1 个守护协程（`:260-267`）。
5. **缓冲**：`ch chan media.Frame` 容量默认 **512**（`:63-86,103-106`），非阻塞丢（`:341-347`）。`cs2` 层另有队列，见 2.4。
6. **锁**：无自有 mutex；跨相机共享的是包级 `sharedMu sync.Mutex` + `shared map[string]*miss.Client`（`:420-460`），只用于 PTZ。
7. **子进程**：无。
8. **退出/异常**：`checkAddress` 在「无 IP + transport=lan」时返回 `ErrTerminal`；每通道断线由 `runLens` 自己重连（`:178-203`），**不会**把整个上游拆掉。

### 2.3 `internal/source/rtspsource`

1. **入口/持有**：`New`（`:62-67`），`Run`（`:98`），参数在 `ffmpegArgs`（`:81-95`）。由 `runtime.go:461-467` 构造，`Lens` 固定为 `lensIDs[0]`。
2. **生命周期**：一次 `Run` = 一个 ffmpeg 进程（`:115,135`），随 hub 重连重建。
3. **ctx**：hub 的 `sctx`；`exec.CommandContext` 因此在取消时直接 SIGKILL（`:115`）。
4. **goroutine**：0 个自建；读循环在 `Run` 内同步（`:148-182`）。
5. **缓冲**：读缓冲 `64<<10`（`:142`）；无 channel 队列——`emit` 是同步调用，直接进 `hub.dispatch`。
6. **锁**：`mu sync.Mutex` 保护 `cmd` 指针与 `closed`（`:53-60,122-133,186-195`）。
7. **子进程**：ffmpeg 1 个（`:115`）；首次连接时 ffprobe 1 个（`:208`）。
8. **退出/异常**：读错误 → `cmd.Wait()` → 取 stderr 最后一行返回（`:172-181`）；`Close()` 直接 `cmd.Process.Kill()`（`:186-195`）。

### 2.4 `internal/miotlib` + `internal/xiaomi`（miss / cs2 / tutk）+ `internal/onvif`

1. **入口/持有**：
   - `miotlib.Open`（`miotlib.go:221-278`）进程级单例，`Runtime.lib` 持有（`runtime.go:191-211`）。
   - `miotlib.NewCamera`（`:342-393`）分配**全局回调槽位**：`const maxSlots = 16`（`:210`）、`globalSlots [16]*instance`（`:214`）；槽位耗尽 → `errors.New("miotlib: no free callback slot")`（`:386-390`）。
   - `miss.NewClient`（`miss/client.go:44-87`）→ `cs2.DialOptions`（`cs2/conn.go:24-87`）或 `tutk.Dial`（`tutk/conn.go:15-58`）。
   - `onvif.Discover` / `StreamURI`（`onvif.go:50-100,191-245`）**不参与媒体链路**：没有会话、没有 goroutine、没有子进程，只在添加设备时拿 RTSP URL。
2. **生命周期**：`miotlib.Camera` 活一次 `Run`（2.1）；`cs2.Conn` 活一次 `lensOnce`（`misssource.go:215-276`）；`onvif` 活一次 HTTP 调用。
3. **ctx**：`miotlib` **没有 ctx**（未实现），重连完全由闭源库内部完成，Go 侧只收 status 回调；`cs2`/`tutk` 也没有 ctx，靠 `Close()` 关 socket（`cs2/conn.go:386-396`）。
4. **goroutine**：
   - `cs2`：`go c.worker()`（`:82`）+ p2p/relay 模式下的 `go c.wanKeepalive()`（`:83-85`）+ 每次 `WriteUntil` 1 个重传协程（`:631`）。
   - `tutk`：`go c.worker()`（`tutk/conn.go:55`）。
   - `miotlib`：0 个 Go 协程（回调跑在库的线程上）。
5. **缓冲**（这是整条链路最深的队列）：
   - `rdt := newDataChannel(512, 2048)`（`cs2/conn.go:67`）
   - `media := newDataChannel(250, 100)`（`:68`）
   - `audio := newDataChannel(250, -1)`，且 `audio.popBuf = media.popBuf`（`:69-70`）——**设备音频与视频共用同一个 100 深度队列**
   - 控制通道 `newDataChannel(0,10)`（`:76`）；`ackCh` 容量 1（`:79`）
   - `dataChannel.Push` 满即丢（`:724-755`）
6. **锁**：`Conn.cmdMu`、`Conn.writeMu`（`:91-110`）；`dataChannel` 自身用 `sync.Mutex`；`miss.Client.rdtMu` 只用于 SD 时间线串行化（`miss/client.go:342-343`）。
7. **子进程**：无。
8. **退出/异常**：`worker` 收到 `msgClose` → `c.err = fmt.Errorf("cs2: closed by peer (%s)")`（`:339-344`）；`Close()` 先发 `msgClose` 再关 socket，否则 UDP 下相机要等约 20s 才释放流槽位（`:386-396`）。

### 2.5 `internal/hub`

1. **入口/持有**：`hub.New(hub.Options{Logger})`（`runtime.go:213`），`Runtime.hub` 持有（`runtime.go:35-160`）。`Register`（`:152`）/`Subscribe`（`:196`）。
2. **生命周期**：`source` 与相机同寿（`Register` 到 `Unregister`，`:171-179`）；`source.run` 的生命周期由「有没有订阅者」决定——`active := len(s.subs) > 0`，为假就 return（`:342-346`）；最后一个订阅者 `Close()` 时 `cancel()`（`:572-588`）。
3. **ctx**：**`context.WithCancel(context.Background())`**（`:298-300`）——不从 `Runtime.ctx` 继承。因此 hub 上游只能被 `shutdown()`/最后一个订阅者取消，`Runtime.stop()` 靠 `hub.Close()`（`:282-294`）间接停它。
4. **goroutine**：每相机 1 个 `run`（`:303`）+ 每次连接 1 个 `pump` 内的 `up.Run` 协程（`:416`）。
5. **缓冲**：每订阅者 `make(chan Event, QueueSize)`，默认 **256**（`:80-82,206`）；GOP 回放缓存按字节封顶 `GOPMaxBytes = 16<<20`（`:83-85,504-507`）。
6. **锁**：`Hub.mu`（保护 `sources`，`:105-110`）、`source.mu`（保护 `subs/gops/gen/cancel/lastErr`，`:130-148`）、`Subscriber.mu` + `sync.Once`（`:537-549`）。
7. **子进程**：无（子进程在下游/上游实现里）。
8. **退出/异常**：`shutdown(err)` 清空 `subs`/`gops` 并 `closeWith(err)` 通知每个订阅者（`:306-323`）；`pump` 的 stall 看门狗：10 秒没帧 → `errors.New("hub: upstream stalled")`，3 倍窗口内一帧没有 → `errors.New("hub: upstream produced no frames")`（`:411-456`）。

### 2.6 `internal/recorder`

1. **入口/持有**：`recorder.NewManager`（`recorder.go:157-165`），`Runtime.rec` 持有（`runtime.go:233-245`）；`Manager.Write`（`:243`）→ `Recorder.Write`（`:360`）。
2. **生命周期**：`Recorder` 按镜头懒建、常驻（`recs map[string]*Recorder`，`:145-153,249-255`），`SetLens(lens,false)` 会关掉并删除（`:221-233`）；段（`segment`）由关键帧开启、由 rotate/gap/idle/reset/shutdown 关闭（`:360-436`）。
3. **ctx**：**没有 ctx**。写盘用的是 `consume` 协程的栈（`runtime.go:609`），唯一带 ctx 的是落库那 5 秒（`runtime.go:632`）。
4. **goroutine**：0 个自建。`OnSegment` 在调用者协程上同步执行（`:561-571`）。
5. **缓冲**：motion 模式的 pre-roll `hold []media.Frame`，上限 `Preroll 6s` / `PrerollMax 16<<20`（`:130-135,474-490`），且代码注释承认「关键帧永不丢，所以实际可能超过 Preroll」（`:470-473`）。无其它队列。
6. **锁**：`Manager.mu` 只保护 map（`:145-153`）；`Recorder` **没有任何锁**，注释明说 `It is not safe for concurrent use by multiple producers`（`:323-324`）。
7. **子进程**：无。
8. **退出/异常**：`Manager.Close()`（`:278-290`）与 `Manager.Reset()`（`:265-275`）先快照再逐个 `Close`；写失败只在 `Manager.Write` 里记一行日志（`:258-260`），关段时 `Sync`/`Close` 的失败只拼进 `info.Reason`（`:749-754`）——**没有任何一条路径把录像故障升级成告警**。

### 2.7 `internal/decode`

1. **入口/持有**：`decode.New`（`decode.go:155-163`），由 `lensMotion.ext` 持有（`motion.go:24-46,210-238`）。
2. **生命周期**：与 `lensMotion` 同寿；`startMotion` 建、`stopMotion` 关（`motion.go:305-313`）；内部 ffmpeg 死了会自己重启（`decode.go:233-256`）。
3. **ctx**：`m.ext.Start(r.ctx)`（`motion.go:231`）——继承 **Runtime ctx**，不是 hub 的。相机重连不会重启解码器。
4. **goroutine**：2 个（`loop` + `run` 内的 stdin 写协程，`decode.go:173,293`）。
5. **缓冲**：`in chan []byte` 容量 **16**（`:159`）、`out chan Frame` 容量 **2**（`:160`）。`Write` 满了就丢并进入「等关键帧」（`:180-213`）；`out` 满了**静默丢**（`:330-334`）。
6. **锁**：`Extractor.mu` 保护 `closed`/`skipping`（`:64-81`）。
7. **子进程**：ffmpeg 1 个（`:278`），参数见 §3.F。
8. **退出/异常**：`Close()` cancel + 最多等 5 秒（`:216-231`）；重启退避 500ms 起、翻倍、8s 封顶（`:233-256`）；stderr 收进 `tailWriter`（`:287,343-362`），**但 `Tail()` 在本文件里从未被调用**——解码器反复失败时日志里只有 `"decode: ffmpeg exited, restarting"`，没有原因。

### 2.8 `internal/motion` + `internal/runtime/ai.go`

1. **入口/持有**：`motion.New`（`motion/motion.go`）由 `startMotion` 建（`motion.go:210-238`），`lensMotion.det` 持有；`startAI`（`ai.go:356-372`）建 `lensAI`，`lensMotion.ai` 与 `cameraRun.ais` 同时持有（`runtime.go:533-537`）。
2. **生命周期**：与 `lensMotion` 同寿（`startMotion`/`stopMotion`，`motion.go:210-313`）；`SetLensDetection` 可在不动相机会话的前提下重建整条检测流水线（`motion.go:247-303`）。
3. **ctx**：`motionLoop` 用 `m.ext.Frames()` 的关闭信号（`motion.go:424`）；`aiLoop` 用 `r.ctx`（`ai.go:407-486`）。
4. **goroutine**：每镜头 2 个（`motionLoop`，`motion.go:232-237`；`aiLoop`，`ai.go:365-371`）；事件切片另起 `go r.cutClip`（`motion.go:496`、`ai.go:656,719`）。
5. **缓冲**：`lensAI.latest atomic.Pointer[aiFrame]` + `wake chan struct{}` 容量 **1**（`ai.go:132-184,360`）——**AI 是「最新帧覆盖」模型，没有队列**，检测慢只会丢帧不会堆积。`motion.Detector` 用固定 `Grid [256]uint8`（`motion/motion.go:31-41`）。
6. **锁**：`lensAI.ruleMu sync.RWMutex`（`ai.go:132-184`）；`motion.Detector` **非并发安全**（`motion/motion.go:94`），只有 `maskv atomic.Uint64` 供 AI 门读取（`:95-110`）。
7. **子进程**：无（解码在 2.7）。
8. **退出/异常**：`stopMotion` 先 `m.ai.stop()`（CAS + `close(a.wake)`，`ai.go:400-405`）再 `m.ext.Close()`（`motion.go:305-313`）。`aiLoop` 每轮先查 `a.closed`（`ai.go:407-486`）。

### 2.9 `internal/runtime/live.go` / `hls.go` / `whep` / `webrtc.go` / `rtsp.go`

1. **入口/持有**：
   - `LiveMP4(ctx, lens, w, opt)`（`live.go:38`）——每次 HTTP 请求一次，无长期持有。
   - `HLSFile` → `ensureHLS`（`hls.go:62-89,106-303`）——会话存在 `r.hls map[string]*hlsSession`（`hls.go:20-26`）。
   - `WebRTCAnswer` → `whep.Sessions`（`webrtc.go:14-40`、`whep/whep.go:44-49`）。
   - `rtspserver` 的 `OpenLens`（`rtsp.go:18-92`）——每个 RTSP 客户端一次。
2. **生命周期**：
   - 直播：请求 ctx 一断就结束（`handlers_live.go:67` 传的是 `r.Context()`）。
   - HLS：**不随请求结束**，由 `hlsSweeper` 在空闲 `HLS.IdleSec`（默认 30s）后 `s.cancel()`（`hls.go:388-414`）。
   - WHEP：`context.WithCancel(context.WithoutCancel(ctx))`（`whep.go:135`），活到 PeerConnection 失败/关闭或上游结束（`whep.go:148-154,194-199`）。
3. **ctx**：直播=请求 ctx；HLS=`context.WithCancel(r.ctx)`（`hls.go:136`）；WHEP=脱钩的会话 ctx；RTSP 重发布=请求 ctx。
4. **goroutine**：直播 2 个（`live.go:219` 拷贝、`:344` sink 写）；HLS 1 个（`hls.go:223`）；WHEP 2 个（`whep.go:194,308`）；RTSP 1 个（`rtsp.go:61`）。
5. **缓冲**：
   - 直播 `videoSink.in` 深度 **24**（小图 **90**）（`live.go:330-386`）
   - HLS 无自有队列，直接写 ffmpeg stdin，>2s 才 warn `"hls: slow stdin"`（`hls.go:241-254`）
   - WHEP `out chan media.Frame` 容量 **256**（`webrtc.go:72`）
   - RTSP 重发布 `out` 容量 **64**（`rtsp.go:58`）
   - 音频 `audioFeed.ch` 容量 **128**（`audiofeed.go:40`）
6. **锁**：`Runtime.hlsMu`（`runtime.go:35-160`）、`whep.Sessions.mu`（`whep.go:44-49`）、`audioFeed.once`（`audiofeed.go:18-29`）。
7. **子进程**：各 1 个 ffmpeg（见 §3.F）。
8. **退出/异常**：上游 `Reset` 一律「结束这条流」——直播 `endReason = "reset"`（`live.go:269-276`）、HLS 直接 return（`hls.go:283-289`，注释说明这个 ffmpeg 无法切 codec）、WHEP `stop("upstream ended")`。

### 2.10 `internal/httpapi`（启停入口）

1. **入口**：`handleCreateCamera`（`handlers_cameras.go:272-377`）、`handleUpdateCamera`（`:386-482`）、`handlePatchLens`（`:529-611`）、`handleLiveMP4`（`handlers_live.go:14-70`）、`serveHLS`（`handlers_hls.go:121-154`）、`handleWebRTC`（`handlers_webrtc.go:14-63`）、`handlePTZ`（`handlers_ptz.go:29-46`）。
2. **持有**：httpapi 只持有 `Live` 接口（`handlers_cameras.go:36-142`），实现是 `*runtime.Runtime`。**handler 从不持有会话**，只把 ctx 和 `io.Writer` 传下去。
3. **生命周期**：创建/更新/开关镜头 → `s.reload(r.Context())`（`:361,480`）或 `RestartCamera`（`:457-478,597-602`）；单个 HTTP 请求的生命周期 = 请求 ctx。
4. **ctx**：全部用 `r.Context()`；HLS 例外——它只用来等 playlist，真正的会话用 Runtime ctx。
5. **goroutine**：0 个自建（全在下层）。
6. **缓冲**：无；`handleWebRTC` 限制 body 256<<10（`handlers_webrtc.go:25`）。
7. **子进程**：无。
8. **退出/异常**：`p.Detect` 只换 pipeline（`SetLensDetection`，`:587-596`），`p.Enabled || p.Quality` 才重启相机（`:597-602`）——即「开 AI 不重连相机」是有意设计。

---

## 3. A–H

### A. 一路相机（1 镜头）的上游会话数

**结论：三种场景都是 1 个上游会话**（MISS 路径下是 1 个 client；miotlib 路径下是 1 个 `Camera`；RTSP 下是 1 个 ffmpeg）。上游是共享的，不重复。

决定这件事的代码：

```go
// runtime.go:522
sub, err := r.hub.Subscribe(id)
```

这一行**没有任何条件**——不判断 `l.Record`、不判断有没有观众。`hub.Subscribe` 内部 `if !s.running { s.startLocked() }`（`hub.go:228-231`），于是上游起来了。之后：

| 场景 | 上游会话 | 额外的订阅者 | 额外的子进程 |
|---|---|---|---|
| (a) 只录像 | 1 | `cameraRun.sub`（`runtime.go:522`） | 0（除非开了检测：见下） |
| (b) 录像 + 直播 | 1（同一个） | +1 个 `LiveMP4` 订阅（`live.go:43`） | +1 ffmpeg（`live.go:165`） |
| (c) 录像 + 直播 + AI | 1（同一个） | 同上 | +1 个解码 ffmpeg（`decode.go:278`） |

- **AI 不产生新的上游**：AI 的输入来自 `consume` 把同一份帧写进 `m.ext.Write`（`runtime.go:614-616`），`decode.Extractor` 只吃内存帧。
- **唯一的「多会话」情形**是 `engineFallback`：MISS 会话**一帧都没出**时才关掉它、换 miotlib 再开一个（`engine.go:78-92`，判定条件是 `frames.Load() > 0`）。两者不会同时活着。
- **注意 (a) 的隐藏成本**：即使 `record=false` 且 `detect=false`，上游仍然在跑，帧仍然被 `consume` 取走然后丢掉（`recorder.go:245` 直接 return）。这是当前设计的必然结果，因为上游生命周期绑在「相机启用」而不是「有消费者」。

### B. 主辅码流在哪里决定，能否两个消费者要不同流

**结论：不能。码流档位是「整个相机一个值」，不是「每消费者一个值」，也不是「每镜头一个值」。**

三层证据：

1. **角色只在建相机时写死**：`roleFor(ch)`（`handlers_cameras.go:379-384`）——`ch <= 1` → `"main"`，否则 `"sub"`；存进 `store.Lens.Role`（`store/cameras.go:55-69`）。之后**没有任何代码读 `Role` 去选流**。
2. **清晰度取全相机最小值**：

```go
// runtime.go:418,428-429
quality := uint8(3)
...
if l.Quality > 0 && uint8(l.Quality) < quality {
    quality = uint8(l.Quality)
}
```

然后这个 `quality` 被塞给**每一个通道**：`qualities[i] = s.cfg.Quality`（`miotsource.go:147`）、`client.StartMedia(fmt.Sprint(ch), s.cfg.Quality, audio)`（`misssource.go:230`）。

3. **MISS 侧再降一档**：`missQuality := "hd"`，`quality <= 1` 或 `LowBandwidth` 或「无局域网地址」时变 `"sd"`（`runtime.go:479-488`）。`StartMedia` 把 `hd`/`sd` 映射成设备端的 `"3"`/`"1"`（`miss/client.go:165-219`）。

**同一个镜头的两个消费者无法拿到不同档**：`hub.Subscribe(id, lens)` 的 lens 参数只过滤**扇出**（`hub.go:196-231`），上游只有一个，码流在建立会话时就定了。直播的「低带宽通道」也只影响**转码参数**，不影响拉流档位（`live.go:94-105,311-315`）。

**顺带一个缺口**：RTSP 相机的 `Lens` 恒为 `lensIDs[0]`（`runtime.go:464`），所以多镜头的 RTSP 相机只有第 1 路能收到帧，其余镜头永远没有数据——未实现多通道 RTSP。

### C. 相机会话的状态模型

**没有会话对象。** 状态散在四个地方，彼此不联动：

| 状态 | 类型/取值 | 设置点 | 语义 |
|---|---|---|---|
| `r.camStatus[id]` | `int`，取值 0/1/2/3/4/5 | `runtime.go:555-565` | 最后一次源状态码；`0` = 会话结束 |
| `source.running` | `bool` | `hub.go:130-148,326-332` | 上游循环是否在跑 |
| `source.gen` | `uint64` | `hub.go:357-358` | 第几次建连 |
| `source.lastErr` | `error` | `hub.go:379-381` | 上一次失败原因 |
| `source.lastFrame` / `frames` | `atomic.Int64` | `hub.go:470-472` | 最后一次帧时刻 / 帧总数 |
| `source.drops` / `resets` / `reconns` | `atomic.Int64` | `hub.go:361,378,528-530` | 丢弃 / 重连 / 重建 |
| `cameraRun` 是否存在 | map 项 | `runtime.go:539-541` | 相机是否被 Runtime 管理 |
| `Recorder.seg` | `*segment`/nil | `recorder.go:330,412-427` | 当前段是否打开 |

状态码的来源常量：

- `miotlib`：`StatusDisconnected=1, StatusConnecting=2, StatusReconnecting=3, StatusConnected=4, StatusError=5`（`miotlib.go:142-148`）
- `misssource`：`Connecting=2, Connected=4, Failed=5`（`misssource.go:36-40`）
- `rtspsource`：只有 `0`（defer，`rtspsource.go:144-146`）和 `4`（首个 AU，`:155-160`）

**「连上但没帧」有没有独立状态？——未实现。** 关键证据：

```go
// miotsource.go:152-154
cam.Start(qualities, s.cfg.Audio)
if s.cfg.OnStatus != nil {
    s.cfg.OnStatus(cam.Status())
}
```

`cam.Status()` 在 `Start` 返回后立刻被上报，此时可能一帧都没有。`misssource` 同样在 `lensOnce` 里先 `OnStatus(StatusConnected)` 再进 `ReadPacket` 循环（`misssource.go:246-248,269-275`）。而告警判定是：

```go
// alerts.go:127
online := seen && st == 4
```

于是「SDK 说连上了但画面没来」在系统里**表现为在线**。唯一的补救是间接的：hub 的 stall 看门狗会把上游判死并重连（`hub.go:411-456`），`source.lastErr` 变成 `"hub: upstream stalled"`，但**它不写 `camStatus`**——`camStatus` 的写入点只有 `setCameraStatus`（`runtime.go:555-565`），而它只被三个源当作 `OnStatus` 回调调用。

真正能反映「没帧」的只有：`hub.Stats()` 的 `Frames`/`Resets`/`LastError`（`hub.go:252-279`，经 `runtime.go:673-686` → `live.go:414-415 HubStats` → `handlers_diag.go:40` 暴露）与 `AlertRecordGap`（`alerts.go:162-171`，判据是 `LastSegmentEnd` 而不是帧计数）。注意 `handlers_metrics.go:45` 暴露的是 `CameraStatuses()`，也就是那个会误报「在线」的 `int`。

### D. 重连

**hub 层**（每相机一个循环）：

```go
// hub.go:373-406
if s.frames.Load() > framesBefore { attempt = 0 }
attempt++
s.reconns.Add(1)
...
wait := s.hub.opt.backoffFor(attempt)
if errors.Is(err, ErrTerminal) { wait = s.hub.opt.BackoffCap; if wait < 30*time.Second { wait = 30 * time.Second } }
...
if !sleepCtx(ctx, wait) { return }
```

- **退避表**：`{200ms, 500ms, 1s, 2s, 4s, 8s, 16s, 30s}`（`hub.go:89-95`），表用完后**继续乘**：`wait *= time.Duration(minInt(extra+1, 8))`（`:64-77`），所以理论上能到 30s×8=4min，但被 `BackoffCap = 2*time.Minute` 夹住（`:96-98,72-73`）。
- **抖动：未实现**（没有 rand，没有 jitter）。多台相机同时掉线会同步重试。
- **上限**：`2*time.Minute`；`ErrTerminal` 额外抬到至少 30s（`:387-390`）。
- **复位条件**：只有「本次会话出过帧」才把 `attempt` 归零（`:373-376`）。注意 `reconns` 在**每次**循环都自增，包括第一次失败（`:378`），所以这个计数是「重连尝试次数」而不是「重连次数」。
- **stall 检测**：1 秒 ticker，`lastFrame` 距今超过 `StallAfter`（10s）就返回（`:411-456`）。

**源层**：

- `misssource.runLens`：`backoff := time.Second`，失败后 `time.After(backoff)`，`if backoff < 30*time.Second { backoff *= 2 }`（`misssource.go:178-203`）——无抖动、无上限（30s 封顶但无限重试）、每通道独立。
- `decode.loop`：500ms 起翻倍，8s 封顶（`decode.go:233-256`）。
- `rtspsource`：**未实现**自带重连，完全依赖 hub 重新 `open()`（`runtime.go:458-460` 的注释就是这么写的）。
- `miotlib`：**未实现**，闭源库内部处理。

**能否两个协程同时重连同一相机？**

- hub 层：不能。`running` 标志在 `startLocked` 里设置、在 `run` 的 defer 里清除（`hub.go:298-304,326-332`），`Subscribe` 只在 `!running` 时启动，`Register` 会替换 `open` 但不会启动第二个 `run`（`:152-168`）。
- 源层：MISS 的每个通道有自己的循环（`misssource.go:142-149`），所以**同一相机的不同镜头会同时重连**，但同一镜头不会。
- 一个窄窗口：`RestartCamera` 走 `stopCamera` → `hub.Unregister` → `shutdown` → `cancel()`（`hub.go:171-179,306-323`），而旧循环可能正阻塞在 `open()` 里（MISS 拨号可以几秒）。旧 ctx 取消后 `open()` 返回、循环退出，但**底层 socket 要等源自己发现**——这期间新循环可能已经建了第二个连接。代码里没有任何互斥来阻止这个重叠。

### E. hub 的 GOP、队列与慢订阅者

- **GOP 缓存不是环形缓冲**：每个 lens 一个 `gopState{frames []media.Frame; bytes int; codec; broken bool}`（`hub.go:118-128`），**按字节封顶** `GOPMaxBytes = 16<<20`（`:83-85`）；遇到关键帧清空（`:486-490`），codec 变化或超限就 `broken = true` 停止累积（`:491-497,504-507`）。**没有帧数上限**——一个 GOP 里塞满小帧也能把 16MB 用满。
- **每订阅者队列 256**（`hub.go:80-82,206`），单位是 `Event`（含 `Gen`/`Reset`）。
- **慢订阅者的处理**：

```go
// hub.go:597-624
select {
case s.ch <- ev:
    return true
default:
    s.drops.Add(1)
    if !ev.Reset && !ev.Frame.Audio && !ev.Frame.Keyframe {
        s.behind.Store(true)
    }
    return false
}
```

不阻塞、不断开、不返回错误。丢帧后打上 `behind`，之后**只放行关键帧**，放行时先 `drain()` 清空积压（`:628-636`），保证不会「半途接上」造成花屏。音频帧永远不设 `behind`，所以音频会被持续丢——录音里丢音频不会触发重同步。
- **录像是否和观众走同一条订阅路径？** 是同一个扇出，但**是不同的 `Subscriber`**：录像用的是 `cameraRun.sub`（`runtime.go:522`），观众各建各的（`live.go:43`、`hls.go:132`、`webrtc.go:68`、`rtsp.go:26`）。区别在于 `cameraRun.sub` 的消费协程还要**同步写盘**（`runtime.go:609`），所以磁盘慢会直接推迟同一相机送进解码器的帧（`:614-616` 在同一循环里）。观众卡住只影响自己那 256 个槽。

### F. ffmpeg 子进程清单

| # | 位置 | 用途 | stdout | stderr | 回收 |
|---|---|---|---|---|---|
| 1 | `rtspsource.go:115` | RTSP 拉流 | `StdoutPipe` 读循环，64KB 缓冲（`:118,142,149`） | `bytes.Buffer`（`:116-117`），仅在出错时取最后一行（`:174-176`） | `cmd.Wait()`（`:173`），只在读循环报错时调用 |
| 2 | `decode.go:278` | 运动检测解码 | `StdoutPipe`，`ReadFull` 读 RGB（`:312-335`） | `tailWriter` 4096 字节（`:287,343-362`），**从未被读取** | `cmd.Wait()`（`:336-338`） |
| 3 | `live.go:165` | 直播 MP4 | `StdoutPipe` → `io.Copy(w)`（`:219-223`） | `liveErrTail` 2048 字节（`:191,392-398`），出错时打日志 | defer `cmd.Wait()`（`:202-209`） |
| 4 | `hls.go:184` | HLS 切片 | 直接写文件（`-f hls ... index.m3u8`） | `bytes.Buffer`（`:204-205`），goroutine 结束时摘要日志 | goroutine 内 `cmd.Wait()`（`:223-298`） |
| 5 | `whep.go:286` | WebRTC | `StdoutPipe` 读 H.264（`:353-395`） | `bytes.Buffer` | defer `cmd.Wait()`（`:298-301`） |
| 6 | `transcode.go:66` | 回放转码 | `cmd.Stdout = w`（`:67`） | 边读边留 8192 尾巴（`:75-88`） | `cmd.Wait()`（`:89`） |
| 7 | `motion.go:561` | 事件切片 | `CombinedOutput()`（`:565`） | 同上 | `CombinedOutput` 内部 Wait |
| 8 | `encoder.go:71,81` | 探测 `-encoders` / VAAPI | `Output()` / `Run()` | `strings.Builder` | `Output()`/`Run()` |
| 9 | `export.go:119` | 导出合集 | `cmd.Stdout = w` | `strings.Builder` | `cmd.Run()`（`:123`） |
| 10 | `face_native.go:362` | 从段里抓一帧 | `StdoutPipe` + `LimitReader` | `bytes.Buffer` | `cmd.Wait()`（`:379`） |
| — | `rtspsource.go:208` / `reconcile.go:294` | ffprobe | `Output()` | — | `Output()` |

参数（逐字）：

```text
# 1 RTSP 拉流  rtspsource.go:86-94
-hide_banner -loglevel error -nostdin -rtsp_transport tcp|udp
-fflags nobuffer -flags low_delay -i URL -an -c:v copy
-bsf:v dump_extra=freq=keyframe -f h264|hevc pipe:1

# 2 解码  decode.go:263-276
-hide_banner -loglevel error -nostdin -fflags nobuffer -err_detect explode
[-hwaccel vaapi ...] -f hevc -i pipe:0
-vf fps=N,scale=W:H:force_original_aspect_ratio=decrease,pad=W:H:(ow-iw)/2:(oh-ih)/2
-pix_fmt rgb24 -f rawvideo pipe:1

# 3 直播  live.go:106-163
-hide_banner -loglevel error -nostdin -fflags nobuffer -flags low_delay
-use_wallclock_as_timestamps 1 -f hevc|h264 -i pipe:0 [-f ogg -i pipe:3]
[-c copy] | [-c:v libx264 -preset ultrafast -tune zerolatency -pix_fmt yuv420p -g 30 -profile:v high
           -vf scale=-2:'min(480,ih)' -b:v 450k -maxrate ... -bufsize ... -r 15]
[-map 0:v:0 -map 1:a:0 -c:a aac -b:a 64k -ar 48000 -ac 1] | [-an]
-f mp4 -movflags +frag_keyframe+empty_moov+default_base_moof pipe:1

# 4 HLS  hls.go:337-385
-hide_banner -loglevel error -nostdin -fflags nobuffer -flags low_delay -f hevc|h264 -i pipe:0
[-f ogg -i pipe:3]
[-c copy -tag:v avc1|hvc1] | [-vf scale=-2:H -c:v libx264 -preset veryfast -profile:v main
  -pix_fmt yuv420p -g 50 -keyint_min 50 -sc_threshold 0
  -force_key_frames expr:gte(t,n_forced*2) -b:v/-maxrate/-bufsize -tag:v avc1]
-f hls -hls_time S -hls_list_size N
-hls_flags delete_segments+independent_segments+omit_endlist
-hls_segment_type fmp4 -hls_fmp4_init_filename init.mp4
-hls_segment_filename DIR/seg%d.m4s DIR/index.m3u8

# 5 WHEP  whep.go:272-284
-hide_banner -loglevel error -nostdin -fflags nobuffer -flags low_delay -f hevc|h264 -i pipe:0
[-c copy] | [-an + TranscodeArgs(h264, main, -bf 0)]
-f h264 pipe:1

# 6 回放转码  transcode.go:46-64
-hide_banner -loglevel error -nostdin [-ss OFFSET] -i SEG
-c:a aac -b:a 64k -ar 48000 -ac 1 + h264Args(height,rate,fps)
-movflags frag_keyframe+empty_moov+default_base_moof -f mp4 pipe:1

# 7 事件切片  motion.go:561-567
-hide_banner -loglevel error -nostdin -ss OFFSET -t DUR -i SEG -c copy -movflags +faststart -y OUT
```

两个细节：

- **#2 硬编码 `-f hevc`**（`decode.go:263-269`）。H.264 相机（RTSP 常见、miotlib 也可能给 H.264）走到这里，ffmpeg 会把 H.264 字节流当 HEVC 解，`-err_detect explode` 让它直接退出，于是进入 500ms→8s 的重启循环，运动检测与 AI 永远没有帧。日志里只有 `"decode: ffmpeg exited, restarting"`。
- **#1 的 `cmd.Wait()` 只在读循环报错时调用**（`rtspsource.go:172-173`）。`Close()` 是 `cmd.Process.Kill()`（`:186-195`），杀掉后 `Read` 返回错误，所以正常路径也会 Wait；但如果 `StdoutPipe` 的读循环因为别的原因退出（例如 `emit` 阻塞在 hub 的 `dispatch` 里——它是同步的），进程就没人回收。`hub.dispatch` 不做 I/O，所以这条目前只是理论风险。
- **#1 的 `-bsf:v dump_extra=freq=keyframe` 是必需的**：RTSP 相机把 SPS/PPS 放在 SDP 的 extradata 里，裸 h264/hevc muxer 不写 extradata，没有这个 bsf 时每个 AU 都是 `HasParams=false`，`recorder.open` 会拒绝每个关键帧（`rtspsource.go:69-80` 的注释把这条失败模式写得很清楚）。

### G. 时间戳与关键帧

- **PTS 定义**：`Frame.PTS int64 // microseconds of arrival, UTC epoch`（`media/frame.go:56-73`）。`SrcTS` 字段注释是 `diagnostics only`——**没有任何代码用它做时间轴**。
- **赋值点**（三处，全是 `time.Now()`）：
  - `miotsource.go:199`：`PTS: time.Now().UnixMicro()`
  - `misssource.go:301-339`：`frameFromPacket` 里同样用 now（忽略 `hdr[16:]` 的 64 位设备时间戳）
  - `rtspsource.go:165`：`PTS: time.Now().UnixMicro()`
  
  设备时间戳确实被解析了（`miss/client.go:583-593`：`TimestampS = LE32(hdr[24:])`，YunluP50 用 `LE64(hdr[16:])/1000`），但**没有传给 `Frame`**。
- **改写点**：
  - 录像：**完全重写**。`segment.dts` 从 0 起，每帧 `s.dts += uint64(dur)`，`dur` 默认 6000（90000 时基的 15fps），若与上一帧的 PTS 差值落在 `900..90000` 之间则用该差值（`recorder.go:638-677`）。也就是说**录像的时间轴是「按到达间隔重建」的，不保留原始 PTS**。
  - 直播：`-use_wallclock_as_timestamps 1`（`live.go:106-163`）——ffmpeg 用墙钟重新打时间戳，输入的 PTS 被忽略。
  - HLS：**没有** `-use_wallclock_as_timestamps`，也没有 `-r`；裸流的时间基由 ffmpeg 自己按默认帧率生成，而 `-force_key_frames expr:gte(t,n_forced*2)` 依赖这个时间基（`hls.go:337-385`）。这是三个输出里唯一不校准时间基的。
  - WHEP：读 H.264 时用 `kmedia.NewAUSplitter` 重新切 AU，样本时长取**墙钟间隔**（5ms..2s，默认 200ms）（`whep.go:353-395`）。
- **关键帧检测**：`media.Classify(codec, data) (keyframe, params bool)`（`media/nal.go:124-148`）——按 NAL 类型判：H.265 的 `BLA/IDR/CRA`、H.264 的 `IDR`；参数集单独判定（VPS/SPS/PPS 或 SPS/PPS）。调用点在三个源（`miotsource.go:175-217`、`misssource.go:301-339`、`rtspsource.go:152`）。`media/nal.go:121-123` 的注释说明了为什么不用库给的 `frame_type`：「在真机上永远是 0」。
- **重连后的时间基**：hub `s.gen++` + 清空 GOP + `broadcastReset(gen)`（`hub.go:357-363`）。下游一律**切断而不是续接**：录像关段（`runtime.go:597-601` → `recorder.go:265-275`，下一段从 dts=0 起）、直播返回、HLS 结束 ffmpeg、WHEP stop。所以「重连后时间基」在系统里不存在连续性问题——因为每条流都被打断了；代价是**重连瞬间会丢一段**（直播观众要重新拉流，HLS 要等下一次 m3u8 请求）。

### H. 录像分段与崩溃一致性

**顺序（逐行）**：

1. **建文件**：`open(f)` 里 `path := filepath.Join(dir, base+".mp4")`，`os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)`（`recorder.go:518-527`）。**没有 `.tmp`、没有 rename**——写的就是最终名字。目录是 `<Root>/<cam>/<lensIdx>/<YYYYMMDD>/`，文件名是 `HHMMSS.mp4`，冲突时 `%s-%d.mp4`（`:508-525`）。
2. **写 init**：`s.file.Write(buildInit(...))`（`:532-542`），`offset = len(init)`。
3. **追加分片**：`mv.WriteMovieFragment(...)` → `s.file.Write(buf)` → `s.offset += len(buf)`（`:663-677`）。**每次 Write 都直接落内核，没有缓冲层**。
4. **切段**：只在关键帧上判断 `r.seg.elapsed(f.PTS) >= r.opt.Target.Microseconds()`（默认 10 分钟，`:121-123,421-427`）。**没有按大小切**——如果相机不出关键帧，这个文件会无限长（`Target` 只在关键帧处检查）。
5. **关闭**：`Close(reason)` → `seg.finish()`（`:561-572,721-756`）：
   ```go
   // recorder.go:743-754
   info.EndMS = s.lastPTS / 1000
   ...
   if err := s.file.Sync(); err != nil {
       info.Reason = reason + ":sync:" + err.Error()
   }
   if err := s.file.Close(); err != nil { ... }
   ```
   **`Sync` 失败不会阻止入库**——错误只是拼进 `info.Reason`，`OnSegment` 照样被调用。
6. **入库**：`OnSegment` 在**调用者协程同步**执行（`:567-571`）→ `persistSegment` → `InsertSegment`（`runtime.go:646`），SQL 是 `INSERT ... ON CONFLICT(path) DO NOTHING`（`store/cameras.go:292-306`），5 秒超时。
7. **善后**：`go r.cutPending(...)`（`runtime.go:651`）异步切片。

**因此，崩溃窗口的精确形态是**：

- 文件已建、已写分片，但 `Sync`/`Close` 没执行 → **磁盘上有 mp4、库里没有行**。这个文件对播放不可见，保留策略（按行删）也永远不会回收它。
- 恢复靠 `ReconcileRecordings`：`retentionLoop` 每 5 分钟一跳（`runtime.go:739`），**启动后第一个 tick 就跑一次**，之后 `tick%12 == 0` 即每小时一次（`:751-762`）；扫描跳过 90 秒内修改过的文件（`reconcile.go:94`），`ffprobe` 拿不到时长就用 mtime 兜底（`:104-112`），然后 `InsertSegment`（`:130`）。
- 反向不一致（有行没文件）由同一次扫描处理：`os.Stat` 失败 → 删行（`reconcile.go:143-149`）。

**没有做的**：目录 fsync（未实现）、写临时文件再 rename（未实现）、moov 完整性校验（未实现）、`Sync` 失败时阻止入库（未实现）、按大小切段（未实现）。

---

## 4. 风险清单（按严重度）

| # | 风险 | 证据 | 后果 |
|---|---|---|---|
| 1 | `Manager.Reset()` 关闭**所有**相机的段 | `recorder.go:265-275` + `runtime.go:600` | 相机 A 重连 → 相机 B/C 正在写的段被提前切断；`Recorder` 无锁（`:323-324`），与 B 的 `consume` 协程并发 `Close`/`Write`，是**数据竞争 + 段损坏** |
| 2 | `decode` 输入格式硬编码 `-f hevc` | `decode.go:263-269` | H.264 相机永远解不出帧，且 stderr 从不被读（`:287`），只有无限重启日志 |
| 3 | hub 上游 ctx 是 `context.Background()` 派生 | `hub.go:298-300` | 只靠「最后一个订阅者离开」或 `hub.Close()` 停止；`Runtime.ctx` 取消不会直接停上游 |
| 4 | `Recorder` 无锁，注释假设「单生产者」 | `recorder.go:323-324` | 被 #1 打破；`takeHold`/`segment` 字段可能在两个协程间同时读写 |
| 5 | 段文件直接写最终名 | `recorder.go:518-527` | 崩溃留下「有文件无行」的孤儿；靠 1 小时一次的 reconcile 收养，期间不可见也不回收 |
| 6 | `Sync` 失败仍入库 | `recorder.go:749-754` | 库里出现「已关闭但未落盘」的行，崩溃后行还在、数据没了 |
| 7 | 无关键帧则永不切段 | `recorder.go:421-427` | 单文件无限增长；`Target` 是唯一闸门且只在关键帧处生效 |
| 8 | 录像与解码共用 `consume` 协程 | `runtime.go:609,614-616` | 磁盘慢 → 同一相机的运动检测/AI 一起延迟 |
| 9 | `audio` 与 `media` 共用 `popBuf` | `cs2/conn.go:69-70` | 音频突发会挤掉视频包，且两者都无法区分丢弃来源 |
| 10 | MISS 每通道一个重连协程，与 hub 退避叠加 | `misssource.go:178-203` + `hub.go:373-406` | 设备侧看到的连接尝试次数是两者之和；无抖动，多相机同时重连会同步 |
| 11 | RTSP 多镜头只映射 `lensIDs[0]` | `runtime.go:464` | 第 2 路及以后的镜头永远没有帧 |
| 12 | `miotlib` 全局 16 个回调槽 | `miotlib.go:210-214,386-390` | 超过 16 个 miotlib 相机同时在线 → `NewCamera` 失败 → 该相机陷入 `ErrTerminal` 慢重试 |

---

## 5. 证据索引

| 文件 | 行 | 证明 |
|---|---|---|
| `internal/hub/hub.go` | 1-8 | 「一个相机一个上游」的包承诺 |
| `internal/hub/hub.go` | 25-28, 32, 37-41, 59 | `Upstream`/`Opener`/`Event`/`ErrTerminal` |
| `internal/hub/hub.go` | 45-52, 64-77, 79-98 | 队列 256、GOP 16MB、stall 10s、退避表、2min 上限、无抖动 |
| `internal/hub/hub.go` | 105-110, 113-116, 130-148 | `Hub`/`source` 字段与锁 |
| `internal/hub/hub.go` | 152, 171-179 | `Register`/`Unregister` |
| `internal/hub/hub.go` | 196-231 | `Subscribe`、256 队列、GOP 回放、`startLocked` |
| `internal/hub/hub.go` | 252-294 | `Stats` 字段、`Close` 语义 |
| `internal/hub/hub.go` | 298-304 | 上游 ctx 来自 `context.Background()` |
| `internal/hub/hub.go` | 306-323 | `shutdown` 清空并通知订阅者 |
| `internal/hub/hub.go` | 325-346 | `run` 循环、无订阅者即退出 |
| `internal/hub/hub.go` | 348-367 | 建连、`gen++`、清 GOP、`broadcastReset` |
| `internal/hub/hub.go` | 373-406 | 重连退避、`ErrTerminal` 抬到 2min、无抖动 |
| `internal/hub/hub.go` | 411-456 | `pump`、1s ticker、stall 与「零帧」判据 |
| `internal/hub/hub.go` | 470-507 | `dispatch`、GOP 字节封顶、codec 变化即 broken |
| `internal/hub/hub.go` | 528-530 | 丢弃计数 |
| `internal/hub/hub.go` | 537-549, 572-588 | `Subscriber` 字段、最后一个订阅者取消上游 |
| `internal/hub/hub.go` | 597-636 | 非阻塞投递、`behind`、等关键帧、`drain` |
| `internal/recorder/recorder.go` | 32, 38, 121-135 | `Timescale=90000`、音频 48k、Target/Gap/MotionIdle/Preroll |
| `internal/recorder/recorder.go` | 145-153, 157, 221-233 | `Manager` 字段、`SetLens` |
| `internal/recorder/recorder.go` | 243-261 | `Write` 只在锁内取 map，I/O 在锁外 |
| `internal/recorder/recorder.go` | 265-290 | `Reset`/`Close` 关闭**所有** recorder |
| `internal/recorder/recorder.go` | 323-348 | `Recorder` 无锁、字段清单 |
| `internal/recorder/recorder.go` | 360-436 | `Write`/`writeFrame` 的 gap、rotate、open 顺序 |
| `internal/recorder/recorder.go` | 466-499 | `motionExpired`、pre-roll 上限与「关键帧永不丢」注释 |
| `internal/recorder/recorder.go` | 501-558 | `open`：目录、文件名、`O_EXCL`、写 init |
| `internal/recorder/recorder.go` | 561-572 | `Close` → `finish` → `OnSegment`（同步） |
| `internal/recorder/recorder.go` | 599-677 | `segment` 字段、dts 累加、关键帧索引、AnnexB→AVCC |
| `internal/recorder/recorder.go` | 721-756 | `EndMS`、`Sync`、`Close`，无 rename |
| `internal/runtime/runtime.go` | 35-169 | `Runtime`/`cameraRun` 字段（含 `camStatus`、`hls`、`missSession`） |
| `internal/runtime/runtime.go` | 182, 213, 233-245 | `r.ctx`、`hub.New`、`recorder.NewManager` |
| `internal/runtime/runtime.go` | 266-279, 314-360 | 启动的 6 个循环、`stop` 顺序与 20s 超时 |
| `internal/runtime/runtime.go` | 404-456 | `startCamera`、`quality` 取最小值、channels 钳制 |
| `internal/runtime/runtime.go` | 458-517 | `newSource`、RTSP 只用 `lensIDs[0]`、MISS 档位、fallback |
| `internal/runtime/runtime.go` | 519-547 | `Register`/`Subscribe`（无条件）、`startMotion`、`go consume` |
| `internal/runtime/runtime.go` | 555-565 | `camStatus` 唯一写入点 |
| `internal/runtime/runtime.go` | 567-579 | `stopCamera` 顺序 |
| `internal/runtime/runtime.go` | 582-622 | `consume`：`Reset`→`rec.Reset`、写盘、写解码器 |
| `internal/runtime/runtime.go` | 624-652 | `persistSegment`、5s ctx、`InsertSegment`、`cutPending` |
| `internal/runtime/runtime.go` | 673-686 | `Stats`/`HubStats`/`RecorderStats` 的对外出口 |
| `internal/runtime/runtime.go` | 721-733, 737-788 | `ApplyConfig`→`restartSoon`、retention 循环（首个 tick 即 reconcile，之后每小时） |
| `internal/runtime/live.go` | 404-415 | `HubStats()` 暴露 hub 统计 |
| `internal/httpapi/handlers_diag.go` | 40 | `out["live"] = s.d.Live.Stats()` |
| `internal/httpapi/handlers_metrics.go` | 45 | 指标里写的是 `CameraStatuses()`（会误报在线的那个 int） |
| `internal/runtime/live.go` | 38-49 | `LiveMP4` 入口、订阅、请求 ctx |
| `internal/runtime/live.go` | 55-105 | 首关键帧 6s、音频 500ms/50、低带宽判定 |
| `internal/runtime/live.go` | 106-223 | ffmpeg 参数、`CommandContext`、管道、`Wait`、拷贝协程 |
| `internal/runtime/live.go` | 253-306 | 帧循环、`Reset` 结束、跳帧到关键帧 |
| `internal/runtime/live.go` | 311-386 | 低带宽常量、`videoSink` 深度 24/90 |
| `internal/runtime/hls.go` | 20-26, 62-89 | `hlsSession`、`HLSFile` 等 playlist 25s |
| `internal/runtime/hls.go` | 106-138 | key、目录清理、`Subscribe`、`WithCancel(r.ctx)` |
| `internal/runtime/hls.go` | 144-221 | 首关键帧 15s、音频、`CommandContext`、stderr |
| `internal/runtime/hls.go` | 223-300 | goroutine 收尾顺序、`slow stdin`、`Reset` 直接 return |
| `internal/runtime/hls.go` | 337-385 | `hlsArgs` 全文（含 fmp4 与 force_key_frames） |
| `internal/runtime/hls.go` | 388-423 | sweeper 30s 空闲、`closeAllHLS` |
| `internal/runtime/ai.go` | 132-198 | `lensAI` 字段、`wake`、事件跨度常量 |
| `internal/runtime/ai.go` | 356-405 | `startAI`、fps 钳 2..10、`offer`、`stop` |
| `internal/runtime/ai.go` | 407-486 | `aiLoop` 的 ticker/覆盖模型 |
| `internal/runtime/ai.go` | 579-662 | `recordAIEvent`、入库、`go cutClip` |
| `internal/runtime/motion.go` | 24-46, 183-206 | `lensMotion` 字段、`decodeOptions` |
| `internal/runtime/motion.go` | 210-238 | `startMotion`、`m.ext.Start(r.ctx)`、`go motionLoop` |
| `internal/runtime/motion.go` | 305-313, 424-459 | `stopMotion`、`motionLoop` 与 AI 门控 |
| `internal/runtime/motion.go` | 502-576 | `cutClip`/`cutPending`/`cutFromSegmentSize`（ffmpeg 切片） |
| `internal/decode/decode.go` | 64-81, 155-174 | `Extractor` 字段、16/2 队列、`Start` |
| `internal/decode/decode.go` | 180-231 | `Write` 满即丢并等关键帧、`Close` 5s |
| `internal/decode/decode.go` | 233-256 | 重启退避 500ms→8s |
| `internal/decode/decode.go` | 258-338 | ffmpeg 参数（`-f hevc` 硬编码）、stdin 泵、`out` 静默丢、`Wait` |
| `internal/decode/decode.go` | 343-362 | `tailWriter` 4096（未被读取） |
| `internal/source/miotsource/miotsource.go` | 30-55, 76-79 | `Config`/`Queue=512` |
| `internal/source/miotsource/miotsource.go` | 104-166 | `Run`、`ErrTerminal`、`cam.Start`、`OnStatus` |
| `internal/source/miotsource/miotsource.go` | 175-243 | `onFrame`/`onAudio`、PTS=now、lens 命名、非阻塞丢 |
| `internal/source/misssource/misssource.go` | 36-40, 43-86 | 状态码、`Queue=512`、transport 默认 |
| `internal/source/misssource/misssource.go` | 137-203 | 每通道 1 协程、`runLens` 1s→30s 退避 |
| `internal/source/misssource/misssource.go` | 215-293 | `lensOnce`、`OnStatus` 时机、`ReadPacket` 循环 |
| `internal/source/misssource/misssource.go` | 301-347 | `frameFromPacket`（PTS=now）、`push` 丢弃 |
| `internal/source/misssource/misssource.go` | 420-460 | 包级 `shared` map（PTZ） |
| `internal/source/rtspsource/rtspsource.go` | 29-67 | `Config` 默认值、`Source` 字段、`New` |
| `internal/source/rtspsource/rtspsource.go` | 69-95 | `dump_extra` 的必要性注释、`ffmpegArgs` 全文 |
| `internal/source/rtspsource/rtspsource.go` | 98-146 | probe、`CommandContext`、管道、closed 检查、`Start` |
| `internal/source/rtspsource/rtspsource.go` | 148-182 | 读循环、首个 AU 报 4（`:155-160`）、`Wait` 只在出错时（`:173`） |
| `internal/source/rtspsource/rtspsource.go` | 186-195, 207-256 | `Close` 杀进程、`Probe`（ffprobe 参数） |
| `internal/runtime/engine.go` | 18-30, 67-96 | `miotSource`、`engineFallback` 的零帧判据 |
| `internal/miotlib/miotlib.go` | 142-148, 210-214 | 状态码、16 个全局槽位 |
| `internal/miotlib/miotlib.go` | 221-278, 342-393 | `Open`（`RTLD_NODELETE`）、`NewCamera` 槽位耗尽 |
| `internal/miotlib/miotlib.go` | 403-421, 425-453 | `RegisterWires`、`Start` 的 qualities 数组 |
| `internal/miotlib/miotlib.go` | 587-616 | 库线程同步回调（`OnFrame` 必须非阻塞） |
| `internal/xiaomi/proto/miss/client.go` | 44-95 | `NewClient`、vendor 分派、`Client` 字段 |
| `internal/xiaomi/proto/miss/client.go` | 165-219 | `StartMedia` 的 hd/sd 映射 |
| `internal/xiaomi/proto/miss/client.go` | 560-596 | `ReadPacket`、设备时间戳解析但未用 |
| `internal/xiaomi/proto/miss/cs2/conn.go` | 24-87 | 拨号、LAN 500ms 探测、三通道队列、worker/keepalive |
| `internal/xiaomi/proto/miss/cs2/conn.go` | 91-110, 215-357 | `Conn` 锁、`worker` 循环、`msgClose` |
| `internal/xiaomi/proto/miss/cs2/conn.go` | 386-447 | `Close` 先发 close、`WriteCommand` 5×1s |
| `internal/xiaomi/proto/miss/cs2/conn.go` | 511-538, 702-755 | `ReadPacket`/`WritePacket`、`dataChannel` 满即丢 |
| `internal/xiaomi/proto/miss/cs2/wan.go` | 426-536 | `handshakeWAN`、HELLO 1800ms/450ms |
| `internal/xiaomi/proto/tutk/conn.go` | 15-58, 119-190 | `Dial`、`go worker`、5×1s 重试、无重连 |
| `internal/onvif/onvif.go` | 50-100, 191-245 | 仅设备发现/取 URL，不参与媒体 |
| `internal/media/frame.go` | 9-13, 32-36, 56-73 | codec 枚举、`Frame` 字段与 PTS 语义 |
| `internal/media/nal.go` | 121-148 | `Classify`（关键帧/参数集） |
| `internal/media/nal.go` | 153-176, 180-201 | `IsAnnexB`、`ToAVCC`、`ParamSets` |
| `internal/media/annexb.go` | 12-27, 88-116 | `AUSplitter`、AU 边界判定 |
| `internal/whep/whep.go` | 44-49, 76-201 | `Sessions`、`Answer`、脱钩 ctx、`stop` |
| `internal/whep/whep.go` | 238-301 | `pump`、首关键帧、参数、`Wait` |
| `internal/whep/whep.go` | 307-395 | 视频写 stdin、音频直写 track、墙钟样本时长 |
| `internal/runtime/webrtc.go` | 14-47, 66-125 | 懒建 sessions、`TranscodeArgs`、`out` 256、丢帧策略 |
| `internal/runtime/rtsp.go` | 14-92 | 8s 超时、`Subscribe`、`out` 64、PTS 去重 |
| `internal/runtime/audiofeed.go` | 18-45, 77-127 | `audioFeed`、`ch` 128、2s 写超时、`close` 3s |
| `internal/runtime/transcode.go` | 24-92 | 回放转码参数与 `Wait` |
| `internal/runtime/export.go` | 112-133 | 导出 concat + `cmd.Run` |
| `internal/runtime/encoder.go` | 68-97 | 编码器探测、VAAPI 自检 |
| `internal/runtime/face_native.go` | 360-384 | 抓帧 ffmpeg 与 `Wait` |
| `internal/runtime/alerts.go` | 63-73, 114-176 | `CameraStatuses`、`online := seen && st == 4`、录像缺口判据 |
| `internal/runtime/reconcile.go` | 40-149 | 孤儿文件收养、90s 跳过、mtime 兜底、幽灵行删除 |
| `internal/store/cameras.go` | 55-69 | `Lens.Role`/`Lens.Quality` |
| `internal/store/cameras.go` | 292-306 | `InsertSegment` 的 `ON CONFLICT(path) DO NOTHING` |
| `internal/httpapi/handlers_cameras.go` | 28-33, 36-142 | `lensPipeline`、`Live` 接口 |
| `internal/httpapi/handlers_cameras.go` | 272-377 | 建相机：probe、channels、quality、`roleFor` 调用 |
| `internal/httpapi/handlers_cameras.go` | 379-384 | `roleFor`：`ch <= 1` → main |
| `internal/httpapi/handlers_cameras.go` | 386-482 | 更新相机：`srcChanged`、`RestartCamera` |
| `internal/httpapi/handlers_cameras.go` | 529-611 | 镜头开关：检测只换 pipeline、质量才重启 |
| `internal/httpapi/handlers_live.go` | 14-70 | 直播入口、`r.Context()` 作为生命周期 |
| `internal/httpapi/handlers_hls.go` | 121-154 | `serveHLS` → `HLSFile` → `ServeContent` |
| `internal/httpapi/handlers_webrtc.go` | 14-63 | 256KB body、`WebRTCAnswer` |
| `internal/httpapi/handlers_ptz.go` | 29-46 | PTZ 不建媒体会话 |
| `internal/motion/motion.go` | 14-41, 75-110 | 阈值默认值、16×16 网格、非并发安全 |
