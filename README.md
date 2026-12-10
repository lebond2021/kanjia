# kanjia（看家）

自建小米摄像头 NVR：**一个进程、一个二进制**，替掉 `go2rtc + Frigate + micam 录像` 三件套。

- **取流**：直接绑定小米官方 `libmiot_camera_lite`（cgo）。一条会话带多通道，CW500 双摄两路同时在线，上游会话数是 go2rtc/Frigate 的一半。
- **录像**：自研 fMP4 分段器，关键帧对齐、断电可播、逐段索引、精确 seek；回放走 HTTP Range，不转码。
- **检测**：16×16 格均值差运动检测 + YOLO ONNX（CPU）+ YuNet/SFace 人脸识别，全部在本机跑。
- **对外**：Web UI、MQTT（Home Assistant 自动发现）、Webhook（HMAC-SHA256）、SMTP 邮件、只读共享看板、API 密钥。

MIT，见 `LICENSE`；第三方与参考项目见 `NOTICES.md`。

## 功能

| 模块 | 能做什么 |
|---|---|
| 实时 | 多路 MSE 直播（默认 720p H.264，1.2 Mbps）、切页不断流、全屏监看（四宫格/轮播）、HLS、RTSP（TCP interleaved）、原画 HEVC 直通 |
| 回放 | 时间轴 + 段列表 + 检测索引（5 分钟分桶密度条，按类型筛，`n`/`p` 跳上一条）；区间无损导出；**多镜头同步**：一条时钟驱动最多 4 路，没录像的镜头会明确标注 |
| 录制 | 原码流直存不转码；连续录制或「有动静才录」（内存前摇 6 秒、静止 20 秒收尾，静止时盘上不落空段）；老录像可归档到第二块盘/网络挂载；按类型保留与容量上限 |
| 事件 | 运动 / person / vehicle / pet / 越线 / 停留事件、带框缩略图、pre/post 切片、批量删除、已处理标记；按人名 / 规则名 / 镜头名搜索，按人筛选，只看有切片，显示真实总数 |
| 检测 | 运动与 AI 各自「镜头 → 相机 → 全局」三层三态开关；16×16 检测网格 + 8×8 排除区（在真实画面上涂选）；固定目标抑制；运动门控；按类型阈值；目标跟踪（每个对象一个 `track_id`，只上报连续两帧都存在的目标）；兴趣区 / 越线 / 停留三类区域规则 |
| 人脸 | 人物库、从已识别的候选脸里挑选录入、按人通知、试照片识别；模型与特征都只在本机 |
| 通知 | MQTT / Webhook / 邮件，按类型、分数、静默时段、冷却、指定人过滤；手机推送 ntfy / Telegram |
| 告警 | 相机离线、录像中断、磁盘水位、SMART 报故障四条硬信号，折叠计数 + 确认 + 自动解除，不受事件过滤与静默时段限制 |
| 安全 | 登录限流、两步验证（TOTP）、多账号与只读角色、登录设备列表与单会话吊销、API 密钥与只读看板 |
| 共享 | 免登录看板（只读、可换链、可停用/过期；宫格/四宫格/轮播/全屏）、`kj_…` API 密钥（read/write scope） |
| 运维 | 分时段计划、按类型保留、备份/恢复、诊断包（自动脱敏）、录像索引对账、切片补齐、存储巡检、审计日志（谁改过什么）、磁盘 SMART 健康、`/metrics` 指标 |
| 云台 | 预置位 / 校准 / 移动追踪（MIoT spec RPC）；方向盘与方向键（走 MISS 会话，`source: miss` 时可用） |
| 客户端 | 安卓 APK（手机 / 安卓 TV）：自动扫局域网找服务端、账号登录、2×2 四宫格直播、遥控器操作；只读，不带管理 |

## 快速开始

构建（开发机 Windows，需要 Docker，宿主不用装 Go）：

```powershell
.\scripts\go.ps1 build ./...        # 编译
.\scripts\go.ps1 test ./...         # 单元测试
.\scripts\build.ps1                 # 产出 dist/kanjiad-linux-amd64
```

部署有两种方式，二选一：

```powershell
# A. systemd（裸机）
py -3 .\scripts\deploy.py --password <ssh密码> --service

# B. Docker Compose（飞牛 fnOS / 任何装了 Docker 的机器）
py -3 .\scripts\deploy.py --password <ssh密码> --docker
```

Docker 方式只把二进制放进镜像，`data/`、`models/`、`lib/` 与 `config.yaml` 仍留
在磁盘上、按原绝对路径挂回去，所以两种方式共用同一份数据目录，可以来回切换。
细节见 [docs/docker.md](docs/docker.md)；裸机安装见 [docs/install.md](docs/install.md)。

首次启动会在数据目录生成 `initial-admin.txt`（0600），日志里也打印一次初始口令；登录后请立刻改密并删掉该文件。

## 接入摄像头（米家 / RTSP / ONVIF）

三种来源共用同一套镜头模型：一个相机 → 若干通道（镜头），每个镜头有自己的录制、检测、排除区与区域规则。

- **米家**：填设备 DID，走 MIoT 直连，不需要额外配置。
- **从小米账户挑选**：账户已登录时，把该账户下的摄像头列成一张表，勾选即可添加，并逐台决定「录制 + 检测」还是「只看实时」。
- **RTSP**：任何能给出 RTSP 地址的摄像头（海康、大华、TP-Link、Frigate 转发，甚至本机回放服务）。地址里可以带用户名口令。
- **ONVIF**：先在局域网里搜索，再向设备取流地址。

添加时服务端会先用 ffprobe 探测一次，连不上就直接报错、不会写库：

```bash
curl -X POST http://HOST:8600/api/cameras \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"门口","source":"rtsp","host":"rtsp://user:PW@192.168.1.64:554/stream1","quality":3}'
# → 201 {"camera":{…},"stream":{"codec":"hevc","width":2560,"height":1440,"fps":25}}
```

ONVIF 设备先发现、再取流：

```bash
curl "http://HOST:8600/api/onvif/discover?timeout=3" -H "Authorization: Bearer $TOKEN"
# → {"devices":[{"xaddr":"http://192.168.1.64/onvif/device_service","name":"…","hardware":"…"}]}

curl -X POST http://HOST:8600/api/onvif/stream -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"xaddr":"http://192.168.1.64/onvif/device_service","username":"admin","password":"PW"}'
# → {"uri":"rtsp://192.168.1.64:554/Streaming/Channels/101"}
```

RTSP 源不解码、不转码：`ffmpeg -c:v copy` 把原码流按访问单元切开，直接进录制与检测管线；H.264 与 H.265 都支持，参数集（SPS/PPS/VPS）随关键帧一起落盘。网页里「相机 → 添加相机 → 接入方式」选 RTSP 就能填地址，旁边的「搜索局域网 ONVIF 设备」会列出网段内的设备，点一下自动填好地址。

### 从小米账户添加摄像头

小米账户登录之后（设置 → 小米账户 → 扫码登录），点「从账户添加摄像头」会列出该账户下所有设备，只显示摄像头（插线板、电视盒子、灯泡这些不会混进来）；已经在列表里的设备会标「已添加」并禁用勾选。

每台可以选两种用途：

| 加入方式 | 录像 | 检测（运动网格 + AI） | 用在哪 |
|---|---|---|---|
| 录制 + 检测 | 写盘，按段保留 | 跑 | 门口、院子这类要回看要告警的 |
| 只看实时 | — | — | 只是偶尔看一眼的画面，不占盘、不推理 |

两个端点也可以直接用：

```bash
curl "http://HOST:8600/api/xiaomi/devices" -H "Authorization: Bearer $TOKEN"
# → {"ok":true,"count":5,"devices":[{"did":"1036357973","name":"小米智能摄像机2 云台版",
#     "model":"chuangmi.camera.039a01","online":true,"camera":true,"added":true,"camera_id":"14e50f073c83a0d2"}, …]}

curl -X POST http://HOST:8600/api/cameras/import -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"items":[{"did":"1149635697","name":"阳台","mode":"live"},
                {"did":"1154314579","name":"门口","mode":"record"}]}'
# → 201 {"ok":true,"count":2,"skipped":[],"added":[{"camera_id":"…","lens_id":"…","did":"…","mode":"live"}, …]}
```

`mode` 省略时按 `record` 处理；`skipped` 里是已经有同 DID 相机的项（重复导入不会产生第二台）。一次最多 8 台，多了会 400——批量导入是给人勾选用的，不是给脚本灌库用的。「只看实时」建出来的镜头是 `record=false, detect=false`：不录像，也不进运动网格与 AI 推理，只在实时页出画面。

### 相机在别的网络（异地）

小米摄像头有两种连法：本机和相机在同一个局域网时直连（P2P），或者由米家 App 走小米云。本项目只做前一种——`libmiio` 是局域网客户端，连接时必须给一个能路由到的 IP。

所以一台在异地异网的相机可以加进列表、可以设成「只看实时」，但永远出不了画面：

```text
level=WARN msg="upstream needs a config change" camera=806888cf6fd24e07
  err="upstream cannot recover without a config change: miot: camera has no local ip, it is on another network"
```

云端对这类相机不下发 `localip`，本机没有地址可连；告警会写「没有局域网地址，本机连不上（可能在别的网络）」，实时页那一路显示「这台相机在别的网络」，相机列表上标「异地」。这类相机重试没有意义，所以首次记一条日志、之后退避到 2 分钟一次，不再刷屏。

**做不到「302 到米家」**：小米没有公开的云端取流地址，`libmiio` 里也没有 relay/cloud 入口，浏览器拿不到一个能直接播的 URL。米家 App 能看，是因为它自己走小米云的私有协议。

真要在这台机器上看，有三条路：

| 办法 | 怎么做 | 代价 |
| --- | --- | --- |
| 子网路由 | 用 WireGuard / Tailscale 把对方网段接到本机，再把相机地址写对：`PATCH /api/cameras/{id}` 带 `{"host":"10.8.0.12"}`，然后 `POST /api/cameras/reload` | 两端都要有 VPN，带宽受上行限制 |
| 换 RTSP 相机 | 在那个站点放一台支持 RTSP 的相机，按上面的 RTSP 方式接入 | 要买设备，但最省心 |
| 只用米家 | 这台机器上把它当「只看实时」挂着，需要时打开米家 App | 没有录像、没有事件 |

「只看实时」的异地相机不占资源：`record=false, detect=false`，不解码、不推理、不写盘，只是列表里的一条记录。

## 取流引擎：miotlib 还是 miss

米家相机有两条本地取流路子，本项目两条都实现了：

| 引擎 | 怎么走 | 能做什么 | 缺什么 |
| --- | --- | --- | --- |
| `miotlib`（默认） | MIoT spec 的 `get_stream_address` 拿到局域网地址，再走库的 P2P | 画面、录像、声音、AI | 电机通道没暴露（方向盘用不了） |
| `miss` | 自建 CS2 / TUTK 会话（客户端层取自 go2rtc 的 `pkg/xiaomi`） | 上面全部，外加电机通道 | 要小米账号会话（`pass_token`） |

用哪条由相机上的 `source` 决定：

```bash
# 换成 MISS 引擎（能控云台）
curl -X PATCH http://HOST:8600/api/cameras/4f83d53103567a43 \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"source":"miss"}'
```

`source` 决定整条上游栈，改完这一台相机会被重建（`RestartCamera`），不用重启服务。`auto` 平时走 miotlib，只有相机没有局域网地址时改走 MISS（见下面「没有局域网地址的相机」）；`miotlib` 无论如何都走 miotlib。

MISS 会自己退回 miotlib：只有「一帧都没拿到且确实报错」才回落（日志 `miss: no frames, falling back to the miot library`）。网络里 MISS 被挡也不至于黑屏。

### 异地相机：`transport` 决定走哪条网

MISS 客户端默认「先局域网、连不上再走小米云」：局域网握手 500 ms 超时后自动切 P2P 打洞或云中继。相机不在同一网段、或者想固定路径时，用 `transport` 钉住：

