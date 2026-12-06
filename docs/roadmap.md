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
| 运维 | 分时段计划、备份/恢复、诊断包、索引对账、切片补齐、存储巡检、`/metrics` |
| 客户端 | 安卓 APK（手机/电视）：扫网段、登录、2×2 直播、遥控器 |

对照下来，骨架不缺。缺的是「每天都会碰到」的那几处。

## 五个真缺口

### 1. 手机只能看直播 —— 已补（v0.25.0）

商业 NVR 的手机端，第一屏是事件流，不是九宫格：有事推到手机，点开就是那一段回放。
v0.25.0 之后，APK 有了事件页、切片播放和后台通知，这一条算是补上了。

代价：中。服务端要加一条 SSE 推送；安卓要加事件页、切片播放和通知。

### 2. 回放找片段靠猜

现在时间轴上只有 5 分钟分桶的密度条——知道「这一段有动静」，但不知道「是不是我要找的那只猫」。
商业 NVR 的时间轴能悬停预览。

代价：中。服务端按时间点抽帧拼图，前端加一条预览带。

### 3. 没有声音

`internal/media/frame.go` 的 `Frame` 只有视频；`internal/source/rtspsource.go` 不解析音轨；
`internal/runtime/runtime.go:359` 写死 `audio := false`。所以录像无声、直播无声、切片无声。

代价：中。RTSP 源要解第二路 track 并转 AAC，`internal/recorder` 的 fMP4 mux 要加音轨。
米家源取决于 `libmiot_camera_lite` 是否暴露音频——如果不暴露，就明确标注「该来源无音频」，
不静默丢。

### 4. 摄像头参数改不了

ONVIF 只做了发现和取流。改分辨率、帧率、码率、OSD、NTP、红外开关，都得回米家/厂商 App。

代价：中。ONVIF 的 `GetVideoEncoderConfigurations` / `SetVideoEncoderConfiguration` 是标准动作，
但海康、大华、TP-Link 的实现有差异，要按能力探测，不支持的项灰掉并说明原因。

### 5. 磁盘坏了才知道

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

### v0.26.0 回放缩略图条

- 服务端 `GET /api/thumbs/strip?lens=&from=&to=&step=`：按时间点抽帧，拼一张横向长图
  （每格 160×90，最多 20 格），落 `cache/strips/`，一天过期。抽帧复用 `frameAt`。
- 前端 `views/playback.js`：时间轴下加预览带，悬停/拖动显示对应时刻；点击跳转；
  无录像区间显示「无录像」。

### v0.27.0 音频

- `rtspsource.go` 解 AAC/PCMA/PCMU，转 AAC 后与视频一起进 `media.Frame`。
- `internal/recorder` 的 mux 加音轨；事件切片同步带声；HLS 去掉 `-an`，直通档保留原音轨。
- 配置 `storage.audio` 默认开，可关（隐私与约 5% 存储）。

### v0.28.0 管理面

- 摄像头参数页（ONVIF 编码配置 + OSD + NTP；小米走 MIoT spec RPC）。
- 磁盘 SMART 接进告警。
- 审计日志页（`Store.Audit` 已有数据，缺一个界面）。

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
