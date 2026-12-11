# 路线图：和商业 NVR 还差什么

这份文档回答一个问题：Synology Surveillance Station、UniFi Protect、Blue Iris、Frigate
这些系统有的东西，这里还缺哪些，为什么缺，值不值得补。

它不是愿望清单。每一条都写了「现状」和「代价」，没排进版本的都给了不做的理由。

## 现在有什么

| 模块 | 能力 |
|---|---|
| 取流 | 米家 MIoT 直连、RTSP、ONVIF；一个相机多通道 |
| 录制 | 原码流直存不转码、连续/有动静才录、内存前摇、归档到第二块盘、按类型保留 |
| 回放 | 时间轴 + 段列表 + 检测密度条、区间无损导出、最多 4 路多镜头同步 |
| 事件 | 运动/person/vehicle/pet/越线/停留、带框缩略图、pre/post 切片、已处理标记 |
| 检测 | 16×16 网格运动检测、YOLO ONNX、目标跟踪、兴趣区/越线/停留三类规则 |
| 人脸 | SCRFD + ArcFace 512 维、人物库、候选脸、多帧投票、自动扩充、名字写回事件 |
| 通知 | MQTT、Webhook（HMAC）、SMTP、ntfy/Telegram；按类型/分数/静默时段/指定人过滤 |
| 告警 | 相机离线、录像中断、磁盘水位；折叠计数 + 确认 |
| 安全 | 限流、TOTP、多账号与只读角色、会话吊销、API 密钥、免登录共享看板 |
| 运维 | 分时段计划、备份/恢复、诊断包、索引对账、切片补齐、存储巡检、审计日志、磁盘 SMART、`/metrics` |
| 客户端 | 安卓 APK（手机/电视）：扫网段、登录、2×2 直播、遥控器 |

对照下来，骨架不缺。缺的是「每天都会碰到」的那几处。

## 五个真缺口

### 1. 手机只能看直播 —— 已补（v0.25.0）

商业 NVR 的手机端，第一屏是事件流，不是九宫格：有事推到手机，点开就是那一段回放。
v0.25.0 之后，APK 有了事件页、切片播放和后台通知，这一条算是补上了。

代价：中。服务端要加一条 SSE 推送；安卓要加事件页、切片播放和通知。

### 2. 回放找片段靠猜 —— 已补（v0.26.0）

现在时间轴上只有 5 分钟分桶的密度条——知道「这一段有动静」，但不知道「是不是我要找的那只猫」。
商业 NVR 的时间轴能悬停预览。

v0.26.0 之后，时间轴下面有一条十二格的预览带（每格两小时），悬停显示时间范围。

代价：中。服务端按时间点抽帧拼图，前端加一条预览带。

### 3. 没有声音 —— 录像、回放、实时、WebRTC 都已补（v0.27.0 – v0.27.3）

`internal/media/frame.go` 的 `Frame` 只有视频；`internal/source/rtspsource.go` 不解析音轨；
`internal/runtime/runtime.go:359` 写死 `audio := false`。所以录像无声、直播无声、切片无声。

v0.27.0 之后，录像段有第二条 Opus 轨，事件切片与回放（含 720p 转码）都有声；
v0.27.1 之后，实时页与 HLS 也有声（第二路管道喂 Ogg/Opus，转 AAC）；
v0.27.3 之后，WebRTC 那条 Opus 轨也直通了。**还差 RTSP 源**（`rtspsource.go` 仍只解视频）。

代价：中。RTSP 源要解第二路 track 并转 AAC，`internal/recorder` 的 fMP4 mux 要加音轨。
米家源取决于 `libmiot_camera_lite` 是否暴露音频——如果不暴露，就明确标注「该来源无音频」，
不静默丢。

### 4. 摄像头参数改不了 —— 排期 v0.28.1

ONVIF 只做了发现和取流。改分辨率、帧率、码率、OSD、NTP、红外开关，都得回米家/厂商 App。

代价：中。ONVIF 的 `GetVideoEncoderConfigurations` / `SetVideoEncoderConfiguration` 是标准动作，
但海康、大华、TP-Link 的实现有差异，要按能力探测，不支持的项灰掉并说明原因。
家里两台相机都走小米云，没有 ONVIF 设备可验，所以这一条单独放一个版本，先用假设备把协议层钉住。

### 5. 磁盘坏了才知道 —— 已补（v0.28.0）

有水位巡检（`/api/maintenance/patrol`），没有 SMART。硬盘是这套系统里唯一会突然死掉的部件。

代价：小。`smartctl -j` 读一次，接进现有告警；容器没权限时降级为「读不到」。

## 四个版本

### v0.25.0 手机端闭环 —— 已完成（2026-12-06）

- 服务端：`GET /api/events/stream`（SSE，Bearer 鉴权，`event`/`alert` 两种消息，25 秒心跳，
  单用户最多 4 条连接，全服 16 个订阅者，满了丢帧不阻塞识别）。
- 安卓：看板顶栏「事件」进独立的事件页（不是页签——TV 上两个页签比一个按钮更难按）；
  缩略图、类型、镜头、时间、分数，无切片的标出来；点开全屏播放 `GET /api/events/{id}/clip`。
- 通知：前台服务持 SSE（`EventService`，`dataSync` 类型），来事件发通知，标题带人名与镜头名，
  点通知进事件页。**没做 WorkManager 兜底**——前台服务已经能活过息屏，再加一层定时轮询只是多耗电；
  真要离线推送得接 FCM，那是另一件事。

### v0.26.0 回放缩略图条 —— 已完成（2026-12-06）

- 服务端 `GET /api/thumbs/strip?lens=&from=&to=&cols=`：按时间点抽帧，拼一张横向长图
  （每格 160×90，默认 12 格，夹到 4–24），落 `cache/strips/`，30 分钟过期。
  抽帧复用 `frameAt`，取不到画面的格留空。跨度上限 24 小时。
- 前端 `views/playback.js`：时间轴下加预览带，悬停显示光标与当前格的时间范围。
- **和计划不同的两处**：格数上限从 20 收到 24（一天的格数足够），缓存过期从一天改成 30 分钟
  （当天的条会随时间变长）；点击跳转没做——时间轴本身已经能点，预览带的职责只是「看」。

### v0.27.0 音频 —— 已完成（2026-12-07）

- 小米摄像头的声音是 Opus 48 kHz 单声道 20 ms 裸包（`codec_id=1032`），与视频共用
  一个回调；现在单独成帧，写进录像的第二条轨。
- `internal/recorder` 的 mux 支持双轨（`WriteAudioTrack` + track 2 的 `moof`）；事件
  切片是 `-c copy`，音轨自动跟着走；回放页 720p 转码把 Opus 转成 AAC 64 kbps。
- 配置 `storage.audio` 默认开，设置页「录像声音」可关。
- **与计划不同**：实时页 / HLS / WebRTC 仍然没有声音——它们给 ffmpeg 的是一路裸
  Annex-B，加音轨要再开一个管道（见 v0.27.1）。RTSP 源的音轨也还没解。

### v0.27.1 实时声音 —— 已完成（2026-12-07）

- 实时页与 HLS 的 ffmpeg 加第二个输入（`ExtraFiles` → `pipe:3`）：服务端把裸 Opus 包封成
  Ogg（`internal/media/ogg.go`，CRC 自己算），ffmpeg 用 `-f ogg -i pipe:3` 读，
  输出 `-map 0:v:0 -map 1:a:0 -c:a aac -b:a 64k -ar 48000 -ac 1`。