| 值 | 行为 |
| --- | --- |
| `auto`（默认） | 先局域网，失败再走云 |
| `lan` | 只走局域网，连不上就报错（排查用） |
| `wan` | 直接走云（P2P 打洞或中继），不试局域网 |

```bash
curl -X PATCH http://HOST:8600/api/cameras/14e50f073c83a0d2 \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"transport":"wan"}'
```

改完同样会重建这一台相机。连上后日志写明实际走的哪条路：

```
msg="miss: connected" lens=... via=cs2+tcp transport=auto
msg="miss: connected" lens=... via=cs2+p2p transport=wan
```

`cs2+tcp` / `cs2+udp` 是局域网，`cs2+p2p` / `cs2+relay` 是外网（打洞 / 中继）。相机列表里 `transport: wan` 的会带一个「外网」标记。

### 没有局域网地址的相机

从「小米账户」导进来的相机，如果它在别的网络，云端给的就是一个异地网段（或干脆是空地址）。这种相机 `source: auto` 会直接走 MISS：miotlib 拿不到能用的地址，只会报 `miot: camera has no local ip` 然后停在那儿，而 MISS 能靠云中继把流拉回来。

```
msg="miss: camera has no lan address, using the cloud path" camera=452e50038cb68949
msg="miss: connected" lens=452e50038cb68949#1 quality=hd via=cs2+p2p transport=wan
```

`transport` 这时会被抬成 `wan`（没有地址可试局域网）。实时页照常出图，只是第一帧要等云端把中继建起来：快的时候两三秒，慢的时候一分钟上下。播放器对「一个字节都还没到」的流放宽到 45 秒才重试，已经在出数据的流仍是 12 秒没进展就重连；真的等不到时磁贴会写「这台相机在别的网络」，而不是空转。

### 省流档（窄链路的小画面）

一台 1440p 的相机挂在中继后面，原始码流可能比链路还宽：能连上，但看两秒停三秒。这种相机开「省流档」——向相机要它自己的小码流，并在服务端压到 480p / 15 fps：

```bash
curl -X PATCH http://HOST:8600/api/cameras/452e50038cb68949 \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"low_bandwidth": true}'
```

没有局域网地址的相机自动算在这一档里，不用勾。开关只影响下一个观众，不必重建相机会话（`GET /api/live` 会带 `X-Live-Lane: low`，播放器据此把「还没出数据」的耐心放到 45 秒、把中途卡住的判定放到 24 秒）。

两个实现上的坑，都是实测踩出来的：

- **相机不一定有子码流通道**：`chuangmi.camera.069a01` 的第二个 media channel 读 0 包（15 秒超时），所以省流档不是「换一路拉」，而是「同一路，服务端压小」。
- **原始 HEVC 没有时间戳**：ffmpeg 对裸流默认按 25 fps 记账。相机实际 15 fps 时，媒体时间只按 0.6 倍往前走，播二十几秒就把缓冲吃光、卡住不动。实时管道现在用 `-use_wallclock_as_timestamps 1` 按到达时间打戳，媒体时间才和墙上时间一致。

另外两处配套：转码这条路对省流档改用软件 x264（`ultrafast`）——480p/15 fps 只占几个百分点的一个核，而往共享的核显上再排第四个任务会和另外三路全尺寸流抢设备；hub 的 GOP 缓存与订阅者队列在码流换档（H.265→H.264）时整体作废，重新从下一个关键帧开始，否则新观众会拿到一个「上一个编码器留下的」关键帧，解不动。

## 方向盘（一次一小步）

MIoT spec 只有预置位，没有「向左转 0.3 秒」。要一步一挪只能走 MISS 的电机通道，所以方向盘只在 `source: miss` 的相机上出现（`GET /api/ptz/{lens}` 的 `move` 字段）：

```bash
curl -X POST http://HOST:8600/api/ptz/4f83d53103567a43%231 \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"op":"move","direction":"right","ms":400}'
```

`direction` 收 `left|right|up|down|stop|calibrate`，`ms` 夹在 100–2000 之间，缺省 300。服务端转完会自己补一条 `stop`——相机收到方向就一直转，漏了这条会顶到限位。实时页打开云台面板就能看到十字方向盘，方向键接在同一路。

## 配置

`<data_dir>/config.yaml`，也可用环境变量覆盖（`KANJIA_DATA_DIR`、`SEGMENT_SEC`、`RETAIN_DAYS` 等）。绝大多数项在设置页改，保存即生效：

```yaml
data_dir: /vol5/1000/kanjia
http: { addr: ":8600" }
storage:
  segment_sec: 300        # 段长，改这个要重启
  retain_days: 10
  event_retain_days: 30
  water_percent: 85       # 卷用量超过就删最旧段
  min_free_gb: 20
motion: { enabled: true, threshold: 0.008, interval_ms: 500, cooldown_sec: 10, confirm_frames: 2 }
ai:
  enabled: true
  min_score: 0.45
  fps: 2
  class_min_score: { person: 0.45, vehicle: 0.50, pet: 0.35 }
mqtt: { enabled: false, broker: "tcp://127.0.0.1:1883", prefix: kanjia }
```

`motion.threshold` 的含义是「亮度变化超过 6 级的格子占比」。检测网格是 16×16 共 256 格，一格约 0.004：默认 0.008 相当于两三格同时变化就触发，0.02 只抓大动作。

「一段时间没有事件」有两种可能：画面真的没动，或者检测链路坏了。设置 → 运动检测 → **实时运动量** 会每秒刷新每路的分数、变化格数、累计帧与最近触发时间——站在镜头前走动，数字应该立刻跳起来；一直是 0.0% 且累计帧在涨，说明检测活着，只是画面没动（空房间、被排除区盖住的路面都会这样）。


## 端点

认证：`POST /api/auth/login|logout|password`、`GET /api/auth/status`、`GET /api/auth/totp`、`POST /api/auth/totp/setup|enable|disable`、`GET /api/auth/sessions`、`DELETE /api/auth/sessions/{id}`、`GET|POST /api/users`、`PATCH|DELETE /api/users/{id}`、`GET /api/health`、`GET /api/version`。

相机与镜头：`GET|POST /api/cameras`（`source:"rtsp"` 走 RTSP 接入，返回探测到的 `stream`）、`PATCH|DELETE /api/cameras/{id}`、`POST /api/cameras/reload`、`GET /api/xiaomi/devices`、`POST /api/cameras/import`、`GET /api/onvif/discover`、`POST /api/onvif/stream`、`PATCH /api/lenses/{id}`、`GET|PUT /api/lenses/{id}/settings`、`GET|PUT /api/lenses/{id}/zones`、`GET|PUT /api/lenses/{id}/rules`。

录像与直播：`GET /api/recordings`、`GET /api/recordings/stats`、`DELETE /api/recordings/{id}`、`POST /api/recordings/delete`、`GET /api/timeline`、`GET /api/thumbs/strip`（回放时间轴下方的预览条，见「回放预览条」）、`GET /media/{id}`（Range）、`GET /api/live/{lens}`、`GET /hls/{lens}/…`（`/hls/{lens}/h264-720/…` 走转码档，见「HLS 的两档」）、`POST /api/webrtc/{lens}`（WHEP：SDP offer 换 answer）、`GET /api/webrtc/viewers`、`GET /api/export/plan`、`GET /api/export`。

事件与检测：`GET /api/events`（`lens`/`type`/`from`/`to`/`handled`/`clip`/`person`/`q` 过滤，返回 `count` 与 `total`）、`GET /api/events/stream`（SSE，见下）、`GET /api/events/{id}`、`POST /api/events/{id}/handled`、`DELETE /api/events/{id}`、`GET /api/events/{id}/thumb`（可加 `?w=480` 缩放，见下）、`GET /api/events/{id}/clip`、`GET /api/detections`、`GET /api/ai/status`、`POST /api/ai/test`、`GET /api/preview?lens=`。

人脸与人物：`GET|POST /api/persons`、`PATCH|DELETE /api/persons/{id}`、`GET|POST /api/persons/{id}/faces`、`DELETE /api/persons/{id}/faces/{fid}`、`GET /api/persons/{id}/faces/{fid}/thumb`、`GET /api/faces/status`、`POST /api/faces/test`、`POST /api/faces/scan`、`GET /api/faces/candidates`、`GET|DELETE /api/faces/candidates/{id}`、`POST /api/faces/candidates/scan`。

计划与设置：`GET|POST /api/schedules`、`GET /api/schedules/now`、`PATCH|DELETE /api/schedules/{id}`、`GET|PUT /api/settings`、`GET /api/system/info`、`GET /api/storage`、`POST /api/storage/check`、`GET|POST /api/ptz/{lens}`、`POST /api/notify/test`。

共享与接入：`GET|POST /api/boards`、`PATCH|DELETE /api/boards/{id}`、`POST /api/boards/{id}/rotate`、`GET /share/<token>`、`GET /api/share/<token>/…`、`GET|POST /api/apikeys`、`DELETE /api/apikeys/{id}`。

维护：`GET /api/backup`、`POST /api/backup/restore`、`GET /api/diagnostics`、`GET|POST /api/maintenance/reconcile`、`POST /api/maintenance/clips`、`POST /api/maintenance/archive`、`GET /api/maintenance/patrol?days=7`、`GET /api/cache`、`POST /api/cache/purge`、`GET /api/alerts`、`POST /api/alerts/{id}/ack`、`GET /api/audit`、`GET /api/audit/facets`、`GET /api/system/disks`（后三个见「运维页」）。

监控：`GET /metrics`（Prometheus 文本格式，需要认证）。

`PUT /api/settings` 是部分更新（只改请求里出现的字段）。保存后守护进程会重启一次（约 3–5 秒）——MIoT 库的 CS2 线程在同进程内重建会踩到已释放内存（实测 SIGSEGV），所以宁可重启。

`?t=<token>` 可用于 `/media/`、`/api/live/`、`/hls/`、`/api/events/`、`/api/thumbs/`、`/api/preview`、`/api/export`，方便 `<video>`/`<img>` 直接引用。

`GET /api/events/{id}/thumb?w=480` 会在服务端把 960×960 的原图缩到 480 宽再发（JPEG q78，约 46 KB 而不是 185 KB）。`w` 只接受 64–960，超出范围或者不传就发原图——缩略图是磁盘上的原文件，缩放不落盘、不产生新文件。事件卡片用的是 `?w=480` 加 `srcset`，手机上按 45vw 取图。

## 事件检索

事件页顶部是搜索框和筛选条，都直接对应 `GET /api/events` 的参数：

| 参数 | 作用 |
| --- | --- |
| `q` | 一个输入框搜三样东西：人名（识别到的人）、规则名（`zones` 里的 `rule`）、镜头名；大小写不敏感 |
| `person` | 只看某个人出现过的事件（点卡片上的人名即可切换） |
| `clip` | `1` 只看已生成切片的，`0` 只看只有快照的 |
| `type` / `types` | 事件类型；`types` 是逗号分隔的多选 |
| `lens` / `from` / `to` / `handled` | 镜头、时间窗、处理状态 |

返回体里 `count` 是这一页的条数，`total` 是符合筛选条件的总条数——列表右上角的「60 / 2780 条」就是这两个数，继续加载时 `total` 不变。

### 搜索框可以写一句话

`q` 不只是子串匹配：认识的词会变成筛选条件，剩下的词仍然当人名/规则名/镜头名去查。所以可以直接写「车 昨天 有切片」「人脸 上午」「奶奶 门口」。

| 写什么 | 变成什么 |
| --- | --- |
| `人` `行人` `有人` | 事件类型 `person` |
| `车` `汽车` `车辆` `开车` | `vehicle` |
| `人脸` `陌生人` | `face` |
| `猫` `狗` `宠物` | `pet` |
| `越线` `穿过` | `line` |
| `停留` `逗留` | `dwell` |
| `动静` `运动` | `motion` |
| `有切片` `有录像` / `没有切片` | `clip=1` / `clip=0` |
| `今天` `昨天` `前天` | 对应整天的窗口 |
| `上午` `早上` `中午` `下午` `傍晚` `晚上` `夜里` `凌晨` | 当天对应时段（当天时段不会越过「现在」） |

