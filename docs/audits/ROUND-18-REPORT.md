# ROUND 18 报告 — 独立媒体验收、真实浏览器恢复与主辅码流

- 观察与执行时间：2026-12-12 22:30 – 2026-12-13 00:0x（Asia/Shanghai, UTC+08:00）
- 基线版本：v0.36.19（`2d76fba`），生产自 2026-12-11T17:23:24Z 起运行，restarts 0
- 本轮发布：v0.36.20（`278c92e`），2026-12-12 23:44:51 +08:00 切换
- 结论一句话：**相机页的「两个录像结论」修好了并上了生产；B 层（真实码流直接进 Recorder）时间轴验收通过；但视频-only RTSP 源在实时预览里出不了画面，这一条把浏览器恢复、导出取消、共享转码与主辅码流全部卡住——按实记录为 BLOCKED，不写成通过。**

## 一、开工基线与生产巡检（只读）

| 项 | 值 |
|---|---|
| 本地 HEAD | `bd990d2`，工作树干净，`## main...origin/main` |
| `runs/` | 631,182,363 B |
| C: 可用 | 439.45 GB |
| 本地镜像 | `kanjia:v0.36.19`（`e9fcd9b53567`）、`kanjia:v0.36.18`（`eed51342e50c`） |
| 生产镜像 | `kanjia:v0.36.19`，`.Image` `sha256:0045b1070b8a441110e1f03e4280011cdff7742d54f73c99f0399cfc58589fd9` |
| 生产版本 | `kanjia v0.36.19 (2d76fba) linux/amd64 go1.26.12` |
| 镜像内二进制 | sha256 `90824d1daa33989c91d34e97df39f8a4cd8bfebc34183cdc5bc38d3558dd9b54` |
| 回滚镜像 | `kanjia:v0.36.18`（`9846fe9b…`），`-version` → `kanjia v0.36.18 (6b7d33f)` |
| 自动备份 | `kanjia-20261212-000143.db`、`kanjia-20261212-012216.db`（均在） |
| 磁盘 | `/vol5/1000` 196 G 已用 / 733 G 可用 |
| 数据库 | 12,849,152 B |

日志窗口（自容器启动 21 h，`runs/r18/prod-before.txt`）：**ERROR 0，WARN 846**。
分组：`miss: lens disconnected` 556、`upstream ended` 113、`no frames since connect, forcing reconnect` 112、`live: ffmpeg output` 32、`auth: validate failed` 11、`decode: dropped concealment frames` 3、`decode: queue full` 3、`no frames, forcing reconnect` 1、**`alert raised` 1**。
会话 `session start` 66 / `end` 32，`viewer stalled` 0，`record_gap` 0，`write_failed` 0，`ffmpeg=3`。

判读（不夸大）：

- 556 + 113 + 112 条是米家取流侧的断连与重连，集中在三个录制镜头；录制仍在推进（22:30:13、22:31:59 有新分段，22:32:10 三路 open），所以这是**取流抖动**，不是停录。
- `alert raised` 1 条需要与数据库里的告警行对齐（见第五节）。
- `auth: validate failed` 11 条来自本轮之前的截图会话令牌过期，不是用户操作失败。

## 二、截图隐私缺陷（P0）：为什么上一轮「脱敏」其实没生效

Round 17 的截图包里有可辨识的真实画面。根因不是选择器写少了，而是**方法本身不成立**：

- 旧实现给 `video`/`img` 元素加 `.kj-mask::after` 覆盖层。**伪元素不会在替换元素（replaced element）内部渲染**，`<video>`/`<img>` 的内容由浏览器直接绘制，`::after` 根本不出现。于是所有画面、缩略图、时间轴预览全部原样留在 PNG 里。

本轮改成「**画完再盖**」，并且可验证：

1. `RECTS_JS` 在页面里遍历 `video, canvas, img`（自然尺寸或盒子 ≥48 px）、`iframe`、以及带 `background-image: url(...)` 的元素，返回文档坐标矩形；同时收集矩形内**≤40 字符、背景不透明（alpha ≥ 0.85）、面积 ≤25 %** 的后代元素作为「标签」（如镜头名、直播徽标、OSD 时间）。
2. `paint()` 用 PIL 在**已保存的 PNG** 上把每个媒体矩形涂成 `(24,24,24)`，再把标签矩形从原图像素贴回——布局、文字、状态都不改，只有画面被遮。
3. 涂完做**采样校验**：在每个矩形内部取网格点（跳过标签框并留 8 px 边距），要求采样值与遮罩色每通道差 ≤2；不满足就记为 problem，不当作可交付。