- Ogg 每页的 granule 按**到达时间**推进（`opusSamples`），不是固定 20 ms。这一条是能不能出片的关键：
  按固定值记，丢包时音频时间轴比视频慢一半，`-c copy` 档的 HLS 复用器会一直等音频，一个分片都不切。
- 前端 MSE 的 `SourceBuffer` 换成 `video/mp4; codecs="avc1.640032, mp4a.40.2"`——
  只写 `avc1` 时浏览器会把音轨静默丢掉。
- **没做**：RTSP 源的音轨（`rtspsource.go` 仍只解视频）、WebRTC 的 Opus 直通，一起留给 v0.27.3。

### v0.27.2 实时页按服务端提示声明音轨（已完成，2026-12-07）

计划里这一版是 WebRTC 声音，实际先补了一个 v0.27.1 暴露出来的坑：播放器建 SourceBuffer 时
一律声明 `mp4a.40.2`，而没有麦克风的镜头根本没有音轨，第一次 append 被拒，页面重连一次。

- `/api/live` 在确定 `haveAudio` 之后才发响应头，新增 `X-Live-Audio: 1|0`；`handlers_live.go`
  把原来的「立刻 flush」挪进 `LiveOptions.OnAudio`，等这一路确定下来再发。
- `player.js` 的 `openMSE()` 改成先 `fetch` 拿响应头，再按它选 mime 建 MediaSource，
  `fetchLoop(url, first)` 直接接着读同一个响应。
- `live.go` 的结束日志带 `reason`（`client`/`hub`/`ffmpeg`/`eof`）与 ffmpeg 的 stderr 尾巴，
  以后再遇到「谁先断的」不用猜。

### v0.27.3 WebRTC 声音 —— 已完成（2026-12-07）

- pion 上加第二条 `TrackLocalStaticSample`（`MimeTypeOpus`、48 kHz），把 `media.Frame` 里
  `Audio` 的包直接 `WriteSample`；`lensFrames.Frames` 放行音频，视频 pump 跳过音频。
- 两处容易踩的：`RTPCodecCapability` **不能写 `Channels: 1`**（浏览器 offer 是 `opus/48000/2`，
  pion 会报 `codec is not supported by remote`）；**offer 里必须有 `m=audio`**，
  页面用 `pc.addTransceiver("audio", {direction:"recvonly"})` 加，否则 answer 没地方挂音轨。
- 关声音时把那条 transceiver `Stop()`，answer 里是 `a=inactive`，不是一条永不发包的轨。
- 验证别看 `webkitAudioDecodedByteCount`——它对 `srcObject`（MediaStream）恒为 0。
  要读 `pc.getStats()` 的 `inbound-rtp`：实测 `packets=122 samples=226080 bytes=7547`。
- 做完这一版，「声音」那张表没有「暂时没有」的格子了。

### v0.28.0 运维页：审计与磁盘 —— 已完成（2026-12-07）

- 计划里的「摄像头参数页」没做：家里两台相机都走小米云（`source: auto`，MIoT），网络上没有
  ONVIF 设备，写出来也没法验；拆到 v0.28.1，先用假设备把协议层和单测做掉。
- 审计：数据早就在写（`Store.Audit` 被 20 多处调用），只是没有出口。新增
  `GET /api/audit`（actor / action / 关键词 / 时间窗 / `before` 游标，`limit` 1–500）与
  `GET /api/audit/facets`（动作按次数、操作者去重），都只有管理员能看。
- 磁盘：`GET /api/system/disks` 读 `/sys/block` 拿型号、序列号、容量、转速，`smartctl -H -A -j`
  拿健康度、温度、重分配扇区、通电时间；结果缓存 5 分钟，7 块盘并发 4 路、单盘超时 8 秒。
  SMART 报故障时进告警（`disk_failing`）。
- 容器里要三样东西才能读 SMART：`smartmontools` 进镜像、`cap_add: SYS_RAWIO`、`devices:` 逐条
  列出盘。`device_cgroup_rules: ["c 8:* rwm"]` 在这个 NAS 的 daemon 上不生效（`docker inspect`
  里规则在、照样 EPERM），只能写死设备列表；没列出的盘仍会出现在页面上，健康度 `unknown` 并带上
  smartctl 的原话。
- 页面：「运维」tab，两个页签。审计 5 列 + 三个筛选 + 关键词 + 加载更多；磁盘 7 列 + 健康徽标。
  重分配扇区 `0` 是有意义的答案，所以后端这两个字段不带 `omitempty`。

### v0.28.1 摄像头参数页 —— 取消（2026-12-07）

原本打算加 `internal/onvif/media.go`（GetProfiles / GetVideoEncoderConfiguration /
SetVideoEncoderConfiguration / GetOSD / SetOSD / GetNTP / SetNTP），相机对话框加一页「参数」。

取消的原因很实在：**家里两台相机都是米家云直连，没有 ONVIF 设备**. 没有可写的真机，
这一页只能靠 httptest 假设备写测试，等于交付一个没验过的设置面板——写错了用户点一下就可能把
相机配成黑屏，比没有这个功能更糟。等哪天有 ONVIF 相机了再捡起来。

### v0.30.0 人脸：先证明是脸，再谈认得出 —— 已完成（2026-12-08）

| 块 | 做了什么 |
| --- | --- |
| A | 对齐后的 112×112 缩略图、`face.recog_min_px`（小于它只留候选不命名） |
| B | 人框门限从「脸中心在人框内」改成「交叠或头在身体上方」；这一帧没人框时不作判断 |
| C | `GET /api/persons/{id}/faces/suggest` + `POST .../faces/batch`，界面里勾选批量录入 |
| E | `face.night_enroll`：允许红外画面命名并进库 |
| F | `events.face_status` + 事件卡原因 + `/api/faces/status` 的 `verdicts_24h` |

D（人工标注 + 按标注算召回/误报）已在 v0.30.1 补上：`face_labels` 表、`POST /api/faces/labels`、calibrate 的 `sweep` 与 `suggested_threshold`，界面上是建议弹窗里的 ✕。

### v0.29.0 自适应码率 —— 已完成（2026-12-07）

- 服务端：`HLSVariants` 三档（480/720/1080，预算 900/2000/4000 kbps），
  `GET /hls/{lens}/master.m3u8` 把三档列成 `EXT-X-STREAM-INF`。master 里不放直通档
  （HEVC 原画混进自适应阶梯，弱网时播放器还会去挑它）。
- 网页：画质下拉加「自动（按网速）」。判据不是码率——直播管道只发摄像头产出的量，
  用字节测带宽会一路降到最低——而是画面冻结 6 秒降档、稳定 30 秒试升、试升失败拉黑 10 分钟。
- 安卓 1.2.0：设置里加「自动」，播 master，让 ExoPlayer 自己切。
- 验收：`scripts/_ui_abr.js` 8/8（限速 700 kbit/s 时三路都降到 480，解除后爬回 720）；
  安卓上服务端日志能看到同一路先 `h264-480` 再 `h264-1080`。

### v0.31.0 取流引擎换成 MISS，云台有了方向盘 —— 已完成（2026-12-08）

- 客户端层直接从 go2rtc 的 `pkg/xiaomi` 取（MIT，BASE_COMMIT
  `e220416fd477324be6d4e85491b1b2903a8bf4ee`）：`internal/xiaomi/proto/` 下的
  `cloud.go`、`crypto/`、`miss/{client.go,cs2/}`、`tutk/`，加一个 `rand.go` 替掉 `pkg/core`
  的 `RandString`。只有 `producer.go` 深度依赖 go2rtc core，没搬。