长词优先，所以「人脸」不会被拆成「人」；显式参数永远压过短语——`?q=车&type=person` 只按 `person` 过滤。返回体里多一个 `parsed`（`types`/`from`/`to`/`clip`/`text`/`chips`），页面把 `chips` 显示在搜索框下面，让人看见「这句话被理解成了什么」。

没有认识的词、也没有剩下的文字时，它只是一次普通的名字搜索，不会退化成「返回全部」。

### 事件封面

事件封面是 `GET /api/events/{id}/thumb`，卡片请求时带 `?w=480`：

- 解码器为了让运动网格和检测器看到固定尺寸，会把每一帧补成正方形（画面居中、上下黑边）。封面在落盘前按内容框裁掉补边，所以新封面是 16:9 的 960×540，不是 960×960。
- 早先写入的方形封面在 `?w=` 缩放路径上同样会被裁边再缩放，因此老事件也不会带着黑边显示。
- 没有封面的卡片显示「无快照」占位，而不是一块空白；封面请求 404 时同样如此。
- 解码器缺参考帧时会自己「猜」出一张灰片。这种帧现在在源头就被丢弃并计数（`decode: dropped concealment frames`），队列满时也只从下一个关键帧重新开始，不会把 GOP 从中间截断——截断会让解码器继续拿错误的参考帧输出灰片。

## 多镜头同步

`#/sync` 是「同一时刻一起看」的视图：一条时钟驱动最多 4 路画面，适合「门口和院子在同一秒都有人」。

- 时间轴按镜头分行：蓝条是录像覆盖，彩色竖线是事件，白线是播放头；点一下跳过去。
- 播放时所有画面同步推进；某一路此刻没有录像时显示「此刻没有录像」，不会停在上一帧假装在播。
- 一路的媒体时钟和主时钟差超过 2 秒（切后台、刚起播）就按当前时刻重新取段，而不是让它慢慢飘。
- 「下一个事件」跨所有已选镜头，跳到最近的一条事件前 2 秒。
- 默认从「现在」开始（当天正在录像时），否则从当天最后一段录像开始。

回放用的 `?from=` 转码流是「从请求的偏移处重新起算」的，所以同步时每一路都按当前时钟重新请求，而不是在同一个流里拖 seek——这是多路能对齐的关键。

## 回放预览条

时间轴告诉你「哪一段有录像」，不告诉你「里面是什么」。一天三十多个小时的空院子，只能一段一段点进去看。`#/playback` 的时间轴下面因此多了一条预览带：**十二格，每格两小时，一格一帧**，鼠标移上去显示当前格覆盖的时间范围。

```
GET /api/thumbs/strip?lens=<镜头>&from=<毫秒>&to=<毫秒>&cols=12
```

| 参数 | 说明 |
| --- | --- |
| `lens` | 镜头 ID，含 `#` 时要 URL 编码（`14e50f073c83a0d2%232`） |
| `from` / `to` | 毫秒时间戳；跨度上限 24 小时，反了或超了返回 400 |
| `cols` | 格数，默认 12，夹到 4–24 |

返回 `image/jpeg`，宽度 `cols × 160`、高 90。响应头带上映射需要的几何：

- `X-Strip-Cols`、`X-Strip-Cell-Ms`：格数与每格毫秒数；
- `X-Strip-Frames`：真正取到画面的格数（`cols` 减去取帧失败的格）；从缓存返回时不带这个头，因为没人解码去数；
- `X-Strip-Cached: 1`：这次是缓存命中。

几个实现上的取舍：

- **一格一次 ffmpeg seek**（约 200–400 ms），十二格就是三到八秒。所以它是缓存而不是「每次悬停算一次」：结果落在 `cache/strips/<lens>-<from>-<to>-<cols>.jpg`，30 分钟内直接复用，第二次请求 20 ms。缓存目录由 `storage.cache_dir` 管，超限时会被 `POST /api/cache/purge` 一起清掉——清掉了会重建，不影响正确性。
- **取不到画面的格留空**，不是把上一帧复制过去。空白的格子恰好说明「这两个小时没有录像」，比一张看起来有内容的假图诚实。
- **跨度上限 24 小时**：页面一次只看一天，放宽了只是给「把 from 写成上周」留一个挖矿口。
- **不做逐格接口**。悬停时按需取一帧听起来更准，但鼠标滑过一条时间轴会发出几十个请求，每个都起一次 ffmpeg；一格两小时的精度已经够分辨「白天/夜间红外」「有人/没人」。

想看某一天：

```bash
TOKEN=$(curl -s -X POST http://192.168.50.20:8600/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"***"}' | python3 -c 'import json,sys;print(json.load(sys.stdin)["token"])')

curl -s -D- -o runs/today.jpg \
  -H "Authorization: Bearer $TOKEN" \
  "http://192.168.50.20:8600/api/thumbs/strip?lens=4f83d53103567a43%231&from=1796659200000&to=1796745600000&cols=12"
```

## 录像模式

每个镜头都能选「连续录制」或「有动静才录」，默认由全局 `storage.record_mode` 决定（设置页「录像存储」里的「默认录像模式」），单个镜头在相机页覆盖。

| 模式 | 行为 |
| --- | --- |
| `continuous` | 一直写，切段按 `storage.segment_seconds` |
| `motion` | 平时只在内存里留几秒前摇（默认 6 秒，最多 16 MB），检测到运动或 AI 目标后才真正落盘；静止 20 秒后收尾 |

- 前摇是**内存里**的环形缓冲，不是「先写盘再删」——静止一整夜不会在盘上留下要清理的空段，也不会有大量小文件的写放大。
- 缓冲永远从一个关键帧开始，所以触发后写出的片段能独立播放，不需要回头补 IDR。
- 触发源有两个：运动网格（`motion`）和 AI 检测（人/车/宠物）。车停住之后网格不动，但 AI 还在看，所以 AI 也会续命。
- 镜头改模式会立刻生效（正在录的段先收尾再换），不需要重启。
- `GET /api/system/info` 的 `recorders` 里能看到每路的 `mode`、`segments`、`idle_frames`——`idle_frames` 在涨、`segments` 不动，就是「在待机，没有落盘」。

改一个镜头：

```bash
curl -X PATCH http://HOST:8600/api/lenses/14e50f073c83a0d2%231 \
  -H "Authorization: Bearer TOKEN" -H 'Content-Type: application/json' \
  -d '{"record_mode":"motion"}'
```

`record_mode` 传空串表示「跟随全局」。取值只有 `continuous` / `motion`，别的返回 400。

## 声音

小米摄像头的声音是 **Opus，48 kHz，单声道，20 ms 一包**，和视频走同一个回调（`codec_id=1032`），外面没有任何容器。服务端把它写进录像的**第二条轨道**，所以一个段文件里既有画面也有声音。

```yaml
storage:
  audio: true          # 默认开；关掉就不再向摄像头要音轨，录像只有画面
```

| 位置 | 有没有声音 | 说明 |
| --- | --- | --- |
| 录像段（`.mp4`） | 有 | 第二条轨 `opus` 48 kHz 单声道 |
| 事件切片（`/api/events/{id}/clip`） | 有 | 切片是 `-c copy`，音轨跟着复制 |
| 回放页（`/media/{id}`） | 有 | 页面默认静音，点「静音」或按 `M` 打开 |
| 回放页 720p 转码 | 有 | 转码时音轨转成 AAC 64 kbps |
| 实时页（`/api/live`，MSE） | 有 | 第二路管道喂 Ogg/Opus，转成 AAC 后进 fMP4；页面默认静音，点「全部有声」 |
| HLS（两档） | 有 | 同上，`-c:a aac -b:a 64k`；直通档和 720p 档都带 |
| WebRTC（`/api/webrtc`） | 有 | 第二路 `opus` 轨直通，不转码；页面默认静音，点「全部有声」 |
| 安卓 App | 有 | 宫格静音，放大到单画面且顶栏切到「有声」时出声 |

- 实时页和 HLS 的音频是**第二路输入**：ffmpeg 从 `pipe:0` 读视频、从 `pipe:3` 读一个 Ogg/Opus 流（`-f ogg -i pipe:3`），输出时再映射成 AAC。没有声音的镜头（关掉开关、或摄像头没麦克风）走原来的纯视频参数。
- 实时页有没有音轨由**服务端**说了算：`/api/live` 在决定完有没有声音之后才发响应头（`X-Live-Audio: 1|0`），播放器先 `fetch` 拿到它再建 SourceBuffer。没有麦克风的镜头回 `0`，页面就只声明视频编解码——否则第一次 `appendBuffer` 会被浏览器拒绝，白白重连一次。
- WebRTC 那条音轨是**摄像头原来的 Opus**，不经过 ffmpeg：服务端把同一份包 `WriteSample` 到第二条 `TrackLocalStaticSample`（`opus/48000`），浏览器直接解。所以它的延迟和画面一样低，也没有转码开销。
- Ogg 每页的 granule 必须**跟到达时间走**，不能固定按 20 ms 记。摄像头的包会丢，按 20 ms 记会让音频时间轴比视频慢一半，`-c copy` 档的 HLS 复用器就会一直等音频，一个分片都不切。
- 音频包**不会**开新段、也不会让段轮转：文件从哪开始、到哪结束，只由视频关键帧决定。没有段在写的时候到达的音频包直接丢掉（`recorders[].audio_dropped` 会涨）。
- 关掉开关不会改已经录好的文件，也不会删掉旧段里的音轨。
- 老段（v0.27 之前录的）没有音轨，播放时就是静音——不是坏了。
- `/api/rtsp` 仍然只转发视频。

查看一个段有没有声音：

```bash
ffprobe -v error -show_entries stream=index,codec_name,codec_type,channels,sample_rate \
  -of json /path/to/segment.mp4
```

```json
{"streams":[{"index":0,"codec_name":"hevc","codec_type":"video"},
            {"index":1,"codec_name":"opus","codec_type":"audio","sample_rate":"48000","channels":1}]}
```

## 远程存储（归档）

录像盘写满是最常见的「夜里就不录了」。把老录像复制到第二块盘或网络挂载，就能让录像盘只保留最近这一段。

```yaml
storage:
  archive_dir: /vol1/backup/kanjia        # 空 = 不归档
  archive_after_days: 7                   # 0 = 不归档
  archive_move: false                     # true = 复制后删本地
```

- **只处理已关闭、且结束时间早于 `archive_after_days` 的段**，正在写的那段永远不动。
- 目录结构在归档侧原样保留（`<lens>/<ch>/<日期>/<时间>.mp4`），所以归档盘上的文件可以直接用播放器打开，也不依赖本项目的数据库。
- `archive_move: true` 时先复制、校验大小，再把数据库里的 `path` 指向归档位置，最后才删本地文件——中途断电最多多留一份，不会丢。
- 每小时自动跑一次，一次最多 200 段；也可以随时点设置页的「立即归档一次」，返回这一轮复制了几段、多少字节。
- 归档状态记在 `segments.archived_at`，已归档的段不会被重复复制；每次重启后进度不会归零。
- `archive_after_days` 必须小于 `retain_days`，否则段还没等到归档就被保留策略删了。

手动归档并看结果：

```bash
curl -X POST http://HOST:8600/api/maintenance/archive \
  -H "Authorization: Bearer TOKEN"
# {"ok":true,"result":{"dir":"/vol1/backup/kanjia","candidates":200,"copied":200,
#  "moved":0,"present":0,"failed":0,"bytes":3566005787}}
```

归档没开启时这个接口返回 400 `archive_off`，不会假装做完了。

## WebRTC 低延迟