生产实测（`runs/r18/probe/`）：相机页 5 个 `img` 矩形、实时页 4 个 `video` 矩形、手机实时页 3 个矩形，全部 `verify.ok=true`、`spread=0`，`overflow_px=0`；镜头名与「直播」徽标仍在原位可读。

另外：设备名与人名替换成稳定化名（`相机N`/`人物N`），`rtsp://`、IPv4、8 位以上十六进制、24 字符以上令牌、`/vol\d+/…` 路径统一替换为 `●●●`；输入框只在内容像标识符时清空（checkbox/radio/range/color 不动）。

## 三、相机列表的「两个录像结论」（KJ-UI-R18-002）

现象（R17 生产截图 + 本轮 BEFORE 复现）：同一路镜头，摘要写「1 路在录像」，镜头标签写「等待画面」，总览页又说「录像中」。

根因：摘要数的是配置（`record=1`），标签数的是 `last_video_ms` 的新鲜度，两个指标都没错，但都被写成了「在录像」。

修复：

- `lensHealth()` 现在返回 已停用 / 未开录像 / 状态未知 / 已开启·未写入 / 正在写入（≤45 s）/ 停写 <多久之前>。
- 摘要改成「N 路已开启录像（M 路正在写入）」，配置数与写入数分列。
- 健康接口失败时显示「状态未知」，不再默认「等待画面」——后者会让操作员去排查一个不存在的故障。

## 四、B 层媒体时间轴验收（KJ-R16-001，本轮唯一 PASS 的媒体项）

不再依赖 RTSP 传输层，直接把真实码流喂进 Recorder：

- 夹具（`runs/r18/build_blayer.sh`）：60 s `testsrc2` 640×360 @25 fps、`-bf 0`、`-g 25`、`-threads 1`、`-x264-params keyint=25:min-keyint=25:scenecut=0:repeat-headers=1:slices=1:sliced-threads=0`，白角闪 0.16 s + 2 kHz 短音每 5 s，AAC 96k。产物 `sync60.mkv`（8,229,532 B）、`sync60.h264`（8,168,578 B）、1,500 个包（1,440 P + 60 IDR，各 60 组 SPS/PPS）。
- 测试（`internal/recorder/blayer_test.go`，未设 `KJ_B_FIXTURE` 时跳过）：按 access unit 切 Annex-B（遇到「当前单元已有 slice、又来了一个 slice」就开新图；两个 slice 之间的 SPS/PPS 归到新单元——这条规则同时消掉了之前 `recorder: no parameter sets in keyframe` 的夹具错误），用 ffprobe 的包时间戳做输入，逐包写入 Recorder，目标分段 20 s。
- 结果：**3 个分段，声明 19,960 ms × 3 = 59,880 ms；真实包跨度 59,960 ms**，差 80 ms（0.13 %），落在 max(1 s, 2 %) 的验收带内。

这条只证明「包进 Recorder 之后时间轴是对的」，**不证明 RTSP 传输层的时钟映射**，两者在报告里始终分开写。

## 五、被一个真实缺陷卡住的四项（KJ-R18-001）

LAB 里起了一路**视频-only** 的 RTSP 源（`medialab.py` 的 `kj-pub1` 只推 `testsrc2`，命令行里没有音频输入）。应用侧却出现：

```
rtsp: audio present lens=…#1 codec=opus rate=48000
live: session start … audio=true
[opus] Error parsing the packet header   (反复)
live: ffmpeg output reason=client err="signal: killed"
```

浏览器里 12 s 内 `videoWidth 0 / readyState 0`（三次独立运行，`runs/r18/live_probe.py`）：**没有音轨的 RTSP 源在实时预览里出不了画面**。

影响面（如实记录，不绕过）：