- 新引擎 `internal/source/misssource`：每个 lens 一条 CS2 会话（相机按 `(did, channel)`
  分会话），`CodecID 4/5 → H264/H265`、`1032 → Opus`，帧进同一个 `hub.Upstream`。
  `source: miss` 才走它；`newEngineFallback` 只在「一帧都没拿到且确实报错」时退回 miotlib。
- **改 `source` 必须重建会话**：`Runtime.Reload` 只启动「不在 `r.cams` 里」的相机，已在跑的
  直接跳过，所以 `PATCH /api/cameras/{id}` 发现 `source` 变了会显式 `RestartCamera`。
- 云台步进走 MISS 的电机通道：`{"op":"move","direction":"right","ms":400}`，`ms` 夹
  100–2000，转完服务端补一条 `stop`（相机收到方向会一直转）。`PTZCapabilities.Move` 由
  `misssource.HasSession(camID)` 决定，实时页据此显示十字方向盘，方向键接同一路。
- 真机验收：室内 `chuangmi.camera.039a01` 与院子 `isa.camera.hlmax` 都连上，`map[5:7 1032:13]`
  （HEVC + Opus）；院子 `-sd` 读到 4139 个 SD 段；实时流 `h264 1296x720` + `aac 48000 1`；
  录像照常（200 段、最后一段 62 MB、54 个关键帧）。方向盘：`scripts/_ui_ptz.js` 6/6；
  移动前后抓帧 SSIM 从静止基线 0.885 掉到 **0.388**，说明画面真的转了。

### v0.32.0 SD 卡回放 —— 已撤回（2026-12-08）

- 做过什么：GET /api/cameras/{id}/sd/timeline?day=（卡上的片段与有录像的日期）、
  GET /api/sd/{lens}/stream?from=&speed=（1×/4×/16× 回放）、页面 #/sd。
- **为什么撤回**：这个项目本身就是 NVR，录像写在自己的盘上；相机卡里那一份是重复的。
  为了看它还要把实时管道停下来、跟相机抢那条会话，代价远大于收益。代码、接口、页面
  已全部删除，/api/sd/... 与 #/sd 不再存在。
- 留下两条经验（见 design-notes）：这些相机只肯让固定几条连接，第三条会被对端关掉
  （cs2: closed by peer）；卡里存 HEVC，桌面浏览器多半没有解码器。

### v0.33.0 异地相机：`transport` 把路钉住 —— 已完成（2026-12-08）

- MISS 客户端本来就会 LAN → WAN 回落（`cs2.DialOptions`：局域网 500 ms 快握失败后走
  `handshakeWAN`，P2P 打洞或云中继）。缺的是「能钉住」和「看得见走了哪条」。
- `cameras.transport`（`auto | lan | wan`，默认 `auto`）：schema + 迁移 + `Camera` 结构体 +
  `PATCH /api/cameras/{id}` 校验（坏值 400 `bad_transport`），改了和 `source` 一样重建会话。
- `misssource.Config.Transport` 拼进 `dialURL()` 的 `transport=` 参数；连上后日志写
  `via=<Protocol()> transport=<mode>`：`cs2+tcp/udp` 是局域网，`cs2+p2p/relay` 是外网。
- 真机验收：院子相机设成 `wan` 后日志 `via=cs2+p2p transport=wan`，`frames 4321 drops 0`，
  实时流仍是 `h264 1280x720` + `aac 48000 1`；改回 `auto` 正常。顺带发现院子第二路在
  `auto` 下就已经落到 `cs2+p2p`——回落本来就在工作，只是以前看不出来。
- 相机对话框加「连接方式」，列表里 `transport: wan` 的带「外网」标记。

### v0.33.2 没有局域网地址的相机自动走云 —— 已完成（2026-12-08）

- 现象：从账户新导入一台「小米智能摄像机3 云台版」，它在另一个城市。实时页空白，
  服务端 `last_error` 是 `upstream cannot recover without a config change:
  miot: camera has no local ip, it is on another network`。
- 原因两层：①账号导入只写 `source: auto`、不写 `host`，而 `auto` 走 miotlib，
  miotlib 拿不到局域网地址就是终态错误；②实时页有一条旧守卫——`host` 为空就把磁贴
  标成「异地」并**根本不发请求**，那是 MISS 之前的结论。
- 修法：`newSource` 里 `source: auto` 且地址为空 → 直接走 MISS（不打 miotlib 兜底，
  兜底只会把重连换成终态错误）；`misssource.apply()` 在没有地址时把 `transport` 抬成
  `wan`；`checkAddress` 只拒绝「强制 lan 又没地址」；实时页去掉那条守卫，改成 15 秒
  没画面才提示「这台相机在别的网络」。
- 真机验收：`miss: camera has no lan address, using the cloud path` →
  `miss: connected ... via=cs2+p2p transport=wan`，`frames 719 gop_bytes 209118 drops 0`，
  实时页第四路 `t=0.58 rs=4 1280x721`，截图 `runs/live/live-remote.png`。

### v0.33.3 第一帧可以等，别急着重连 —— 已完成（2026-12-08）

- v0.33.2 之后又看到一个循环：异地相机在实时页里反复 0 字节重连。测下来同一个流
  服务端能出（`runs/live_probe_lens.py` 拿到 458 KB），但慢的时候要 **49 秒**才吐第一块。
- 播放器的看门狗是「12 秒没有新数据就重连」，这对首字节同样生效——每次都在连接正要
  建起来时把它掐掉，于是永远 0.0 MB。
- 修法：看门狗分两档，`bytes === 0` 时给 45 秒，已经在出数据的流仍是 12 秒。
- 验收：四路同时开，第四路 60 秒出画面（`t=2.66 rs=2 1280x721`，`丢帧 70`），前三路
  `t=54.64/36.69/36.15`，`runs/shot_live.js` 打到 `4/4 playing`。

### v0.34.0 省流档：窄链路上的小画面 —— 已完成（2026-12-08）

- 起因：异地那台 1440p 相机在实时页「基本上无法观看」——能连上，但看两秒停三秒。
- 先确认不能靠「拉子流」省：`missprobe -ch 1` 对 `chuangmi.camera.069a01` 读 0 包（15 秒超时），
  该机型没有可用的第二个 media channel。于是改成「同一路，服务端压小」。
- `cameras.low_bandwidth`（迁移 + `PATCH /api/cameras/{id}` 的 `low_bandwidth`）：显式开关；
  `lowBandwidthLane()` 还把所有「没有局域网地址」的相机自动算进这一档。
- 这一档的编码参数：480p / 15 fps / 450 kbps，**软件 x264 ultrafast**——480p 只占几个百分点的一个核，
  而往共享核显上再排第四个任务会和另外三路全尺寸流抢设备（实测 iGPU 排队时整条管道会停）。
- 真正的病根不在带宽，在时间戳：裸 HEVC 没有 PTS，ffmpeg 按 25 fps 记账，相机实际 15 fps 时媒体时间
  只按 0.6 倍走，播二十几秒把缓冲吃光就卡死。实时管道加 `-use_wallclock_as_timestamps 1`，按到达时间打戳。
- 两处配套：hub 的 GOP 缓存与订阅者队列在码流换档（H.265→H.264）时整体作废、从下一个关键帧重来
  （`gopState.codec/broken`、`Subscriber.behind` + `drain()`）；`ev.Reset` 让在看的这条流结束，
  由播放器重连换一条干净的管道，而不是让同一个 ffmpeg 中途换解码器。
- 实测（CDP，单画面与四画面各 120 秒）：单画面 `t` 与墙上时间 1:1（5s→4.07、120s→119.19，丢帧 17）；
  四画面从第 10 秒起 `4/4` 一直到 120 秒，异地那格稳定在 `848×480`。

## 明确不做，或者缓做