实时页每一格的「低延迟」按钮把这一路从 fMP4（MSE）换成 WebRTC：延迟从 1–2 秒降到 0.3 秒上下，代价是只在局域网内有效。

- 接口是 WHEP 风格：`POST /api/webrtc/{lens}`，请求体是浏览器生成的 SDP offer（裸 SDP 或 `{"sdp":"…"}`），响应是 `application/sdp` 的 answer。
- H.264 摄像头**原样直通**（`-c copy`），不转码也不缩放；HEVC 摄像头转成 720p H.264（main profile、`-bf 0`）。一路 HEVC 观看者大约多花 20% 的一颗核心。
- 声音走第二条 `TrackLocalStaticSample`，编解码是 `opus/48000`——就是摄像头原来的包，不转码。**offer 里必须有 `m=audio`**（页面用 `pc.addTransceiver("audio", {direction:"recvonly"})` 加），否则 answer 没地方挂音轨；服务端关掉声音时把那条 transceiver `Stop()`，answer 里就是 `a=inactive`。
- 没有 STUN/TURN，只用 host candidate：家用 LAN 或 VPN 够用，跨公网需要自己补 TURN。
- 只保持一路：点另一格的「低延迟」会关掉上一个会话；`GET /api/webrtc/viewers` 返回当前在线的观看者。`/metrics` 里对应 `kanjia_webrtc_viewers{lens}`。
- WebRTC 连不上会自动回落到 MSE 播放，画面不会停在黑屏。

```bash
curl -X POST http://HOST:8600/api/webrtc/4f83d53103567a43%231 \
  -H "Authorization: Bearer TOKEN" -H "Content-Type: application/sdp" \
  --data-binary @offer.sdp -o answer.sdp      # lens 里的 # 要转义成 %23
```

## 实时与共享看板

### 画面不会因为换页面而重来

实时页的每一路画面由模块级的**流池**（`internal/web/dist/assets/js/streams.js`）持有，不是由页面持有。切到别的页面时，`<video>` 元素被搬进一个屏幕外的容器继续播放，MediaSource 和连接都还在；切回来时把同一个元素搬进新的格子，**不重新协商**。

- 左下角会出现「后台 3 路播放中 · 停止」的药丸：流还在跑的时候，得有一个显眼的开关。
- 关标签页（`pagehide`）时才真正断开，否则一台机器上会残留 ffmpeg 编码进程。
- 代价是切走之后每路仍在解码与接收，4 路约 1 核；不想要就点药丸上的「停止」。

共享看板以前更粗暴：`visibilitychange` 一回来就 `location.reload()`，等于每次切标签页都整页重连。现在只检查「多久没收到数据」——超过 8 秒才重连，否则只把播放位置追到直播边缘（`seekLiveEdge`）。

### 全屏监看

实时页的「监看」按钮把整个墙面铺满屏幕，隐藏页头与工具栏，底部留一条半透明控制条（悬停变亮）：

- **四宫格**：固定 2×2，不随屏宽变成 3 列；
- **轮播**：一次一路，每 8/12/20/30 秒切一次，圆点跟随，`←/→` 手动切，鼠标停住暂停；
- 轮播只保活「当前 + 下一路」两条流，16 路看板不会同时开 16 个转码进程；
- 浏览器拒绝全屏（某些嵌入环境）时退化成铺满窗口的固定层，`Esc` 一样能退出。

共享看板头部同样有「宫格 / 四宫格 / 轮播」和秒数选择，选择存本地；`?mode=carousel&sec=12` 可以直接写进机顶盒或电视的 URL。全屏时只留画面与圆点。

| 看板布局 | 含义 |
|---|---|
| `grid` | 自适应宫格（`auto-fit minmax(420px,1fr)`） |
| `wall` | 固定 2×2 四宫格 |
| `carousel` | 轮播，一次一路 |


### HLS 的几档，和一条 master

浏览器播的是 `/api/live/<lens>` 的 fMP4（本来就会转码），`/hls/<lens>/` 一开始只有**原画直通**：把 2560×1440 的 HEVC 原样切成 fMP4 分片。桌面浏览器有硬件解码，四路没问题；手机和电视盒子同时解四路 1440p HEVC 会直接掉帧或者黑屏。

所以 `/hls/` 有四个档，档位是**路径段**，不是查询参数：

| 路径 | 效果 | 码率预算 |
|---|---|---|
| `/hls/<lens>/index.m3u8` | 原画直通（默认，`hvc1`） | 源 |
| `/hls/<lens>/copy/index.m3u8` | 同上，写明白 | 源 |
| `/hls/<lens>/h264-480/index.m3u8` | 转码 H.264 main@3.0，854×480 | 900 kbps |
| `/hls/<lens>/h264-720/index.m3u8` | 转码 H.264 main@3.1，1280×720 | 2000 kbps |
| `/hls/<lens>/h264-1080/index.m3u8` | 转码 H.264 main@4.0，1920×1080 | 4000 kbps |

`h264-<高度>` 里的高度只用来选档：写 540 会按 480 的预算和尺寸转，写 900 会按 720。范围 240–2160。

```bash
curl -H "Authorization: Bearer $T"   'http://192.168.50.20:8600/hls/<lens>/h264-720/index.m3u8'
curl -H "Authorization: Bearer $T"   'http://192.168.50.20:8600/hls/<lens>/master.m3u8'
```

`master.m3u8` 把转码的三档列成 `EXT-X-STREAM-INF`，交给播放器自己挑：

```
#EXTM3U
#EXT-X-VERSION:7
#EXT-X-INDEPENDENT-SEGMENTS
#EXT-X-STREAM-INF:BANDWIDTH=1108600,AVERAGE-BANDWIDTH=964000,RESOLUTION=854x480,CODECS="avc1.4d401e"
h264-480/index.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=2373600,AVERAGE-BANDWIDTH=2064000,RESOLUTION=1280x720,CODECS="avc1.4d401f"
h264-720/index.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=4673600,AVERAGE-BANDWIDTH=4064000,RESOLUTION=1920x1080,CODECS="avc1.4d4028"
h264-1080/index.m3u8
```

`BANDWIDTH` 按「视频预算 + 64k 音频」再乘 1.15 留头，`AVERAGE-BANDWIDTH` 乘 1.0。**不写音频 codec**：镜头有没有麦克风要连上跑起来才知道，声明了 `mp4a` 而实际没有音轨，播放器会建错 SourceBuffer（v0.27.2 那个坑）。

`master.m3u8` 里没有直通档：原画是 HEVC 2560×1440，混进自适应阶梯会让播放器在弱网时还去挑它。

**为什么在路径里而不是 `?codec=h264`**：HLS 播放器会把 `seg0.m4s` 相对于播放列表的 URL 解析，按 RFC 3986，相对引用会**丢掉查询串**。档位放查询里，只有播放列表本身带 `codec=h264`，分片请求会退回直通档，手机拿到的还是 HEVC——播不出来。放路径里，相对请求天然继承。`?codec=h264&height=720` 仍然认（v0.24.0 发过），但客户端应该用路径形式。

实测（`runs/hls_check.py`、`runs/hls_path_check.py`、`runs/abr_check.py`）：直通 3.0 秒一片 `hevc/hvc1/2560×1440`；`h264-480` 854×480、`h264-720` 1280×720、`h264-1080` 1920×1080，都是 2.0 秒一片、都带 `aac 48000`。

会话按 **`lens + 档位`** 建，不是按观看者建：三个人同时看同一路 720p，只有一个 ffmpeg。各档各自一份 `cache/hls/<lens>-h264-<h>/`，互不覆盖。30 秒没人取流仍然关会话。

共享链接（`/api/share/<token>/hls/...`）**只给直通档**：分享出去的是原画，不给匿名观看者开转码进程。

转码参数：`libx264 -preset veryfast -profile:v main -pix_fmt yuv420p -g 50 -keyint_min 50 -sc_threshold 0 -force_key_frames expr:gte(t,n_forced*2) -b:v <预算>k -maxrate <预算×1.25>k -bufsize <预算×2>k`，2 秒一个关键帧，所以分片也是 2 秒——首帧比直通快。

#### 谁在挑档

| 客户端 | 怎么选 |
|---|---|
| 网页实时页 | 画质下拉选「自动（按网速）」时走 `/api/live`，播放器自己升降档 |
| 安卓 App | 设置里选「自动」时播 `master.m3u8`，ExoPlayer 自己升降档 |
| 共享看板 | 固定 720p，不给匿名观看者挑档 |

网页的自动档不用「字节/秒」判断——服务端只发摄像头产出的量，永远到不了更高档的码率，用码率测带宽会一路降到最低。它只看两件事：**画面冻住**（`currentTime` 连续 6 秒不动）降一档；**稳定 30 秒**试升一档，升上去 45 秒内又冻住就把这一档拉黑 10 分钟。切档后有 12 秒宽限期（首关键帧要等 5–8 秒，刚切就判卡死会一路降到底）。

## 事件推送与回看

浏览器是轮询的：概览页每 5 秒问一次 `/api/events`。手机在后台时轮询会被系统掐掉，所以安卓客户端改用服务端主动推送——一条长连接，事件一入库就到达。

```
GET /api/events/stream          # text/event-stream
Authorization: Bearer <token>
```

先回一行 `retry: 3000`，之后每条事件是：

```
event: event
data: {"kind":"event","event":{...}}
```

`event:` 有两种：`event`（新事件）与 `alert`（运行告警）。每 25 秒发一行 `: ping` 注释心跳——中间的代理和手机基带都会在 30–60 秒空闲后掐连接，心跳比断线重连便宜。

限制：每个账号最多 4 条并发流（第 5 条 429 `too_many_streams`），全服最多 16 个订阅者（`busBuffer` 32 条环形缓冲，满了**丢最旧的帧而不是阻塞**——慢客户端不该拖住识别线程）。`GET /metrics` 的 `kanjia_event_streams` 就是当前连接数。

安卓端（`android/`）：

- **事件页**：从看板顶栏进，缩略图 + 类型 + 镜头名 + 时间 + 分数，没有切片的事件标「无切片」，点开提示而不是黑屏。
- **切片回放**：`GET /api/events/{id}/clip`，`ProgressiveMediaSource`（切片是 MP4，不是 HLS），播完循环。
- **后台提醒**：前台服务持着 SSE，来一条事件发一条通知，标题带人名与镜头名（`爸 出现在 yard 镜头1`），点通知直接进事件页。设置里可以关掉。
- **通知的镜头名**：事件里只有 `lens_id`，而 `lens_id` 的前半段是相机 ID。服务启动时拉一次 `/api/cameras` 建映射，拿不到就退回 ID。

## 手机与 PWA

窄屏（≤720px）会换成手机外壳：导航变成底部 7 格（带安全区内边距），事件列表两列，弹窗按 `100dvh` 收口。不需要单独打包 App。

同时站点是一个可安装的 PWA：`manifest.webmanifest` + `sw.js`，装到桌面后全屏运行、有独立图标。

- **安装条件**：浏览器只在安全上下文里允许注册 Service Worker——`https://` 或 `localhost`。用 `http://192.168.x.x:8600` 打开时页面照常工作，只是「添加到主屏幕」不会获得离线能力。
- **离线缓存范围**：只缓存应用外壳（`/`、manifest、图标、`offline.html`）和静态资源。`/api/`、`/media/`、`/live/`、`/hls/`、`/ws`、`/metrics`、`/preview`、`/share` 一律不缓存——录像和直播是流，缓存它们只会让「看起来在播」变成新的故障。
- **导航请求**走 network-first，断网时回缓存的外壳，再退到 `offline.html`；静态资源 stale-while-revalidate。
- **升级**：`sw.js?v=` 里的版本号来自页面构建，缓存名带版本，activate 时删掉旧的 `kanjia-*` 缓存，不会出现「改了页面但手机还跑旧版」。

最小反代（Caddy，自动 HTTPS）：

```caddy
kanjia.example.com {
    reverse_proxy 127.0.0.1:8600
}
```