| 任务 | 状态 | 原因 |
|---|---|---|
| 真实浏览器恢复 E2E（前后台/慢读/生产者退出） | BLOCKED | 该源根本出不了首帧，测不出「恢复」 |
| 导出浏览器取消 | NOT_RUN | 同上，播放页无画面 |
| 共享转码视频-only 门禁 | BLOCKED | 同上 |
| 主辅码流最小原型 | BLOCKED | 需要可用的 RTSP 输入做对照 |

顺带确认了一个正向事实：真实录像里出现 `recorder audio anchored off the video origin offset_ms=525 audio_packets=524`，说明 Round 17 加的锚点上报在生产路径上确实会触发。

## 六、覆盖归因与 open 分段（KJ-R15-001 更正）

- DB 快照：`VACUUM INTO` 到 `/tmp/kj-r17.db`（12,046,336 B），快照时刻 `2026-12-11T17:02:31Z`。
- 24 h 窗口（十个部署时刻全部作为 `deploy_restart` 输入）：每路 **indexed 57,274 s / 57,600 s = 99.4 %**，195 个空洞共 326 s，最长 280 s，`write_errors 0`。除尾部 `index_lag` 275–280 s 外，全部落在部署时刻（2–6 s）。
- 之前被记为「无法解释」的 01:51:45 / 05:13:29 / 06:53:18 三个 3–4 s 空洞，在把这三次部署放进重启列表后**全部归因为 deploy_restart**——它们是重启，不是相机故障。
- v0.36.18 窗口：3,307/3,307/3,302 s / 3,588 s（92.2/92.2/92.0 %），除 5 s 重启外只有尾部 index_lag。
- 尾部证明（`runs/r17/open_seg.sh`）：2026-12-12T01:08:32+08:00 采样 6 s，三路最新文件分别增长 134,918 / 81,144 / 42,467 B，mtime 为当前——尾部是**正在写的分段**，不是停录。
- 新增两条测试锁住语义：`TestStoppedTailIsLabelledButNeverCountedAsCovered`（尾部被标 `index_lag` 但 `IndexedS` 不增加）、`TestOpenSegmentKeepsTheTailProvisional`。

## 七、预览接口的真实 HTTP 验收（KJ-R16-004）

生产真实请求（`runs/r18/…`，不改配置）：录制中的镜头 → `200 image/jpeg`（JPEG magic `ffd8ff`）；空闲镜头 → `503` + `Retry-After: 1` + `{"error":"preview_not_ready"}`；不存在的镜头 → `404`；无令牌 → `401`。
LAB 里另做了状态迁移：同一路镜头在没有解码器时 503，开启检测解出画面后 200——这是 Round 16 审核指出「从未观测到」的那一段。

## 八、门禁

| 门禁 | 结果 |
|---|---|
| `go build ./...` | PASS |
| `go vet ./...` | PASS |
| `go test -count=1 -p 4 ./...` | **31 个包 ok，0 FAIL** |
| `go test -race ./internal/recorder ./internal/coverage ./internal/httpapi` | ok（1.287 s / 1.015 s / 63.697 s） |
| `scripts/check_js_syntax.py` | 20 文件 0 问题 |
| `scripts/check_encoding.py` | 824 文件 0 问题 |
| B 层真实码流测试 | PASS（59,880 vs 59,960 ms） |
| govulncheck | 未重跑（无依赖/工具链变更，按 30 天周期下次执行）——**NOT_RUN** |
| GitHub Actions | **BLOCKED**（HTTP 422，账号级） |

## 九、发布与部署身份

| 项 | 值 |
|---|---|
| 版本 | v0.36.20 |
| commit | `278c92ed4da3c4b50a61c241c85553bd75d668d8` |
| tag 对象 | `078faf96d4605cfe184b5c850674abce55f27ebe` |
| Release | https://github.com/lebond2021/kanjia/releases/tag/v0.36.20（id 479596010，published 2026-12-12T15:41:36Z） |
| 独立二进制 | 20,942,224 B，sha256 `1b431d549b5ba2a14c1d2c9e461431f7cee68226e8c8ce1a892e79a89375652d` |
| `.sha256` 文件 | 86 B，sha256 `5f51781a2c77a590b8ad2fbe2ebe02546863946cf6422e2eab4d39e5f7354fc7` |
| GitHub 资产摘要 | 与本地一致（`sha256:1b431d54…`、`sha256:5f51781a…`） |
| 镜像 config id | `sha256:80a04e46cef6243bbab8e43d31ebb7a49bf5cb6d0a32bdecbf928d6f69c257d8` |
| 镜像内二进制 | sha256 `d38e9d1cedfadc73a30099dd1ab66c06e62fe17e7d8998b10ea601d4fc971910` |
| 镜像 tar.gz | 214,130,972 B，sha256 `ab78e89fbb2bc3111fec805e5440ac9b4a7a3ba87c79d62e51e13bf149395d06` |
| 部署前检查 | 0 failure（备份 `kanjia-20261212-234354.db`，前缀 `951cbf332a9dac50`，磁盘 734 GB） |
| 切换时刻 | 20261212-234451 |
| 部署后检查 | 0 failure（`v0.36.20 (278c92e)`，restarts 0，labels 3→3，segments 9,696，三路在录） |