| 项 | 理由 |
|---|---|
| 车牌 LPR | 要专门模型与标注，家庭场景里收益远低于成本 |
| 包裹/快递检测 | COCO 没有这个类别，得自己训 |
| 跨镜头 ReID | 特征要跨机位对齐，误报代价高；人脸已经覆盖了「认人」 |
| 规则联动动作（PTZ 预置位、声光、继电器） | 没有统一的硬件抽象，先靠 Webhook 让用户自己接 |
| 公网远程访问（P2P/中继/DDNS） | 涉及基建与安全面，用户现有 VPN/端口映射够用 |
| iOS 客户端 | 安卓先跑通，逻辑复用要等事件页稳定 |
| HomeKit Secure Video | 认证流程与码流约束都不兼容，投入产出比最低 |

## 怎么算做完了

每个版本都过同一道门：`go test -count=1 ./internal/...` 全绿、`check_encoding.py` 零问题、
`build.ps1` + `deploy.py --docker --restart` 后 `/api/version` 正确、README 与
`docs/design-notes.md` 各补一段、打 tag 发 release；涉及客户端的，重出 APK 并在模拟器上
走一遍「通知 → 点开 → 能播 → 返回」。

### v0.35.0 人脸：回扫读录像，不再读缩略图 —— 已完成（2026-12-09）

「回扫历史扫不出人脸」不是检测器不行，是回扫看错了图。

| 问题 | 现象 | 修法 |
|---|---|---|
| 读的是事件缩略图 | `why=too_small side=31`，而同一张脸在录像里 62 px | `ScanEventFaces` 先 `nativeCandidatesWindow` 取原生帧，录像过期才退回缩略图 |
| 两套坐标 | 事件 `detections` 是缩略图像素，原生帧是 2560×1440，真脸全判 `no_person` | `normalizeDets` 先归一化再比；单事件回扫与批量回扫都改 |
| 老录像只记下一个人框 | 桌边那位没人框，脸被门限丢掉 | **只在回扫路径**放宽：检测分 ≥ 0.8 且边长 ≥ `recog_min_px` 就存候选 |

顺带把原生帧的裁剪质量补上：`nativeRegionCandidates` 在人框里裁出原生区域（必要时放大，最多 4×）再检测，`mapFace` 把框与 5 点关键点映射回原生坐标——以前是直接把人框插值放大到 320 px，等于喂假像素给识别器。

聚类接口 `GET /api/faces/clusters?min_size=3&threshold=0.5` 上线但未接界面：19 张未知候选在 0.5 阈值下一组都没有，0.45 凑出的那组是两张 51×68 的糊脸。

实测（同一批老事件）：5943、4777、4726、4729 从「0 张」变成各存 1 张，24 小时回扫 40 个事件新增候选 1 张、库里候选涨到 133。

### v0.35.1 回扫只给每个事件一次机会 —— 已完成（2026-12-09）

- 现象：168 小时全量回扫连跑三轮，每轮都是 `scanned 200 / stored 15`，候选总数不涨。
- 原因一：判断「这个事件扫过了」用的是候选列表，而 `ListFaceCandidates` 的 limit 上限是 200，实际只取到最新 24 条——「已处理」集合被悄悄缩小。
- 原因二：门槛是「有没有候选」，不是「候选够好」，而这批裁剪质量只有 0.3–0.45，下一轮自然又不够格，于是同一批事件每轮重扫一遍，插入又被唯一索引挡掉。
- 修法：`events.face_scan_ms` 记录这一遍看过它（0 = 从没看过），扫过即跳过；`FaceCandidateEventIDs` 一次取全所有够格的候选事件（没有 200 上限）；重扫前先删掉同一事件里低于 0.5 的旧裁剪（已命名的行不动），让新裁剪能落进去。
- 结果：456 个事件扫完，`skipped` 收敛到「nothing left to scan」，候选行 63 → 75，其中质量 ≥ 0.5 的 47 → 58。

### v0.36.0 回扫变成队列：一次只做一件，失败会重来 —— 代码完成，待发布（2026-12-09）

v0.35.1 的「扫过即跳过」修好了一件事，也埋了一个更坏的问题：它把「尝试」记成了「完成」。

- 现象：回扫报告 `scanned 40 / stored 0`，但那些事件在录像里明明有人脸；再点一次，同样的数字，永远不动。
- 原因一（P0）：`SetEventFaceScan` 在取帧**之前**就把 `face_scan_ms` 写了。取帧失败（挂载点掉线、分段已被保留策略删掉）就 `continue`，而下次回扫看到「非零」直接跳过——**失败被永久记成成功**。
- 原因二（P0）：待扫事件靠事件列表分页找（`limit*4`，store 层再夹到 500）。最近一页全扫过之后，更老的事件永远排不上队。
- 原因三（P0）：候选是「先删旧、再写新」。写失败（磁盘满、权限）就两头空——旧候选没了，新候选也没进来。
- 原因四（P0）：合并窗口只比下界（`created_at >= 事件时间-5min`），而历史事件的时间在 3 天前、插入时间在现在——3 天前的脸会并进「今天」那条候选行，`stored` 还不增长。
- 修法：新建 `face_scan_tasks` 表做队列（`pending/running/done/failed`），入队一条 `INSERT OR IGNORE … SELECT` 覆盖整个窗口；消费时按事件时间从新到旧认领，`running` 带 10 分钟租约，失败按 2m/15m/1h 退避重试三次；`face_scan_ms` 只在真的取到帧之后写；候选改成「先写新（文件名带 generation 后缀避开唯一索引）、成功后再清旧」，`created_at` 取事件时间、合并窗口双向；清理一律跳过人工标注与已归属候选。
- 附带：`gorilla/websocket` 升到修复版（GO-2026-6278，弱 PRNG 掩码）；界面加「重试失败项」；返回值从「存了 N 张」变成「看过/新存/合并/挡下/待重试/录像不可读/被中断/队列还剩」。
- 状态：14 个回归测试 + 全量测试通过，**未部署、未打标签**。真机命中率对比与资源隔离留到下一轮。

### v0.36.0 补一轮：回扫有了自己的后台消费者，失败会分类、会重来 —— 代码完成，待发布（2026-12-09，Round 02）

上一轮把回扫改成了队列表，但队列的消费仍然绑在 HTTP 请求上：请求结束，工作就停。这一轮补的是"没人点页面的时候，任务自己往前走"。