## 安卓 App

网页在手机浏览器里能用，但每次都要输地址、桌面图标点开是浏览器壳。`android/` 下是一个原生客户端，只做一件事：**打开就是四宫格直播**。

- **装**：`kanjia-android-<版本>.apk` 侧载到手机或安卓 TV（`adb install -r`，或电视上用「电视卫士/U 盘安装」）。包名 `com.lebond2021.kanjia`，minSdk 23（Android 6.0），targetSdk 34。
- **找服务器**：打开后自动扫本机所在的 /24 网段（`192.168.50.1` … `.254`，32 并发、250 ms 超时），逐个打 `GET /api/version`，返回里有 `version` 就认作看家服务端。列表里标出「上次连接」和版本号；只扫到一个时直接进登录页。没有 mDNS 广播可用——服务端不对外宣告自己，扫描是唯一不依赖额外协议的办法。
- **登录**：用户名 + 密码；开了两步验证就填动态码。首次登录要改密码时 App 直接改（两个输入框，≥8 位且两次一致），改完自动进看板。token 存在 EncryptedSharedPreferences，下次冷启动直接进看板；只有 401 才回登录页。
- **看板**：2×2 的宫格，每格一路，标题显示「看家 · N 路 · 服务器」，右上「静音/有声」「事件」「刷新」「设置」；设置里选「自动（按网速切换 480/720/1080）」/720p（默认）/1080p/原画，还有「换服务器」清掉登录态回扫描页。
- **声音**：宫格始终静音，只有放大到单画面、并且顶栏切到「有声」时才出声——四路同时放麦克风是回声，电视盒子上也是四个解码器白干活。有麦克风的镜头左上角有个小喇叭，没麦克风的不显示（这是按 HLS 里有没有音轨判断的，不是按开关）。开关状态会记住。
- **播放**：选「自动」时播 `/hls/{lens}/master.m3u8`，由 ExoPlayer 按带宽在 480/720/1080 之间自己切；选固定档时播 `/hls/{lens}/h264-<高>/index.m3u8`。直通档是 HEVC，手机和电视盒子多半解不了，只有明确选「原画」才用。断线按 1/2/4/8 秒退避，之后每 15 秒重试；15 秒还没进入 READY 就当卡住，标「重连中…」并重建播放器。原画解不了时降级到 720p。
- **遥控器**：方向键在格子间移焦点（青色描边），OK 放大单画面，返回退宫格；放大时按返回键退全屏，再按一次退出 App。冷启动后焦点默认在第一格。
- **事件**：顶栏「事件」进列表——缩略图、类型、镜头、时间、分数，没有切片的那条会标「无切片」，点开是提示而不是黑屏；有切片的点开全屏播放，播完循环。列表里行本身可点（遥控器上先移焦点再按 OK）。
- **后台提醒**：开着 App 或退到后台都保持一条 SSE（`/api/events/stream`），来事件发一条通知，标题是「爸 出现在 yard 镜头1」这种，点通知直接进事件页。系统会在状态栏常驻一条「正在监听事件」——前台服务必须有通知，这是 Android 的规矩。设置里可以关掉。
- **不做**：录像回放（时间轴）、云台、双向对讲。要这些用网页。

自己编（需要 JDK 17 + Android SDK 34）：

```bash
cd android
./gradlew :app:testDebugUnitTest :app:assembleRelease
# 没给密钥库时产物是 app-release-unsigned.apk，可先用 debug 包侧载
```

签名走环境变量，密钥库不进仓库（仓库是公开的）：

```bash
export KANJIA_KEYSTORE_FILE=/path/kanjia-release.jks
export KANJIA_KEYSTORE_PASSWORD=…   KANJIA_KEY_ALIAS=kanjia   KANJIA_KEY_PASSWORD=…
```

密钥库与口令另有离线备份在 NAS 的 `/vol5/1000/kanjia/android/`（本机 `C:\Android\keystore\`）——**丢了就再也签不出能覆盖安装的升级包**。

本机一键构建（推荐）：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\build_android.ps1
# 产物 dist\kanjia-android-1.0.0.apk；换版本号加 -VersionName 1.0.1 -VersionCode 2
```

`.github/workflows/android.yml` 里也有一套 CI（推 `android-v*` 标签出包并挂 release），但**这个账号的 GitHub Actions 是关闭状态**（`Actions has been disabled for this user`），所以现在只能本机构建、手动 `gh release create` 上传 APK。哪天 Actions 恢复了，那套流程不用改。

## 数据目录

```
<data_dir>/
  config.yaml
  bin/kanjiad
  lib/libmiot_camera_lite.so     # 版权属小米，不随包分发
  lib/libonnxruntime.so
  models/yolo11n.onnx            # 检测模型（自带）
  models/yunet.onnx              # 人脸检测（可选）
  models/sface.onnx              # 人脸特征（可选）
  data/
    kanjia.db
    recordings/<cameraID>/<lensIdx>/<YYYYMMDD>/<HHMMSS>.mp4
    cache/hls/<lens>/
    thumbs/<lens>/<YYYYMMDD>/<ms>.jpg
    clips/<lens>/<eventID>.mp4
    faces/                       # 录入的人脸裁剪
```

## 外部依赖（BYOB）

- **`libmiot_camera_lite.so`**：小米摄像头取流库，版权属小米，适用 *Xiaomi Miloco License Agreement*，本仓库不分发。用 `./scripts/fetch_miloco_lib.sh <data_dir>/lib` 或自行放置；缺失时进程能起，但不会建立任何摄像头会话（不做静默降级）。
- **ONNX Runtime**：`libonnxruntime.so`（1.32），同样自行放置。
- **模型**：本仓库**不包含任何 `.onnx` 文件**（`models/*.onnx` 在 `.gitignore` 里）。检测模型（`yolo11n.onnx` / `yolov8n.onnx`）与人脸用的 `yunet.onnx` / `sface.onnx` 都要自己放进 `models/`，缺失时人脸分区会显示原因而不是崩掉。模型许可各自独立：Ultralytics 的 YOLO 默认 AGPL-3.0，OpenCV Zoo 的模型看各自目录声明，InsightFace 的 `buffalo_l` 权重仅限非商业研究——详见 `NOTICES.md`。
- **ffmpeg / ffprobe**：转码、切片、对账都依赖，需在 PATH 里。

小米账号凭据有三种入口（扫码、passToken+userId、refresh_token），token 72 小时有效、单链轮换，`96009` 时会用存过的 passToken 自动重铸。服务单元必须是 `Restart=always`（`deploy/kanjia.service` 已如此）。

## 人脸识别

识别分两段：检测器找脸（SCRFD 或 YuNet，按模型文件自动判断）→ 五点对齐 → 特征提取（ArcFace R50 出 512 维，或 SFace 出 128 维），跟人物库里的特征比余弦相似度（阈值与领先幅度在设置页可调）。模型与特征都只在本机。

### 为什么要从录像里取帧

人脸识别最怕的不是算法，是**分辨率**。这个项目早先用解码帧（长边 960）跑人脸，实测 1104 个「有人」事件里，人框高度中位数只有 **59 px**，按比例推算脸只有 **8 px** 左右——检测器再准也认不出 8 像素的脸，所以事件堆到三千条、人脸候选只有个位数。

摄像头送来的流其实是 **2560×1440**。录像存的是原码流（不转码），所以同一时刻的录像段里，人框有 300–800 px 宽、脸有 40–110 px。`face.native: true`（默认）时，识别不再用解码帧，而是：

1. 用事件时间戳定位**正在写入的那段录像**（`Manager.OpenSegment`，找不到就按时间段查库），
2. `ffmpeg -ss <偏移> -i <段> -frames:v 1` 抽一帧原生画面（一次几十毫秒，失败自动回落到解码帧，不会因此丢事件），
3. 按 `face.tile`（默认 960）把大图切片检测——4K 缩到 640 会让小脸再次消失，切片则不缩，
4. 跨切片的框做 NMS 合并，再在整帧上做五点对齐与特征提取。

抽帧失败、录像还没落盘、镜头没在录，都会回落：`detectCandidates` 先试原生，拿不到就用解码帧，所以「只看实时」的镜头也照常能识别。

### 换模型：SCRFD + ArcFace

默认模型是随包的两个文件：`yunet.onnx`（232 KB，找脸）与 `sface.onnx`（37 MB，128 维特征）。要在同样的画面里认出更多人，换 InsightFace 的 buffalo_l：

| 文件 | 大小 | 作用 |
|---|---|---|
| `det_10g.onnx` | 16 MB | SCRFD-10GF，640 输入，9 个输出（3 个 stride × 分数/框/五点） |
| `w600k_r50.onnx` | 166 MB | ArcFace R50，112×112 输入，512 维特征 |

`face.det_kind` / `face.rec_kind` 默认 `auto`：启动时读模型文件的输入输出形状判断，9 个输出就当 SCRFD、12 个输出就当 YuNet，特征维度决定 `sface-128` 还是 `arcface-r50`。`GET /api/faces/status` 报的是**实际加载**的检测器与维度，不是配置里的字面值。

```bash
curl -s -X POST http://NAS:8600/api/faces/rebuild -H "Authorization: Bearer $TOKEN"
# {"ok":true,"result":{"model":"arcface-r50","scanned":1,"updated":1,"failed":0,"no_thumb":0},
#  "message":"重算了 1 张人脸特征（arcface-r50）"}
```

**换模型必须重算特征。** 128 维的 SFace 向量和 512 维的 ArcFace 向量是两个无关的空间，不能换算、不能平均、更不能拿来做点积；库里旧模型的向量在查询时会被 `model` 列过滤掉，于是「明明录了人却一个都认不出」——这正是换模型后最容易踩的坑。重算靠的是录入时存下的那张裁剪图：重新检测、重新对齐、重新提特征。裁剪图丢了（`no_thumb`）就只能重新录入。

裁剪图通常贴着脸边，检测器在「脸顶上四边」的图上容易找不到脸，所以重算与「试一张照片」都会在需要时把图放大画布再试一次（先加 35% 边距，再加 90%，最后小图整体放大 2 倍）。

### 多帧投票

回扫一个事件时不会只看一张画面：`face.sample_frames`（默认 3）张，按事件时间均匀分布。以前取「检出最多、脸最大」的那一帧，其余帧只用来挑帧——它们已经解码、已经跑过检测，却被丢掉了。现在每帧的结果都参与合并（`internal/face/tracks.go`）：

- **按框重叠归并**：同一张脸在相邻帧里框会重叠，IoU ≥ 0.3 视为同一条轨迹；
- **按分数加权平均特征**：清晰帧权重大，边缘帧权重小，平均后再归一化成单位向量；
- **关键点取最大的那张脸**：对齐精度只取决于五个点背后的像素；
- **移动也要归并**：同一人在三帧里走了半个身子，框已经不重叠，但两个向量的余弦 ≥ 0.55 且中心距离在 2 倍脸宽内，仍然合成一条——否则同一个人会在候选列表里出现两三次。

实测同一批 60 个事件：单帧时 31 张脸、存 5 张；投票后 63 条轨迹、存 13 张，其中事件 4124 的两条重复轨迹合成了一条。`/api/faces/status` 的 `counters` 里 `tracks` 是合并后的轨迹数，`multi_frame` 是实际用了多帧的事件数。

### 同一次到访只留一行

一个人从门口走到客厅，运动网格会切出十几个事件，每个事件各存一张候选——候选列表里就是同一张脸出现十几次，翻起来没法用。`internal/runtime/face_store.go` 的 `storeCandidate` 入库前先看同镜头最近 5 分钟：

- 已有候选里余弦 ≥ 0.38 的算同一次到访：`seen` 加一，分数与质量取较高的，只有新画面更清晰才换缩略图；
- 否则照常插入一行。

0.38 不是拍脑袋：把库里已有候选两两比对，同一个人的两张裁剪落在 0.32–0.59，不同人最高 0.31，0.38 正好在缝里。它低于匹配阈值 0.42 是有意的——合并两行代价很小，让一次到访留下十二行会让录入界面没法用。候选列表里 `seen > 1` 显示「×N」。