**独立二进制与镜像内二进制为什么不同**（本轮再次实测）：独立二进制带 `build vcs=git`（`vcs.revision=278c92e…`），镜像里 `docker/Dockerfile:27` 在**没有 `.git`** 的构建上下文里 `go build -trimpath`，因此没有 VCS 戳。源码、flags、工具链、CGO 全同，差异就是这段元数据。镜像 ID 是各守护进程按本地配置对象算的，`RepoDigests=[]`，所以身份用「版本字符串 + 镜像内二进制 sha256 + tar sha256」三件套证明，不拿镜像 ID 跨机器比。

## 十、生产 AFTER 与截图包

- BEFORE：v0.36.19，53 张（其中 2 张 interaction state 标 `not-applicable`，因为当时还没有相机详情与播放模式开关）。
- AFTER：v0.36.20，采集于部署后（见 `runs/r18/ui-production-after/screenshot-index.json`）。
- 每张记录 `source/version/commit/captured_at/viewport/dpr/image_w/image_h/scroll_w/scroll_h/overflow_px/type/state/issue_ids/assertions/masked_rects/masked_px/mask_verify/bytes`，尺寸从 PNG 读、DPR 从浏览器读，遮罩有采样校验。
- Round 17 的截图包**不可分发**：其画面遮罩未生效。本轮另出纠正包（见 `UI-UX-ROUND-18.md` 与 `CLEANUP-ROUND-18.md` 的说明），带 `redaction_reprocessed_at`，不伪装成新采集。

## 十一、本轮没做到的事（如实）

| 项 | 状态 | 卡在哪 |
|---|---|---|
| RTSP 端到端音画同步 | NOT_RUN | 传输层时钟映射未验；B 层已过，C 层未做 |
| 浏览器恢复 E2E | BLOCKED | KJ-R18-001：视频-only RTSP 源出不了画面 |
| 导出浏览器取消 / 混合音轨 | NOT_RUN | 同上 |
| 共享转码门禁 | BLOCKED | 同上 |
| 主辅码流最小原型 | BLOCKED | 需要一个可用的 RTSP 输入 |
| 相机增删改在 LAB 的回归 | NOT_RUN | 时间被 KJ-R18-001 占用 |
| axe 无障碍 | NOT_RUN | 同上 |
| govulncheck | NOT_RUN | 无依赖变更，按周期下次执行 |
| 真实 CI | BLOCKED | HTTP 422，账号级 |

## 十二、资源

本机：`runs/` 见第十三节；容器只保留项目自身；媒体实验累计 < 30 min/次，容器 ≤6，CPU ≤4 核、内存 ≤4 GiB（`docker run --cpus 3 --memory 4g`，`GOMAXPROCS=3`）。
生产：磁盘 196→（部署后）见第十四节；未做任何配置变更。

## 十三、清理（三阶段实测）

见 `docs/audits/CLEANUP-ROUND-18.md` 与 `cleanup-manifest-round-18.json`。

## 十四、下一轮建议

1. 先修 KJ-R18-001（无音轨 RTSP 源被误判成有 opus 音轨 → ffmpeg 解析失败 → 无画面）。这一条修好，浏览器恢复、导出取消、共享转码、主辅码流四项同时解锁。
2. 之后再补 C 层（RTSP + RTCP SR）的时钟映射测量，不要再用「同一台机器上两条连接相减」这种不可比的方法。
3. 覆盖工具把「部署重启」与「真实停录」的判据写进测试，避免下次又靠人工对齐时间。