- 现象：浏览器关掉之后队列原地不动；2m/15m/1h 三段退避里第三段永远走不到；挂载点掉线一次，那一批录像被判"永久失败"，再也不会被捡回来。
- 根因一（P0）：`ScanNativeFaces` 是唯一消费者，它跟着请求的 `ctx` 走。客户端断开 = 队列冻结。
- 根因二（P0）：`scanMaxAttempts = 3` 但退避数组有三段，认领时 `attempts` 从 1 开始，第 3 次就是终态，`1h` 那一段是死代码——实际只有两次重试。
- 根因三（P0）：`scanFailurePermanent` 把 `os.ErrNotExist` 当永久失败。存储挂载点暂时没挂上，所有录像都被记成"文件没了"。
- 根因四（P1）：`ReleaseFaceScanTask` / `Finish*` 不校验认领者，过期执行者可以覆盖新结果；认领按 `start_ms DESC` 排序，新事件源源不断，老事件永远排不上。
- 根因五（P1）：`DeleteEvent` 只删 `events` 和 `event_faces`，队列行留成孤儿，永远不会被认领。
- 修法：新增 `internal/runtime/face_worker.go`——单实例、有界（每批 3 个）、可暂停/恢复的后台消费者，挂在 `Runtime.Start` 的生命周期上；队列认领带 `claim_token`，所有写回都校验 token；退避改成"4 次执行 / 3 段间隔"，挂载类故障单独走 30 分钟且永不终态；错误按 11 个原因码分类（`mount_missing`、`segment_pending`、`permission`、`io_timeout`、`corrupt`、`retention_deleted`、`cancelled` …）；`DeleteEvent` 级联删队列行；认领改成 `ORDER BY next_try_ms, event_id`，先到期的先做。
- 附带：缩略图改成"临时文件 + 原子重命名"，崩溃不会留下被数据库引用的半张 jpg；队列索引从 `(state)` 换成 `(state, next_try_ms, event_id)`，十万条待办下认领从 14.6 ms/条降到 0.34 ms/条（44×），`next_due` 从 7.6 ms 降到 48 µs（158×）；`GET /api/faces/status` 多了 `queue` 和 `worker` 两段，另有 `POST /api/faces/scan/pause`、`/resume`。
- 状态：498 个测试通过 / 0 失败 / 4 个跳过（缺 ffmpeg 时跳过，装了 ffmpeg 全过）；30 分钟空载长跑完成（RSS 从 63 MiB 回落到 20.6 MiB，无重启、无泄漏）；真机对照、四场景负载、2h/24h 长跑、资源隔离都还没做。
- 后续：本条目描述的功能已随 v0.36.0 发布（见下一条），"未部署、未打标签"已被 v0.36.0 的发布动作取代。

### v0.36.0 已发布：录像先修好，再谈优化（2026-12-10）

Round 04 在本地媒体实验室（MediaMTX + ffmpeg 合成流）里确认了两个 P0，它们决定"有没有录像"，比任何优化都优先：

- **RTSP 一路根本没录像**：拉流用 `-c:v copy` 输出裸 h264/hevc，而这个复用器不写 SPS/PPS（参数集在 SDP 的 extradata 里），录像器每个关键帧都拒绝开段。修法是 `-bsf:v dump_extra=freq=keyframe`。40 秒对照：修复前 0 个分段、18 次参数集错误；修复后 1 个分段、可被 ffprobe 读出 1280x720/hevc。
- **H.264 一路永不解码**：解码器把 `-f hevc` 写死，hevc 解复用器会把 H.264 静默吞掉，既不报错也不出帧；而且 ffmpeg 的 stderr 写进了一个没人读的缓冲区。改成先嗅探首个访问单元再选解复用器，并把 stderr 尾部带进错误里。90 秒对照：修复前两路都是 0 帧；修复后 H.264 158 帧 / HEVC 160 帧，各自出段。
- **一个镜头重连会切断全场录像**：`Recorder.Reset()` 关闭的是所有镜头的当前分段，而每路摄像头的泵在任何一路重连时都会调用它。新增 `ResetLens`，只关自己那一路。
- 顺带补上录像器并发锁（它自己在注释里写着"不支持并发生产者"，却已经有四个调用方）、把刷盘失败记进 `segments.error` 而不是混进关闭原因、把 hub 会话挂到 runtime 的 context 上（之前如果漏一个订阅者，关机会卡在超时）。
- 新增 `GET /api/cameras/health`（每路最后帧时间、是否卡住、首帧耗时、订阅数、丢帧，每镜头分段数与写错误）与 `cmd/kjcover`（只读算覆盖，把空洞归因为"有事件没录像/写失败/已过保留期/无法解释"）。
- 发布与部署：commit `63ce05f`，tag `v0.36.0`，生产 2026-12-10 10:52 升级完成；升级后 3 台摄像头 4 个镜头全部重连，录像按 300 秒正常轮转，数据库就地升级且 `quick_check=ok`，人物库/特征/标注/事件/分段计数与升级前一致。部署镜像的 recipe 已补进仓库（`docker/Dockerfile`、`docker/entrypoint.sh`）。
- 未做：真机带载配对（P95 目标未测）、主辅码流按消费者选择、分段大小上限、"录像优先"队列（录像当前与观众共用同一条订阅者队列）。

### v0.36.1 已发布：给"没有关键帧的流"一个字节上限（2026-12-10）

- **分段会无限增长**：轮转只在关键帧判断，所以一个从不发 IDR 的流会把单个文件一直写到磁盘满。新增 `storage.max_segment_mb`（默认 1024，可 64–16384，`KANJIA_MAX_SEGMENT_MB` 可覆盖），超过阈值立刻关段（原因 `cap`），下一个关键帧开新文件。
- **清理顺序反转**：原先先删文件再删索引行，进程在中间死掉就留下"行在、文件没了"；改为先删行、成功后再删文件。生产实测这台机器上已经积累了 3276 条这样的孤儿行（历史顺序造成），需要在生产跑一次 `ReconcileRecordings`（只删索引，不动文件）。
- **回扫启动可观测**：`face scan: worker started batch=… idle_wake=…` —— 在这之前，"队列空"和"消费者根本没起来"在日志里长得一样。
- 顺手删掉 `writeFrame` 里一段不可达的重复断流判断：它在持锁状态下调用加锁的 `Close`，一旦可达就是死锁。

### v0.36.2 已发布：停录 38 分钟，日志里一个字都没有（2026-12-10）

- **现场**：v0.36.0 上线 13 分钟后，一台双镜头摄像头的两路同时停止录像与运动检测，持续 38 分钟，直到重启。日志里没有 ERROR、没有 WARN、没有重连记录——另一台摄像头全程正常。
- **根因**：Hub 在订阅者队列满时丢一帧，就把该订阅者标成"落后"，之后只给它投关键帧。米家摄像头只在会话建立时发一次 IDR，之后不再自发关键帧；而帧一直在到达，所以"10 秒无帧就重连"的看门狗永不触发。录像和 AI 共用这条订阅者路径，于是一起静默。
- **修复**：新增 `KeyframeAfter`（默认 30 秒）——任何订阅者落后超过 30 秒仍等不到关键帧，就主动重启上游会话，因为**只有重开会话才能让摄像头重新发 IDR**。关键帧到达即清零；继续丢帧不会推迟截止时间，避免持续慢消费者把看门狗饿死。
- **代价与验证**：一次误触发 = 一次会话重启 ≈ 1–3 秒录像缺口，因此门限取 30 秒（实测丢弃后 1 秒内即可恢复）。生产部署后 0 次 `no keyframe since`、0 次 `forcing reconnect`、0 条 `record_gap`，三路录像连续。
- 对照测试：把门限改回 24 小时，`TestStarvedConsumerForcesAReconnect` 在 5 秒处失败；恢复后通过。

### v0.36.3 已发布：看画面的人不再能把整台摄像头拽下去（2026-12-10）