### 人脸库会自己长大

只录一张照片，等于只告诉系统「这个人在这个角度长这样」。同一个人换半个身位，向量就掉到 0.4 上下，一张样本覆盖不了门口的所有角度。所以匹配成功且质量达标时（分数 ≥ 阈值 + 0.08、质量 ≥ 0.55），新样本会自动加进这个人（`source=auto`）：每人最多 12 条，与已有样本余弦 ≥ 0.9 的不再重复添加。用得越久，同一个人的质心越稳。

`counters` 里 `merged` 是被合并掉的重复到访，`grown` 是自动扩充的样本数。

### 认不出来时，卡片会说明原因

每条人形事件现在带一个 `face_status`，事件卡直接写出来：

| 状态 | 卡片上的字 | 含义 |
| --- | --- | --- |
| `named` | （人名） | 认出来了 |
| `unknown` | 人脸 没认出来 | 有脸、留了候选，但库里没有够像的人 |
| `small` | 人脸 太小 | 有匹配，但脸小于 `face.recog_min_px`，不敢写名字 |
| `night` | 人脸 夜间 | 红外灰图，默认只留候选不命名 |
| `no_face` | 人脸 没检出 | 这一帧根本没有可用的脸 |
| `cooldown` | 人脸 冷却中 | 同一镜头刚识别过，跳过 |
| `rejected:<原因>` | 人脸 没有身体 / 太小 / 太暗 / 太糊 / 不像脸 / 侧脸 | 候选被门限挡下 |

`GET /api/faces/status` 多了一个 `verdicts_24h`，就是近 24 小时这些状态的分布 —— 先看这张表，再决定调哪个门限。

### 标注一次，阈值就有依据

建议弹窗里每张候选右上角有个 ✕：点了就是「不是这个人」，记成一条负样本。批量录入则是正样本。这两类标注攒起来之后，`GET /api/faces/calibrate` 会多出一段 `sweep`：

```json
{"labels": 12, "positives": 8, "negatives": 4,
 "sweep": [{"threshold": 0.42, "recall": 0.75, "false_rate": 0.0}],
 "suggested_threshold": 0.46}
```

`recall` 是「你标过的同一个人里，这个阈值能认出来的比例」，`false_rate` 是「你标过不是他的人里，被认错的比例」。`suggested_threshold` 取的是「召回 ≥60% 且认错 ≤3%」里最高的那个 —— 没有标注时它不出现，也不会瞎猜。

接口：`POST /api/faces/labels {"candidate_id": 12, "person_id": 0}`（0 = 不是库里任何人；大于 0 就是「是他」，同时把这脸录进库）。

### 从候选里批量录人脸

设置 → 人脸 → 某个人 → 「登记的人脸」弹窗 → **从候选里挑**：按与该人已有样本的相似度排出候选，勾几张一起录入（一次最多 20 张）。这比一张张点快，也比拿一张正脸照反复凑更像真实场景。

相关接口：

```bash
GET  /api/persons/{id}/faces/suggest?limit=12   # 候选 + 相似度
POST /api/persons/{id}/faces/batch              # {"candidate_ids":[1,2,3]}
```

三个新门限（`config.yaml` 的 `face:` 段）：

| 键 | 默认 | 作用 |
| --- | --- | --- |
| `recog_min_px` | 64 | 小于它的脸只留候选，不写名字、不进库 |
| `require_person` | true | 要求脸挨着检测到的人；**这一帧没检出人时不生效** |
| `person_overlap` | 0.3 | 脸框与人框的交叠占脸面积多少算「挨着」 |
| `night_enroll` | false | 允许红外画面命名并进库（只在夜里出现的人靠它） |

### 回扫历史：读录像，不读缩略图

「回扫历史」现在直接去录像里取 2560×1440 的原生帧（`nativeCandidatesWindow`），只有那段录像已经被清理时才退回事件缩略图。原因是缩略图会把同一张脸从 60 px 压到 30 px —— 检测器明明找到了，尺寸门限却把它挡掉，日志里写的是 `why=too_small side=31`。

同一处还修了一个坐标系错误：事件行里的 `detections` 存的是缩略图坐标，回扫拿的是原生帧，两套坐标直接比较会把真脸全判成 `no_person`。现在先按缩略图尺寸归一化（`normalizeDets`）再比。

回扫还放宽了一道门限，**只在回扫路径上**：一张脸检测分 ≥ 0.8、边长 ≥ `recog_min_px`，即使没落在任何被检出的人框里也存为候选（日志 `face: backfill kept a face the person gate dropped`）。老录像里检测器常常只记下门口那个人，桌边那位就没有人框；不放宽的话那段历史永远扫不出东西。实时路径保持严格，墙上的照片仍然进不来。

聚类接口把未命名候选按相似度分组（界面上还没用，因为现有语料里没有真正重复出现的人）：

```bash
GET /api/faces/clusters?min_size=3&threshold=0.5
# {"ok":true,"count":0,"candidates":19,"min_size":3,"clusters":[]}
```

每组返回候选 ID、内聚度、时间跨度，以及最接近的已录入人物与相似度。阈值 0.5 时 19 张候选一组都没有；0.45 能凑出一组，但那两张是 51×68 的糊脸，相似度来自噪声。

回扫现在是**队列 + 后台消费者**，不是「一次请求跑一段循环」。每个待扫事件在 `face_scan_tasks` 里有一行，状态是 `pending / running / done / failed`：

- **关掉页面也继续**：消费队列的是 `Runtime.Start` 起的后台 worker（`internal/runtime/face_worker.go`），不是 HTTP 请求。提交完就可以关浏览器，剩下的它自己做完。worker 每批 3 个事件、批间停 2 秒，只有一个实例。
- **看过才算完**：只有真的取到帧、走完判定，才写 `events.face_scan_ms` 并把任务标 `done`。取不到帧（挂载点掉了、那段录像被保留策略删了）不再是「假装扫过」——任务留在队列里重试，原因写在 `last_error` 里。
- **失败会分类，也会重来**：最多执行 4 次，间隔 2 分钟、15 分钟、1 小时。挂载点掉了（`mount_missing`）、权限暂时不对（`permission`）这类环境故障单独走 30 分钟一轮、**永不判死**，等存储回来自己接着跑；只有真的文件损坏（`corrupt`）、录像被保留策略删掉（`retention_deleted`）才立刻转 `failed`。
- **不再够不着老事件**：入队是一条 `INSERT OR IGNORE … SELECT`，把整个时间窗一次性排上；消费按 `next_try_ms` 从先到期的开始。以前用事件列表分页（`limit*4`）去找待扫，最近一页都扫过时就再也走不到更老的事件。
- **中断能接上，交卷要看认领**：`running` 带 10 分钟租约，进程被重启后超时的行会被收回重排；认领时生成 `claim_token`，过期执行者算完也写不回去（写回 0 行，结果丢弃）。
- **一次只跑一个**：第二个并发的回扫请求直接返回 409，不会两个请求抢同一批事件、写同一批文件名。
- **有人看就等等，等太久就不等了**：检测到有人在拉实时画面（订阅数 > 1）时 worker 让路，但最多让 10 分钟，不会饿死。要立刻腾出算力可以 `POST /api/faces/scan/pause`，之后 `POST /api/faces/scan/resume`。
- **失败可以手动重来**：修好挂载点或补回录像之后，点「重试失败项」（`POST /api/faces/scan` 带 `retry_failed:true`），`failed` 的行重新排队；可以再带 `reasons` 只捞某一类原因，默认只捞可能恢复的那几类。

返回值和界面也如实了：以前只报「存了 N 张」，现在报「看了几个事件 / 新存 / 合并 / 挡下 / 待重试 / 录像已不可读 / 被中断 / 队列还剩」。想知道某个老事件为什么没脸，先看它的 `face_status`，再看队列里它的 `last_error`；整体进度看 `GET /api/faces/status` 里的 `queue`（各状态计数、等待退避数、阻塞数、原因直方图）和 `worker`（跑没跑、暂停没、本轮做了几个、让路几次）。

### 认出来的人会写在事件上

事件卡片那一行的类型后面会跟着名字：「有人 · 院子 · 爸」。点了名字就是这个人全部事件的筛选；工具栏「人物」下拉是同一条路，给不记得写法的人用。详情弹窗的标题也会变成「爸 出现在 院子」。

名字能被丢掉的地方有三处，都已经堵住：

| 原来会丢的情况 | 现在的行为 |
|---|---|
| 一个人站在画面里，事件一直往后合并，只有第一帧跑过识别 | 合并中的事件最多每 10 秒补一次识别（`faceExtendEveryMS`），第一帧刚好拍到他转身也不会让整段没名字 |
| 在设置页把候选录入成某人，但那张事件卡片还是「陌生人」 | 录入时立刻回填这条事件（`SetEventFacePerson`），不用等下一轮 |
| 一次回扫没认出人，把事件原有的名字清空 | 新一轮没有任何名字时保留旧名字（`replaceFacesKeepingNames`），只有认出新名字才覆盖 |

配合「回扫历史」，历史事件也能补上名字：先跑 `POST /api/faces/scan`，再在候选里挑人。

### 候选怎么排序

`GET /api/faces/candidates?sort=recent|quality|score`：默认最近，`quality` 把最清晰、最正的脸排在前面，`score` 按检测分。录入人脸时的选择框右上角有下拉，默认「最近」，挑人时切「最清晰」通常更快——质量高的样本录进去，后面匹配也更稳。

### 质量门限与三档结论

光有分辨率还不够：一张迎着夕阳的剪影、一张转过去 45 度的侧脸，检测器都能给你一个 0.9 分的框，但特征向量是废的。所以候选还要过一道**质量门限**（`internal/face/quality.go`）：

| 指标 | 怎么算 | 为什么要它 |
|---|---|---|
| 清晰度 | 灰度图上 Tenengrad 梯度能量的饱和度映射 | 运动模糊和失焦在场围里很常见，模糊的脸提不出可用的特征 |
| 朝向 | 鼻子在两眼之间的位置（左右偏航度 + 上下俯仰度，取较差的那一轴） | 侧脸和仰头会让人脸几何对齐失败，对齐偏了特征就偏了 |
| 曝光 | 脸框平均亮度的偏离度 | 夜间纯噪点、逆光剪影 |
| 夜间 | 脸框平均色度（`(max-min)/max`），低于 0.06 且亮度够高判为红外夜视 | 红外画面是灰的，这种向量和白天样本不在一个空间里，给它名字只会把人认错 |

三项按 0.5 / 0.3 / 0.2 加权成 0..1 的 `quality`，低于 `face.quality_min`（默认 0.45）就记 `low_quality` 丢掉。候选列表里每张都带 `quality`，设置页会显示在悬停提示里。

另外两档是硬门限：朝向低于 `face.frontality_min`（默认 0.4）记 `side_face`；判为夜视的画面照样存成候选，但不给名字、也不进人脸库——留着给人工确认，而不是让一个灰脸污染质心。

匹配结论因此分三档，而不是「认得 / 不认得」：

| 状态 | 条件 | 含义 |
|---|---|---|
| `named` | 分数 ≥ 阈值，且与第二个人差 ≥ 领先幅度 | 认出来了 |
| `suspect` | 分数够，但和第二个人太近 | 像某个人，但不敢下结论 |
| `unknown` | 分数不够 | 不认识 |

`named` 才会在事件上写名字、发通知；`suspect` 在候选列表里有琥珀色边框和「拿不准」标注，提示你「这里其实有人，只是模型分不清」。

### 阈值该调成多少

`GET /api/faces/calibrate`（设置页「看看分数」按钮）把库里每张候选都对整个画像库打一次分，返回分布和一句结论：

```json
{"ok":true,"calibration":{"model":"arcface-r50","dim":512,"threshold":0.42,"margin":0.06,
 "persons":1,"vectors":1,"candidates":10,"stale":3,"named":2,"suspect":0,"unknown":5,
 "best_score":0.555,"median_score":0.162,
 "hint":"2 张认出、0 张拿不准、5 张不认识，阈值 0.42 大致合适"}}
```

`stale` 是用上一版模型提的向量，不参与打分——看到 `stale == candidates` 就说明该重新回扫了。这句 `hint` 直接给动作：分数普遍够不到阈值时提示先手动登记几张，`suspect` 多时提示把领先幅度调小或给那个人多录几张。

### 回扫历史

设置页「人脸识别 → 从录像回扫」调 `POST /api/faces/scan`，参数 `{"hours": 24, "limit": 40}`（默认 24 小时 / 40 个事件，上限 14 天 / 200）。它对最近含人的事件逐个抽帧、检测、过闸门，通过的存成候选脸。`limit` 是这一轮最多认领几个事件，不是队列上限——剩下的留在 `face_scan_tasks` 里，由后台 worker 继续做，不需要再点一次。

返回体里是分步计数，用来判断瓶颈在哪：

```json
{"hours": 24, "scanned": 60, "frames": 169, "faces": 36, "stored": 7,
 "rejected": 28, "skipped": 5, "failed": 0}
```

`frames` 是实际抽出来的原生帧数（一个事件抽 1–5 帧，所以它比 `scanned` 大），`failed` 只统计「一帧都没抽出来」的事件——抽到帧但没脸，算在 `faces: 0` 里，两者不能混。

`GET /api/faces/status` 的 `counters` 是同一套计数（`events`/`native_ok`/`native_fail`/`detections`/`candidates`/`named`/`rejected:<why>`），设置页会把它显示成一行：「已看 N 个有人事件 · 原生帧 M 张 · 检出 K 张脸 · 存下 S 张 · 丢掉：no_person X / low_score Y」。**没有这行数字时，「没有人脸」和「人脸根本没进画面」是分不清的。**

相关配置（`config.yaml` 的 `face` 段，都可以留空走默认）：

| 键 | 默认 | 作用 |
|---|---|---|
| `native` | `true` | 从录像抽原生帧，关掉就退回解码帧 |
| `sample_frames` | `3` | 一个事件最多抽几帧；实时按事件时刻往前 800 ms 取，回扫在整个事件时长里均匀取，够大就提前停 |
| `tile` | `960` | 切片边长；0 表示整帧一次检测 |
| `quality_min` | `0.45` | 质量门限（清晰度/朝向/曝光）；设 0 关掉 |
| `frontality_min` | `0.4` | 朝向下限，低于它记 `side_face`；设 0 关掉 |

「认到的是电视里的人、不是真人」这类问题，取决于**哪些脸被收下**。现在的收脸规则（`internal/runtime/face.go`）：

| 闸门 | 规则 | 挡掉的是 |
|---|---|---|
| 检测分 | ≥ 0.62 | 噪点、糊块 |
| 尺寸 | 脸短边 ≥ max(24px, 2.8% 帧宽)，按**原始帧像素**量 | 电视里的小人、远景糊脸 |
| 归属 | 脸中心必须落在一个人框里，且人框宽 ≥ 6% 帧宽 | 墙上挂钟、画面里的圆形物件 |
| 亮度 | 脸框平均亮度 ≥ 38 | 夜里的噪点 |

两条容易被忽略的实现细节：整帧会**先按原始像素**跑一遍检测（不再先裁黑边，暗房间里那样会裁掉画面左侧）；按人框裁剪放大只是补充，尺寸闸门永远用映射回原帧后的像素量，放大不会让糊块混过去。

同一事件同一张裁剪只入库一次（`face_candidates(event_id, thumb_path)` 唯一索引）。被挡掉的候选会写日志 `face: candidate rejected … why=low_score|too_small|no_person|too_dark`，所以「没有候选」能分清是没检出脸还是被规则挡了。

设置页「人脸识别 → 试一张照片」里还有**用当前画面试一次**：抓这个镜头此刻的一帧直接跑识别，不写入人物库，用来现场确认「现在这个位置、这个光线能不能认出人」。

## 区域规则

排除区回答「哪些地方不用管」，区域规则回答「哪些地方要专门管」。三类规则都画在同一张真实画面上（设置页「运动检测 → 区域规则」），保存后立刻生效，不用重启：

| 类型 | 怎么画 | 触发 |
|---|---|---|
| 兴趣区 `include` | 拖矩形，可画多个 | 不是触发，是**过滤**：有任意兴趣区时，框中心不在任何区内的目标直接丢弃（计入 `dropped_outside`），不进事件、不进人脸 |
| 越线 `line` | 点两下（起点、终点），可选方向 | 目标中心从线的一侧跨到另一侧时出一条事件；`in`/`out` 按叉积符号定向，`any` 两侧都算 |
| 停留 `dwell` | 拖矩形，默认 20 秒 | 同一个 `track_id` 在区内连续待满 N 秒触发一次；离开后重新计时，不会每帧刷事件 |

规则存在镜头的 `settings_json.rules` 里（最多 16 条），`PUT` 时会用和运行时同一套 `internal/rules` 校验，坏规则直接 400 而不是静默丢弃。事件类型是 `line` / `dwell`，`zones` 字段里带规则名、`track_id` 与说明（例如「停留 23 秒」），缩略图与切片和普通事件一样。

```bash
curl -s "$BASE/api/lenses/14e50f073c83a0d2%232/rules" -H "Authorization: Bearer $TOKEN"
curl -s -X PUT "$BASE/api/lenses/14e50f073c83a0d2%232/rules" -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"rules":[{"id":"gate","kind":"line","name":"院门","line":[0.1,0.6,0.9,0.6],"direction":"in"}]}'
```

注意 `#` 在镜头 id 里，拼 URL 时必须转义成 `%23`。

## 运行告警

事件是「画面里发生了什么」，告警是「这套系统自己出问题了」。四条信号由 `internal/runtime/alerts.go` 每 30 秒检查一次，跟事件过滤完全无关（不看类型、不看分数、不看静默时段）：

| 类型 | 触发条件 | 解除条件 |
|---|---|---|
| `camera_offline` | 相机状态码不是 4 且持续 60 秒（含「自启动以来没连上」） | 状态码回到 4 |
| `record_gap` | 相机在线，但该镜头最后一个录像段在 15 分钟前就结束了 | 有新段写入 |
| `disk_low` | 录像盘可用空间低于 5% | 空间回到 5% 以上 |
| `disk_failing` | 某块盘的 SMART 自检结果是 `failing` | 该盘不再报故障（换盘后自动解除） |

同类型同对象的告警会**折叠成一条**（`count` 累加、`detail` 刷新），由 `alerts(kind, subject) WHERE resolved_ms = 0` 唯一索引保证。恢复后自动置 `resolved_ms`，不会一直挂在列表里；30 天前的行自动清理。

设置页「备份与诊断 → 运行告警」能看到未处理项，点「确认」打 `ack_ms`（只是标记已读，不影响解除）。推送渠道在「通知与 MQTT → 手机推送」填 ntfy 地址（可选 token）或 Telegram Bot Token + Chat ID，只发告警不发事件。

```bash
curl -s "$BASE/api/alerts?open=1" -H "Authorization: Bearer $TOKEN"
curl -s -X POST "$BASE/api/alerts/12/ack" -H "Authorization: Bearer $TOKEN"
```

## 运行日志

告警说「有问题」，日志说「问题长什么样」。daemon 的 slog 原来只写 stdout，容器一重建（`deploy.py --docker` 每次都会）历史就没了，所以现在有三份：

| 位置 | 内容 | 生命周期 |
| --- | --- | --- |
| stdout | 全部级别，text 或 json | `docker logs`，容器删掉就没 |
| 内存环形缓冲 | 最近 `log.buffer` 行（默认 2000） | 进程活着的时候，`GET /api/logs` 读它 |
| `data/logs/kanjia-YYYY-MM-DD.log` | 全部级别，一行一条 | `log.keep_days` 天（默认 7），启动时清理过期文件 |

```yaml
log:
  level: info        # debug|info|warn|error
  format: text       # text|json
  file: true         # 落盘到 <data_dir>/logs
  keep_days: 7       # 0 表示不落盘（只留内存）
  buffer: 2000       # 内存里保留多少行
```

设置页「备份与诊断 → 运行日志」默认只看**警告及以上**，可以切到「仅错误」或「全部」，也能按关键字搜（匹配消息和字段值）。卡片上直接给出启动以来的计数：`信息 1234 / 警告 3 / 错误 0`——这就是「最近有没有出问题」的最短答案。只读账号看不到这张卡（接口 403）。

```bash
# 最近的警告和错误
curl -s "$BASE/api/logs?level=warn&limit=50" -H "Authorization: Bearer $TOKEN"
# 只看某个相机
curl -s "$BASE/api/logs?level=info&q=yard" -H "Authorization: Bearer $TOKEN"
```

返回里 `entries` 是**最新在前**的数组（`time` / `level` / `msg` / `fields`），`counts` 是启动以来的分级计数，`dir` 是落盘目录（没开就是空串）。

两个细节值得知道：

- **失败的请求会带上 query**。4xx/5xx 的访问日志多一个 `query=` 字段，否则「哪个参数不对」只能靠猜；`t`、`token`、`password`、`code` 这些参数值写成 `redacted`，超长的（比如 SDP）截到 120 字节。
- **写盘失败不会把日志变成刷屏**。磁盘满时只在缓冲里记一条 `logs: cannot write log file`，然后继续写 stdout，不递归地报错。

`/metrics` 里对应的是 `kanjia_log_entries_total{level}`，用来观察警告是不是在持续上涨。

## 运维页

导航栏的「运维」（`#/ops`）回答两个问题：谁改过什么，以及录像所在的盘还能撑多久。

### 审计日志

每条写操作的记录一直都在 `audit` 表里（登录、改设置、动相机、删录像……20 多个调用点），以前只有库里有，现在有页面也有接口：

```bash
curl -s "$BASE/api/audit?limit=50" -H "Authorization: Bearer $TOKEN"
curl -s "$BASE/api/audit?actor=admin&action=settings.update&since=1764547200000" -H "Authorization: Bearer $TOKEN"
curl -s "$BASE/api/audit/facets" -H "Authorization: Bearer $TOKEN"
```

| 参数 | 含义 |
|---|---|
| `actor` / `action` | 精确匹配；动作名形如 `settings.update`、`lens.zones`、`login` |
| `q` | 在 `detail` 与 `action` 里做子串匹配 |
| `since` / `until` | 毫秒时间戳 |
| `before` | 游标：只返回 `id < before` 的行，用来翻页 |
| `limit` | 1–500，缺省 100 |

返回 `{ok, entries, next_before}`。`next_before` 只在「这一页满了」时出现，拿它当下一页的 `before` 就能一直往回翻；页数不满说明到底了。`facets` 给出动作按次数的排行和所有出现过的操作者，页面上的两个下拉就是用它填的。

这两个接口都要求管理员：只读账号打开运维页会看到「审计日志只有管理员能看」，磁盘那半仍然能看。

### 磁盘健康

```bash
curl -s "$BASE/api/system/disks" -H "Authorization: Bearer $TOKEN"
```

每块盘一行：设备名、型号、序列号、容量、机械/固态、温度、重分配扇区、通电时间、健康度。数据来自 `/sys/block`（型号、容量、转速）+ `smartctl -H -A -j`（健康度、温度、重分配扇区、通电时间），缓存 5 分钟，7 块盘并发 4 路、单盘超时 8 秒。

`smartctl` 那一栏是布尔值：容器里读不到盘时它是 `false`，每块盘的 `reason` 里写着 smartctl 的原话（比如 `Operation not permitted`），页面顶部也会给一条提示，而不是干巴巴一个「未知」。

容器里要读 SMART，得同时满足三件事，缺一样都只能看到 `unknown`：