- **风险**：v0.36.2 的关键帧看门狗不区分消费者。一个网络慢的手机打开直播、落在 GOP 中间、迟迟等不到关键帧，30 秒后就会重启整台摄像头的上游会话——那台摄像头的所有镜头一起断录，而触发者只是个看画面的人。v0.36.2 那次 38 分钟停录的触发点是解码器掉队，换成一个观看者掉队，代价一样、收益为零。
- **修法**：hub.Kind 区分录像（KindRecord，默认，仍受看门狗保护）与观看（KindViewer，HLS / RTSP 转发 / WHEP / 浏览器直播）。观看路径改用 SubscribeViewer，落后不再重启上游，由订阅者自身或客户端重连恢复。去掉类型过滤后 TestViewerStarvationNeverRestartsTheCamera 立即失败（upstream opened 2 times, want 1）。
- **重连计时换口径**：旧口径看"录像字节是否停止增长"，而字节只在分段闭合时变化，于是 20 次重连报出 0.02 秒。新口径按会话代次记 down_ms（上一代最后一帧 → 本代会话建立）与 first_frame_ms（会话建立 → 本代第一帧），20 次实测 566–620 ms + 5.7 s ≈ **6.3 秒真实断流**，并打出 media recovered 一行。
- **可观测**：新增 kanjia_hub_keyframe_age_seconds、record_consumers、viewers、viewers_stalled、down_ms、kanjia_recorder_waiting_keyframe、kanjia_recorder_segment_errors_total；/api/cameras/health 同步补齐，"在线但没在录"可以被看见。
- **部署校验**：新增 scripts/deploy_guard.py（pre 11 项 / post 16 项），把"是否出现 first administrator created"这种空库信号变成硬检查。生产实跑 pre 11 PASS、post 16 PASS。
- **索引对账结论**：Round-05 报告写的"3276 条指向缺失文件"是统计错误（多天索引行 vs 单天文件数）。只读对账：10028 行 / 10031 文件 / 缺失 0，多出来的 3 个是正在写的分段。没有执行任何删除或修改。
- 未做：观看者隔离的生产复现样本、主辅码流分离、生产带载与 24 小时长跑。

### v0.36.4 已发布：掉队的观看者从缓存恢复，开 GOP 起播不再花屏（2026-12-10）

Round 07 把"每轮主动巡检生产"写成了固定规则（AGENTS 第四节），然后照着它去看了一趟真实运行，两件事立刻暴露出来。

- **观看者掉队 = 永久黑屏**：v0.36.3 为了不让观看者重启摄像头，把它从关键帧看门狗里摘掉了，但没给它任何本地恢复手段。米家摄像头只在会话建立时发一个 IDR，之后可能几小时不发，于是观看者卡住 → 播放器重连 → 又卡住。修法是 `ViewerReseedAfter`（默认 2 秒）：掉队超过这个时间，Hub 把缓存 GOP（每镜头 16 MiB）重放进该订阅者队列，等价于播放器重连后拿到的东西，**完全不碰摄像头会话**，所以不会造成录像缺口；GOP 装不进队列就断开这个订阅者，让播放器重连并从同一份缓存播种。
- **点开实时预览先花一秒**：生产 6 小时里 24 次 `[hevc] Could not find ref with POC`。HEVC 开 GOP 的关键帧是 CRA，从 CRA 接入时紧随其后的 RASL 前导图像引用了接入点之前的帧，解码器拿不到，于是报错并输出错图直到下一个 IDR。修法是 `media.IsOpenGOPStart` + `media.IsRASL`，在起播点与掉帧后重对齐时丢弃 NAL 8/9——**包括缓冲区里已攒着的那批帧**。第一次只改了循环没改缓冲区，实验立刻显示还剩 4 次错误；两处都改后为 0。本地 A/B：POC 错误 4 → 0，10 秒送达字节 1.44 MB → 4.06 MB。
- **FFmpeg 终于能对上号**：v0.36.3 生产上 9 个 ffmpeg 进程，日志里一个字都没有。补上 `live: session start/end`（codec/rate/height/preset/lane + 结束原因与时长）与 `FirstKeyMS`（本代从会话建立到**可解码关键帧**的耗时，区分"链路回来了"和"画面回来了"）。顺带确认那 6 个实时转码就是 6 个真实观看会话，不是泄漏。
- **部署校验逐镜头化**：`deploy_guard.py` 的 `pre` 增加"回滚镜像是否还在本地"、`post` 增加逐镜头 `is recording` 与二进制 sha256 核对，避免"全站最新分段正常、某个镜头已停录"这种假通过。
- **本地资源真的限住了**：`medialab.py` 给每个容器加 `--cpus/--memory/--pids-limit` 与日志轮转，`bench` 输出峰值摘要（此前只报均值）。
- **巡检发现但本轮未修**：一台米家摄像头 16:03–16:07 静默停录 3.7 分钟（两路缺口 221.6 s / 232.1 s，6 次重连才恢复）；PTZ 接口 6.2 秒后 500；`record_gap` 告警在录像恢复后仍以旧时间戳连续触发。三条都进了 `docs/audits/AUDIT-ROUND-07.md`，没有为了报告好看而删。
- 发布与部署：commit `7eb47cc`，tag `v0.36.4`，2026-12-10 16:31 一次计划内重启；`deploy_guard` pre 12 PASS / post 20 PASS。

### v0.36.5 / v0.36.6 已发布：先让告警说真话，再让观看者别把解码器拽倒（2026-12-10）

Round 08 只做四件事，全部来自上一轮巡检留下的证据，没有一件是"顺手重构"。

- **告警说"23 分 57 秒没有录像"，而录像 12 分钟前就在写了**：`record_gap` 唯一依据是 `SELECT MAX(end_ms) FROM segments WHERE lens_id=?`。分段 300 秒一段，正在写的这段还没进索引，所以只要一段没关，告警就永远拿上一段的结束时间算，越算越旧；生产上 6 轮 × 3 镜头、16:19–16:27 连续触发，引用的却是 16:03:37。修法有三条：Recorder 记录 `last_write_ms`（每次成功写帧后更新），告警把"正在写"当作健康证据；恢复需要连续两个评估周期；读到的时间往回跳超过 15 分钟就忽略该读并记 `alerts: segment end went backwards`。修复前把 `writing` 强制为 false，测试立刻复现出与生产一模一样的文案。
- **"媒体恢复了 71 秒"和"录像断了 221 秒"是两件事**：每次会话建立都会把 `lastFrame` 重置为当前时间，于是六次失败重连只留下 71 秒；而录像要等一个可用关键帧才能开新段，这才是 221 秒。新增 `outage_ms`（起点是最后一帧真实媒体，不被重试覆盖），与 `first_frame_ms`、`first_key_ms` 并列输出。没有编造逐次拨号耗时——SDK 不返回，如实写进未验证项。
- **正在跑的解码器不能倒带**：v0.36.4 的 GOP 缓存重放对播放器有效，对 ffmpeg 管道却是灾难——把 GOP 倒灌进一个已经在解码的进程，实验室立刻出现 `Duplicate POC in a sequence`。新增 `SubscribeViewerNoReseed`，实时预览 / HLS / WHEP / RTSP 四个把帧交给 ffmpeg 的路径改为"掉队就等下一个关键帧"，录像路径语义不变。
- **开 GOP 的起播点不止一个**：`raslFilter` 现在在任意随机接入点武装（不再只在会话第一帧），丢弃 RASL/RADL 直到出现只引用本 GOP 的帧；实验室 10 秒开 GOP、连续 3 个会话 POC 告警 0 条、重复 POC 0 条。首次会话仍偶发 4 条，登记 KJ-R08-001，没有假装已解决。
- **入口脚本不再假称降了优先级**：coreutils 的 `nice` 打印 `cannot set niceness` 却仍然退出 0，旧探测因此永远通过。改成看输出，`-version` 干净输出、不启动守护进程（KJ-R07-010）。
- **一个跑了 3 天的游离容器**：巡检 `docker ps -a` 发现 `distracted_nobel`（`kanjia:latest`，v0.27.3）在生产运行，根因是 Round 06 的入口脚本不转发参数——一个挂起的诊断 `docker run … sh -c 'dd …'` 被改写成"启动守护进程"。容器内库仅 249 kB，未触碰真实数据，已删除（KJ-R08-002）。
- 发布与部署：commit `451ba09`（四类修复）→ tag `v0.36.5`；`2e03868`（入口脚本）+ `aa1b6eb`（发布说明）→ tag `v0.36.6`；2026-12-10 19:32:55 一次计划内重启部署 v0.36.6，`deploy_guard` pre 12 PASS / post 20 PASS，restarts 0。
- 未完成：24 小时连续运行（部署后仅 7 分钟，标 INCOMPLETE）；生产端真实观看者隔离（无管理员会话，不绕过认证）；逐次拨号计时（SDK 无数据）。

### v0.36.7 已发布：掉队的观看者会有人管，停录 45 秒就会报警（2026-12-10）

Round 09 把上一轮"做到了但没做完"的三件事收口，并且把一条"偶发"改写成确定现象。

- **"等下一个关键帧"不能是无限期**：v0.36.6 禁止给运行中的解码器倒带之后，掉队观看者只剩等待。米家摄像头一个会话通常只发一次 IDR，所以这个等可能等到会话结束——服务端既不重播也不关闭，请求挂着零字节。浏览器有 12 秒看门狗所以网页看起来正常，ffmpeg / RTSP 转发 / 第三方播放器就是真黑屏。新增 `Options.ViewerKeyframeWait`（默认 15 秒，负数关闭），到期关闭订阅者并带 `ErrViewerStarved`，会话结束原因多一个 `starved`，指标 `kanjia_hub_viewers_expired`。只作用于观看者，录制消费者不受影响。
- **停录检测不再依赖索引的 15 分钟**：一段 300 秒，索引只在闭合时更新，所以短于十五分钟的真实停录必然漏报——生产那次停了 3 分 41 秒，一条告警都没有。录像器新增 `last_video_ms`（只有视频帧更新，音频继续到达不算），连续录像镜头 45 秒没有视频帧就告警，文案改成"没有写入画面"；motion 镜头不受这条约束，恢复仍需两个健康周期。设计上限约 105 秒（45 秒门限 + 1 分钟 tick），不是实测值。
- **退避只涨不落**：MISS 内层把退避涨到 30 秒后再也不复位，一次长故障之后每次抖动都要等半分钟；同一台摄像头的多个镜头还会同时重连。现在一次会话送过媒体或撑过 10 秒就复位退避，退避带 ±20% 抖动，`miss: connected` 记 `dial_ms`，断开记 `attempt/lived_ms/frames/retry_in`。部署后生产日志已出现 `dial_ms=297/405`。
- **开 GOP 起播的 4 条 POC 是确定的，不是偶发**：20/20 次会话、每次正好 4 条。逐帧 NAL 诊断显示 CRA 之后的前导图像是 **TRAIL_N（type 0）**，不是 RASL（type 8），按类型过滤看不到它们。正确修法要解析 slice header 的 POC，本轮不做，登记 KJ-R09-001 并给出方案。顺带修掉一个真 bug：起播缓冲区里"关键帧之前"的帧会解除过滤器武装，现在起播在开 GOP 点上整段丢弃。
- **部署守卫会看游离实例**：`deploy_guard.py` 列出所有镜像名含 kanjia 或命令行含 kanjiad 的在跑容器，除 compose 管理的那个之外一律 FAIL——名字不可靠，上次那个跑了三天的实例叫 `distracted_nobel`。
- 发布与部署：commit `7ee1d0e` → tag `v0.36.7`；2026-12-10 22:33:20 一次计划内重启，`deploy_guard` pre 13 PASS / post 20 PASS，restarts 0，0 ERROR。
- 未完成：24 小时同实例运行（最长 82 分钟，INCOMPLETE）；浏览器播放与 ffprobe 抽样（NOT RUN）；共享编码原型与主辅码流；AI 与录像的代码级隔离（只给结论：AI 属 `KindRecord`，掉队会触发上游重连）。
- **本轮更正（Round 10）**：上一条"AI 掉队会触发上游重连"是**错的**，已由冻结解码器 90 秒的实验证伪（`decode.go:182` 入队非阻塞，录像不受影响）——见 AUDIT-ROUND-10 的 D1 与 KJ-R09-003（DISPROVED）。同样，"停录 45 秒就会报警"应读作"45 秒门限 + 60 秒 tick，实测 80.2 秒"。

### v0.36.8 已发布：让画面能起来，再谈省多少 CPU（2026-12-11）

Round 10 的四个改动都是"原来根本不通"或"原来白等"这类问题，加一个默认关闭的共享编码原型。

- **关键帧间隔 10 秒的摄像头永远连不上**（KJ-R10-001）：会话开始时把"最后收帧时间"写成会话开始时间（为事故计时用），于是"本会话一帧都没收到"的分支永远走不到，10 秒卡死判据从会话开始算——正好卡在第一个 IDR 该到的时刻。实验室里 10 秒 GOP 的 H.264 镜头连了 11 次没进过画面，2 秒 GOP 一切正常。新增 `delivered` 标志，首帧之前给 3 倍宽限。
- **实时转码可能一帧都不解**（KJ-R10-002）：`-fflags nobuffer` 关掉探测缓冲，从文件读 20 帧实测得到 **0 字节**，还给每次起播多添 4 条缺失参考帧错误。删掉后首字节从 2.5–3.3 秒降到 1.7–2.0 秒。
- **开 GOP 的 4 条 POC 错误，归因改了**：不是"必须按 POC 过滤 RASL"。连续解码 0 条，从 CRA 起播 0 条，只有 `nobuffer` 单独就 4 条；而 Round 08/09 的 RASL 过滤器同样 4 条、还多丢了能用的画面——过滤器和它的两个测试一起删了。诚实结论：H.264 与 IDR 起播 0 条，无 IDR 的开 GOP 流每个会话 4 条、画面可用。
- **AI 与录像的耦合是假的**（KJ-R09-003 证伪）：冻结全部运动解码器 90 秒，录像继续写 4 段，上游零重连。入队是 `select` + `default`，不阻塞。所以不做 `KindAI` 拆分。
- **删除摄像头会收尾它的告警**（KJ-R09-002）：`alerts.resolved_note` + `ResolveAlertsForSubject`，`camera_offline` 与各镜头 `record_gap` 以 `subject_deleted` 收尾，UPDATE 不 DELETE，历史保留。生产那条孤儿告警行没有动。
- **MISS 的"稳定"不再是一帧就够**：改为 30 个视频帧且存活 ≥2 秒，音频不算；`incident_attempt` 与退避阶段分开计数，复位不会清掉事故累计。
- **共享转码原型（默认关闭）**：`internal/livetx` 一个编码器带多个观看者，迟到者拿初始化段 + 最近一个完整分片，慢观看者丢到最新分片不阻塞，最后一个走了 5 秒后回收，生产者异常退出让所有客户端拿到 `ErrProducerClosed`。配对实测：2 观看者 −31%、3 观看者 **−52%**（135.69% → 64.90%），单观看者反而 +43%——那一跑是冷启动，没做冷热分离，不下结论。
- 巡检与验收：生产 `/proc` 计数 10 个 ffmpeg / 7 个 x264；部署守卫 pre 13 PASS / post 20 PASS；6 段录像 6/6 解码成功，4/6 有 dts 非单调警告（KJ-R10-003）；摄像头侧告警延迟实测 80.2 秒。
- 未完成：观看者端到端恢复（NOT RUN）、24 小时同实例运行（INCOMPLETE）、race 与 govulncheck（NOT RUN）、桌面播放器抽检（NOT RUN）。

### v0.36.9 已发布：两条实时通路都有下界，共享编码器带上声音（2026-12-11）

Round 11 把三件"上一轮只做到一半"的事收口，每一件都先拿到失败证据再动手。