```yaml
services:
  kanjia:
    cap_add:
      - SYS_RAWIO          # 允许发 ATA 命令
    devices:               # 逐条列出，加盘要加一行
      - /dev/sda:/dev/sda
      - /dev/sdb:/dev/sdb
```

镜像里已经装了 `smartmontools`。`device_cgroup_rules: ["c 8:* rwm"]` 这种通配写法在部分 NAS 的 daemon 上不生效（`docker inspect` 里规则在、容器里照样 EPERM），所以这里用的是显式设备列表。没列出的盘仍会出现在页面上，健康度 `unknown`、`reason` 说明原因。

健康度只有三种取值：`passed`（正常）、`failing`（即将故障，同时进 `disk_failing` 告警）、`unknown`（读不到，看 `reason`）。



## 两步验证

设置页「账号与安全 → 两步验证（TOTP）」：点开启会给出 Base32 密钥和 `otpauth://` 链接（Issuer 是 `看家 kanjia`），用任意认证器 App 扫入，再填当前 6 位码确认；关闭需要当前密码。

登录时密码正确但账号开了两步验证，接口返回 `401 {"code":"totp_required"}`，页面会展开「动态验证码」输入框；码错了返回 `{"code":"totp_invalid"}`，都**不算**一次失败登录（真正输错密码才计入限流：5 次 / 10 分钟，锁 15 分钟）。验证码按 RFC 6238（SHA-1 / 30 秒 / 6 位）实现，接受前后各一个时间步的偏移。

「登录设备」列出所有未过期会话（设备、登录时间、最近使用、当前会话标记），除当前会话外都能单独吊销；改密会一次性失效其它会话，每个账号最多保留 20 个会话（登录时自动裁掉最旧的）。

## 账号与权限

设置页「账号与安全 → 用户与权限」可以添加账号、改角色、重置别人的密码、删除账号。两个角色：

| 角色 | 能做什么 |
| --- | --- |
| `admin` | 全部：改设置、加相机、删录像、管账号 |
| `viewer` | 只能看：实时、回放、多镜头、事件、相机列表、系统信息；任何写操作返回 `403 {"code":"read_only"}` |

几条规则，都是为了不把自己锁在门外：

- **最后一个管理员不能降级或删除**（`409`）。要换管理员，先把另一个账号升成 `admin`。
- **不能删除自己**（`409`），哪怕还有别的管理员。
- 删除账号会**连带删掉它的所有会话**，已登录的浏览器下一个请求就是 `401`。
- 新建账号和重置密码都要求对方**下次登录改密码**（`must_change_password`），管理员不必把长期口令交给别人。
- 只读账号仍然可以退出登录、改自己的密码、开关自己的两步验证——否则强制改密时就没法自救。
- 只读账号登录后，设置页不会显示「用户与权限」卡片（接口本来就 403，卡片直接隐藏，不给点不动的按钮）。

```bash
# 加一个只读账号
curl -s -X POST "$BASE/api/users" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"username":"gran","password":"at-least-8-chars","role":"viewer"}'

# 改成管理员
curl -s -X PATCH "$BASE/api/users/<id>" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"role":"admin"}'
```

## 监控

`GET /metrics` 输出 Prometheus 文本格式（`text/plain; version=0.0.4`），和界面用的是同一份运行时状态：

| 指标 | 含义 |
|---|---|
| `kanjia_build_info{version,commit,go}` | 正在跑的版本 |
| `kanjia_uptime_seconds` | 进程存活秒数 |
| `kanjia_camera_status{camera}` | 小米状态码，`4` 表示在流 |
| `kanjia_motion_frames_total` / `motion_events_total` / `motion_score` / `motion_changed_cells` | 每路运动检测的帧数、事件数、最近分数、变化格数（0–256） |
| `kanjia_ai_frames_total` / `ai_events_total` / `ai_skipped_still_total` / `ai_dropped_static_total` / `ai_dropped_still_total` / `ai_latency_ms` | 推理帧数、事件数、静止跳过、固定目标抑制、运动门控丢弃、最近耗时 |
| `kanjia_recorder_segments_total` / `recorder_bytes` / `recorder_dropped_total` / `recorder_open` | 录像段数、写入字节、丢帧、是否正在写 |
| `kanjia_storage_total_bytes{path="recordings"}` / `storage_free_bytes` / `recordings_bytes` / `recordings_segments` | 盘容量、可用空间、已入库字节与段数 |
| `kanjia_alerts_open` | 未解除的告警数 |
| `kanjia_webrtc_viewers{lens}` | 这一路的 WebRTC 观看者数（有观看者时才出现） |
| `kanjia_log_entries_total{level}` | 进程启动以来各等级的日志条数，`warn` 持续上涨说明有事在反复发生 |
| `kanjia_event_streams` | 当前打开的 SSE 连接数（安卓客户端的后台提醒就靠它），长期为 0 说明推送没连上 |

这个端点**要求认证**（它会暴露相机 id、存储路径和计数），Prometheus 抓取时带上同一个 token 即可：

```yaml
scrape_configs:
  - job_name: kanjia
    scrape_interval: 30s
    authorization:
      credentials_file: /etc/prometheus/kanjia.token   # 内容是一行 Bearer token
    static_configs:
      - targets: ["192.168.50.20:8600"]
```

值得配的告警规则：`kanjia_camera_status != 4` 持续 5 分钟、`kanjia_alerts_open > 0`、`kanjia_storage_free_bytes / kanjia_storage_total_bytes < 0.05`、`rate(kanjia_ai_events_total[1h]) == 0`（白天没事件通常意味着检测链路断了）。

## 性能

三路 1080p、AI 开、人脸开的一台 N100 上：常驻内存约 **250 MB**，空闲夜晚 CPU **约 11% 单核**（同一场景改动前是 **76%**、350 MB）。

省下来的主要是推理：运动检测先把画面切成 16×16 格比较亮度，**没有任何格子变化时这一帧根本不进 YOLO**，只累加一个 `skipped_still` 计数；有变化才做前向，检测框还要落在变化过的格子上。

### 排除区如何作用于 AI

设置页画出的排除区是**真排除**，两条规则：

1. 排除区内的格子不参与运动判定（既不贡献变化，也不进分母），所以画面上那片区域怎么动都不会触发运动事件；
2. AI 检测框**有一半以上落在排除区里**就丢弃；剩下的框还必须盖住至少一个真的变化过的格子。整帧的变化全在排除区里时，这一帧直接不进模型。

`GET /api/lenses/{id}/zones` 会多返回 `applied`、`mask_bits`、`masked_cells`，告诉你**运行时实际生效的掩码**（不是只存在库里的那份）。镜头没有解码管线时 `applied:false`，设置页也会提示「要等检测打开后才生效」。排除区只影响之后产生的事件，已经录下的历史事件不会因为画了排除区而消失。

接口本身一直很快——同一台机器上 `/api/events?limit=50` 约 8 ms、`/api/detections` 约 4 ms、`/api/preview` 约 16 ms（loopback 实测）。

### 推理后端与线程

设置 → AI 检测里有两项直接作用于 ONNX Runtime 会话：

```yaml
ai:
  provider: cpu          # cpu | openvino
  openvino_device: CPU   # CPU | GPU | AUTO | NPU（只对 openvino 有意义）
  threads: 2             # 0 表示默认 2
```

- **`threads`** 是 intra-op 线程数。三路 1080p、yolo11n 640 输入在这台 N100 上一帧约 **40–55 ms**（2 线程）；线程越多单帧越快，但会和录像、界面抢同一批核心，所以默认只给两个。
- **`provider: openvino`** 只在推理库带 OpenVINO 执行后端时才生效。仓库配套的 `libonnxruntime.so` 是官方 CPU 构建，没有这个后端——选它时日志会写一行 `ai: openvino unavailable, falling back to cpu`，检测照常工作，不会因此变哑。要用上它，得换一份带 OpenVINO EP 的 onnxruntime（镜像里还要装 OpenVINO 运行时），换完 `/api/ai/status` 的 `provider` 会显示 `openvino`。
- `/api/ai/status` 的 `provider`、`threads` 报的是**实际生效**的值，不是配置里写的那个。

### 目标跟踪

检测器每帧只给出一串框，帧与帧之间没有对应关系。`internal/track` 补上这层身份：同一路镜头上，每个对象拿到一个自增的 `track_id`，写进事件的 `detections` JSON：

```json
[{"class":0,"label":"person","score":0.87,"box":{"x":0.379,"y":0.577,"w":0.285,"h":0.198},"track_id":1}]
```

匹配用 IoU（阈值 0.15），并允许「不重叠但中心足够近、尺寸变化不大」的跳跃——2 fps 下走路的人一步能跨过整个框，只认重叠会把人拆成两个身份。连续 5 帧没匹配上才算离开；离开后同一个位置再出现的，是新身份。

两处直接收益：

- **单帧误检不再成事件**：一个框必须在连续两帧里都存在（`aiTrackConfirmHits = 2`）才允许上报，0.5 秒的代价换来把「一帧的阴影/压缩块」挡在门外。挡掉的数量在 `/api/ai/status` 的 `dropped_transient` 与设置页「固定目标抑制」一行里能看到，`/metrics` 里是 `kanjia_ai_dropped_transient_total`。
- **为区域规则铺路**：越线、停留、兴趣区都要求「这是同一个对象在动」，没有轨迹就只能逐帧判断，等于没有规则。

## 已知限制

- 云台方向盘只对 `source: miss` 的相机可用：MIoT spec 没有步进动作，电机通道只在 MISS 会话里。预置位/校准/追踪两种引擎都能用。
- 对讲（音频上行）没做：库没有发送入口，MIoT spec 也没暴露扬声器动作。
- RTSP 只支持 RTP over TCP、单视频轨、H.264/HEVC。
- 车牌识别没做：当前摄像头清晰度不足，OCR 命中率不可用。
- 小狗被判成人这类单帧分类误报仍在：需要真实样本调 `person` 阈值或换更大模型。
- 解码器重启或丢包后，头一两帧是没有画面的灰块（ffmpeg 缺参考帧时的补白）。这些帧现在被直接丢弃并计数（日志 `decode: dropped concealment frames`），不会进运动网格、检测器和事件封面；代价是那一刻的画面变化仍然会记一条运动事件，只是配图是正常的下一帧。

## 开发与发布

```powershell
.\scripts\go.ps1 vet ./...
.\scripts\go.ps1 test ./...
.\scripts\release.ps1 -Tag v0.2.0     # 构建 + 打 tag + 推 main + gh release
```

`release.ps1` 会先校验工作区干净、在 `main`，构建不过就不打 tag。版本号通过 `-X kanjia/internal/version.Version` 注入，`kanjiad --version` 与 `/api/health` 里的 `version` 都能对上；没打 tag 的构建是 `dev`。

`build.ps1` 在编译之前会跑一次编码检查，任何一个文本文件不是干净的 UTF-8（带 BOM、有替换字符、GBK 双重编码、`.ps1` 里混进中文）都会让构建直接失败：

```powershell
py -3 scripts\check_encoding.py
```

这道门槛来自真实事故：v0.1.0–v0.1.8 的 release notes 被 Windows PowerShell 以 GBK 读成乱码，几处 Go 注释里的破折号也曾经被读成 `鈥` 加一个问号。

仓库带 `.github/workflows/{ci,release}.yml`，但**当前账号的 GitHub Actions 被平台禁用**，所以发布走本地脚本；工作流留着，Actions 恢复即生效。

## 文档

- 安装：[docs/install.md](docs/install.md)
- Docker Compose 部署（含切换与回滚、实测开销）：[docs/docker.md](docs/docker.md)
- 迁移与回滚（从 micam + go2rtc + Frigate 切过来）：[docs/migration.md](docs/migration.md)
- 设计取舍与踩坑记录：[docs/design-notes.md](docs/design-notes.md)
- 性能与语言选型（为什么不换 Rust、CPU 花在哪）：[docs/performance.md](docs/performance.md)