- **服务端终于会给观看者一个下界（KJ-R11-001）**：上一版的 `ViewerKeyframeWait` 只作用于 hub 队列，而 `live.go` 的 `videoSink` 自己吞掉背压并跳到下一个关键帧——hub 看不到丢弃，`behindSince` 永不置位，15 秒界对 ffmpeg 消费者从未生效。冻结观看者进程实测：修复前 40 秒响应仍开着、字节 0；现在 **16.13 秒**以 `reason=starved` 结束。坑在于必须 `cancel()` 之后再返回，否则延迟的 `cmd.Wait()` 会等一个不读数据的 ffmpeg，日志打了 40 秒响应才关。
- **共享路径也没有下界（KJ-R11-002）**：`io.Copy` 换成 `copyBoundedWithin`（32 KB 分块 + 15 秒界）。杀死共享编码器时两个观看者 **0.22 秒**内同时拿到 EOF，新观看者由新生产者（pid 302→400）在 1.25 秒内起播。socket 级慢消费在回环环境里测不出来（内核缓冲吃下 9–12 MB），所以单观看者卡死只能靠单元测试 `live_shared_stall_test.go` 证明——这是仪器局限，写进报告而不是掩盖。
- **共享编码器会说真话（KJ-R11-004/007）**：`Spawn` 返回"这个编码器真的带音频"，`Client.Audio(ctx)` 在首字节前回答，`-map 0:v:0 -map 1:a:0 -c:a aac …` 或 `-an`。启动日志不再谎称 "video only"。真实 Chrome 在共享路径上 `readyState 4`、进度 2.90→6.92；但合成流没有音轨，所以"带音频"仍是客户端工程级 PASS、端到端 NOT VERIFIED。
- **`-race` 揪出一个顺序缺陷（KJ-R11-003）**：生产者启动失败时先 `close(spawned)` 再 `stop()`，等待者读到 `err=nil` 就把"没有声音"当成事实。现在失败客户端先、释放等待者后。
- **DTS 警告是探针造成的，不是录像器（KJ-R10-003 改判）**：12 段生产录像 `dts_dup/dts_back/pts_lt_dts` 全 0、60 帧精确解码；`r_frame_rate=20/1` 而帧按到达时间戳约 14.88 fps 到达，`-f null` 按 20 fps 重缩放把 DTS 挤在一起。同一文件 `-c copy -video_track_timescale 90000` 导出 **0 警告**。以后判断录像质量只用 `-c copy` / `framemd5`，不再用 `-f null`。
- **数进程的老坑（KJ-R11-005）**：镜像内没有 `ps`，但自己的 `/proc` 扫描脚本命令行里含 `ffmpeg`，会被算成一个进程——Round 10 的"10 个 ffmpeg、7 个 libx264"就是这么来的。正确做法是只认第一 argv 恰为 `ffmpeg` 的进程；无观看者时基线是 3 个动作解码器。
- **共享转码仍默认关闭（KJ-R11-006）**：冷/热分离后，三观看者共享一个编码器 **−64.1%**（59.26% vs 164.98%，x264 数 1 vs 3），两观看者 +5.7%，单观看者 **+21.1%**。单用户场景更贵这一条没有解决，所以 `stream.shared_transcode` 保持 `false`。
- 覆盖与巡检：v0.36.8 的 8 小时 46 分窗口里，`14e50f073c83a0d2#1` **100.0%**、`#2` **99.9%**、`4f83d53103567a43#1` **100.0%**（各 106 段、0 写入错误、最长缺口 2–5 秒）；升级前 7 小时 8 分钟 `level=ERROR` 0 条，唯一一次上游中断在 1.3 秒内自愈且 `attempt=0 / incident_attempt=1` 均正确。
- 发布与部署：commit `ba9c374` → tag `v0.36.9`，2026-12-11 09:51:46 一次计划内升级，`deploy_guard` pre 13 PASS / post 20 PASS，restarts 0，0 ERROR；二进制 sha256 `26423de0…`（Release 资产）与镜像内 `baa46646…`（相差 192 字节，因为 `.dockerignore` 排除 `.git`，镜像构建没有 VCS stamp）。
- 未完成：record_gap 端到端（NOT RUN，没有安全的注入缝）、浏览器视角的完整恢复链、"带音频"端到端、主辅码流原型、24 小时长跑。

### v0.36.10 已发布：界面说真话，空的一天不再报错（2026-12-11）

Round 12 的主题从“媒体管线再优化”转成“用户看到的到底是不是真的”：先建 UI/UX 审计体系，再把截图里能证明的问题改掉，同时把两条反复讨论的链路第一次端到端跑通。

- **停录在概览就能看见（KJ-UI-R12-012）**：此前告警只存在于设置·维护的第五张卡片里，概览、实时、回放全都不体现“摄像头在线但没有在录”。概览新增红/黄横幅（停录/离线），录像列直接读 `/api/cameras/health` 的 `last_write_ms`，90 秒没有写入就显示“未写入”。
- **登录失败不再说“登录已失效”（KJ-UI-R12-001）**：`api.js` 把所有 401 统一改写成会话过期，第一次输错密码也这么说。现在只有请求确实带了旧令牌才按过期处理。
- **新账号不再进到一个处处 403 的空壳（KJ-UI-R12-015）**：`must_change_password` 时先给改密表单，改完再进主界面。权限链路上还顺带确认：无令牌 401、只读账号 200、删号后旧令牌立即 401。
- **没有录像的一天不再是 500（KJ-R12-001）**：`/api/thumbs/strip` 把“这段抽不到帧”当错误，回放页控制台一片红。现在返回同尺寸空白图并记住这个日期两分钟，不再为不存在画面起十二次 ffmpeg。
- **运动区域预览一直是 401（KJ-UI-R12-014）**：三处调用把时间戳塞进 `t=`，与媒体令牌参数同名，Go 侧取到时间戳。改用 `ts=`。这类“参数名撞车”只有真实打开页面才会发现。
- **事件实时到达、媒体健康有入口（KJ-UI-R12-019/020）**：事件页接 SSE（筛选时不打扰手动结果），运维新增“媒体状态”标签展示每镜头写入/关键帧/丢帧/观看者/上游。
- **record_gap 第一次端到端验收（KJ-R07-009）**：用 `//go:build teststall` 的停录注入（发布构建有测试守着 `stallHook == nil`）让 HEVC 镜头停写 180 秒：**57 秒**告警、恢复写入后 **86 秒**解除、索引空洞 181 秒，同机另一镜头 `last_write_ms` 持续前进、完全不受影响。
- **观看者恢复两条路径都实测（KJ-R07-001）**：真实 Chrome 里冻结观看者，服务端 16.13 秒以 `reason=starved` 结束，重连后 `currentTime` 继续走；共享生产者被 kill -9 时两个观看者 3.21 秒同时 EOF，新生产者 1.3 秒起播，浏览器里只影响那一路。
- **共享转码同机配对数据（默认仍关闭）**：2 观看者 112.2% → 58.3%（−48%），3 观看者 153.7% → 59.7%（−61%），单观看者 52.3% → 55.9%（在采样波动内）；冷启动首字节 510 ms。
- **RTSP 永远没有声音（KJ-R12-002）**：拉流命令带 `-an`，录像里的 opus 轨 0 个包。设置页已注明“RTSP 摄像头只取画面”，真正的音频直通登记为后续工作。
- 发布与部署：commit `62f620b` → tag `v0.36.10`，2026-12-11 13:13:28 一次计划内升级，`deploy_guard` pre 13 PASS / post 21 PASS（`post` 需带 `--baseline` 指向本地 pre 输出），restarts 0，0 ERROR。
- 未完成：导出进度/取消（KJ-UI-R12-018）、RTSP 主辅码流原型、共享音频端到端（实验室源无音轨）、WCAG 自动化审计、生产界面截图（红线）。
