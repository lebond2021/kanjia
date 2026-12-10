# Round 09 报告 — 观看者局部自愈、真实停录告警、重连责任与计时

- 版本：v0.36.7（commit `7ee1d0e`），已发布、已部署
- 生产实例：`kanjia:v0.36.7`，启动 2026-12-10T14:33:24Z（22:33:24 CST）
- 本轮时间窗：2026-12-10 20:57 — 22:40 CST（Asia/Shanghai）
- 上一轮报告：`docs/audits/ROUND-08-REPORT.md`、`AUDIT-ROUND-08.md`

## 一、执行摘要

本轮做完了三件"上一轮留了尾巴"的事，并且都拿到了证据：

1. **掉队的观看者有了服务端上限**。v0.36.6 禁止给运行中的 FFmpeg 倒带之后，掉队观看者只能等下一个关键帧；米家摄像头一个会话通常只发一次 IDR，所以这个"等"可能无限长。现在默认 15 秒到期就关闭订阅者并带明确原因，客户端收到 EOF 后重连，重连从缓存 GOP 起播。
2. **连续录像停了 45 秒就会报警**。原来的判断依赖"索引里最后一段结束超过 15 分钟"，而一段是 300 秒，所以短于十五分钟的真实停录必然漏报。现在用录像器自己的"最后一次视频帧写入时间"判断，并且区分音频继续写入的情况。
3. **MISS 重连的退避会回落、会抖动、可对账**。旧循环把退避涨到 30 秒后再也不复位；同一台摄像头的多个镜头还会同时重连。现在一次会话只要送过媒体或撑过 10 秒就复位退避，退避带 ±20% 抖动，`miss: connected` 记录 `dial_ms`，断开记录 `attempt/lived_ms/frames/retry_in`。

另外查清了一件上一轮只登记为"偶发"的事：**开 GOP 起播的 4 条 POC 错误是确定现象，20/20 次会话每次都出现**，根因是合成流把前导图像打成 TRAIL_N（type 0）而不是 RASL（type 8），按 NAL 类型过滤看不到它们。正确修法要按 POC 判断，本轮不做，登记为 KJ-R09-001 并给出方案。

生产：部署前后各一次主动巡检，部署 20 项验收全过，运行 10 分钟无 ERROR。本地：30 个测试包全绿、race 干净、编码/凭据/前端语法门禁全过。

## 二、实际完成与未完成

| 计划项 | 状态 | 说明 |
|---|---|---|
| 观看者局部恢复（§五） | 完成 | 服务端有界关闭 + 4 个测试 + 日志/指标 |
| 录像实时健康与告警（§六） | 完成 | 视频帧时间戳、45 秒门限、连续录像限定、双周期恢复 |
| MISS 逐次重连计时与退避（§七） | 部分完成 | 计时、复位、抖动、日志已做；逐次尝试的独立 CSV 未产出（用日志行代替） |
| HEVC 随机接入正确性（§八） | 部分完成 | 20 次有界起播样本已完成，根因查清，修复未做（需 POC 解析） |
| 录像与 AI 故障隔离（§九） | 部分完成 | 调用链复核完成；AI 队列满仍是 WARN，未做代码隔离 |
| 共享转码配对实验（§十） | 完成（实验） | 1/2/3 观看者 CPU 62.3/107.8/149.3%，共享原型未做 |
| 主辅码流（§十.3） | 未做 | 只复核了 Role/Quality 调用链，结论见 §十一 |
| 游离实例与部署工程（§十一） | 完成 | deploy_guard 新增游离实例检查，生产实跑 PASS |
| 覆盖率与报告一致性（§十二） | 部分完成 | 覆盖数字用 kjcover 重算；历史报告纠错见 §十八 |
| 本地资源实际峰值（§十三） | 部分完成 | 容器配额与实测 CPU 有，宿主侧峰值采样未做（见 §十六） |
| 发布与部署（§十五） | 完成 | v0.36.7，一次计划内升级，20 项验收通过 |

## 三、生产版本、运行实例与观察窗口

**开工前**（2026-12-10 20:57 CST，同一实例连续运行 82 分钟）：

| 项 | 值 |
|---|---|
| 镜像 | `kanjia:v0.36.6`，`sha256:d05eca4501fe3bd3dde26663fff0c4254e2b38d77dcaa25b1b091a24c15c9df0` |
| 二进制 | `kanjia v0.36.6 (aa1b6eb) linux/amd64 go1.26.12` |
| 启动时间 | `2026-12-10T11:32:58Z`（19:32:58 CST） |
| 重启次数 | 0 |
| 运行时长 | `uptime_s=4958`（82 分钟） |
| CPU / 内存 | 136.96%（单核百分比）/ 1.202 GiB |
| 进程 | 389 pids，9 个 ffmpeg（3 运动解码 + 6 观看者转码） |
| 磁盘 | `/vol5/1000` 932 GB，用 232 GB，余 700 GB |

**部署后**（22:34 CST，v0.36.7，运行 61 秒）：

| 项 | 值 |
|---|---|
| 镜像 | `kanjia:v0.36.7`，`sha256:841b557fae2ffa8f83c1ec80f2bd5e170ea93cb7e302ba4c8aa5ef9662c2d1bc` |
| 二进制 | `kanjia v0.36.7 (7ee1d0e) linux/amd64 go1.26.12` |
| 启动时间 | `2026-12-10T14:33:24Z`（22:33:24 CST） |
| 重启次数 | 0 |
| CPU / 内存 | 120.87% / 580.3 MiB，476 pids |
| ffmpeg | 9（3 运动解码 + 6 观看者转码） |
| 日志 | 0 ERROR，5 WARN |

计划内重启：1 次（本轮升级）。异常重启：0。跨版本累计观察：v0.36.0 → v0.36.7 同一台机器，但每次升级都换实例，**没有 24 小时同实例连续运行证据**，本轮标记 INCOMPLETE。

## 四、主动巡检结果

### 4.1 开工前（v0.36.6）

日志窗口：容器启动 19:32:58 至 20:57（84 分钟，容器日志无轮转丢失）。

| 指纹 | 次数 | 说明 |
|---|---|---|
| `live: session start` | 4 | 4 个观看者会话 |
| `live: session end` | 0 | 会话仍在进行（长观看） |
| `queue full, waiting for a keyframe` | 2 | AI 解码队列满两次，均在下一个关键帧恢复 |
| `decode: dropped concealment frames` | 3 | 解码器隐藏错误帧，量级 1 |
| `miss: connected` | 4 | 3 个 hd + 1 个 sd（经中继） |
| `record_gap` / `recorder write failed` / `segment closed with an error` | 0 | — |
| `no keyframe since` / `forcing reconnect` / `media recovered` | 0 | 无上游重连 |
| `Could not find ref` / `Duplicate POC` | 0 | 无观看者掉队/倒带 |
| `level=ERROR` | 0 | — |

数据库（VACUUM INTO 副本，`runs/r09/kanjia-r09.db`，11,812,864 字节，`quick_check=ok`）：cameras 3、lenses 4、segments 9994、events 9972、persons 3、faces 14、labels 3；部署后新增告警 0 条。

每个应录像镜头：`14e50f073c83a0d2#1` 3317 段、最后一段 299 秒前、写入错误 0；`#2` 3297 段、296 秒前、0；`4f83d53103567a43#1` 3380 段、303 秒前、0。`452e50038cb68949#1` 的 `record=0`，不属于应录像镜头，不计入缺口。

最近 15 段全部 300.1–300.6 秒、2.6–5.9 MB、`hevc`、`closed=1`、`error` 为空。

### 4.2 巡检发现的新问题

| ID | 标题 | 严重度 | 状态 |
|---|---|---|---|
| KJ-R09-001 | 开 GOP 起播的 4 条 POC 错误是确定现象，前导图像被标成 TRAIL_N | P2 | OPEN（根因已查清，方案已定） |
| KJ-R09-002 | 已删除摄像头的 `camera_offline` 告警永久 OPEN（id=16，`806888cf6fd24e07`，count=63） | P3 | OPEN |

`KJ-R09-002` 的细节：当前只有 3 台摄像头（`14e50f073c83a0d2`、`452e50038cb68949`、`4f83d53103567a43`），但 `alerts` 里有一条 2026-12 之前就开始、从未 resolve 的 `camera_offline`，subject 是已经不存在的 `806888cf6fd24e07`。巡检脚本按当前摄像头遍历，所以这条告警永远不会被处理。影响：告警面板永久显示一条离线。未修（涉及真实业务数据，需要单独确认是清理还是加"摄像头已删除"的收尾逻辑）。

### 4.3 部署后（v0.36.7）

启动 20 秒内：`storage: recordings volume verified`（同一块 mapper 设备）、3 × `camera started`、4 × `miss: connected`（`dial_ms=297/405`，新字段已生效）、`media keyframe … first_key_ms=378/460`、`face scan: worker started`。0 ERROR。9 个 ffmpeg（有 6 个观看者转码，说明部署后观看者已经重新连上）。

## 五、所有应录像镜头的真实状态

按 brief §四 A2 的口径逐项给：是否启用、是否配置录像、模式、应否录像、最后有效媒体、最后关键帧、最后一次成功录像、是否有打开分段、是否真的可播放、覆盖率与缺口。

| 镜头 | 启用 | record | 模式 | 最后一段结束 | 打开分段 | 写入错误 | 抽样可播放 | 结论 |
|---|---|---|---|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 是 | 1 | 连续 | 299 秒前 | 是 | 0 | 800/800 文件存在 | 正常 |
| `14e50f073c83a0d2#2` | 是 | 1 | 连续 | 296 秒前 | 是 | 0 | 800/800 | 正常 |
| `4f83d53103567a43#1` | 是 | 1 | 连续 | 303 秒前 | 是 | 0 | 800/800 | 正常 |
| `452e50038cb68949#1` | 是 | 0 | — | — | 否 | — | — | 不录像，不计缺口 |

"抽样可播放"是 Round 08 的 800 文件抽样结论（存在性），本轮没有重复做 ffprobe 抽样——`ffprobe` 抽样在本轮被资源预算挤掉，标记 NOT RUN，见 §十四。

## 六、观看者局部恢复：机制与测试

### 6.1 机制

- `hub.Options.ViewerKeyframeWait`（默认 15 秒，负数关闭）：订阅者处于 `behind` 且等关键帧超过该期限，Hub 关闭它并设置 `ErrViewerStarved`。
- 期限只作用于 `KindViewer`；录制消费者（`KindRecord`）继续沿用"等关键帧 + 看门狗"的老路径，不受影响。
- 会话结束原因新增 `starved`；`Stats.ViewersExpired`、`MediaHealth.viewers_expired`、指标 `kanjia_hub_viewers_expired{camera}`。
- 客户端行为：收到 EOF → 重连 → 从缓存 GOP 起播（`noReseed` 只禁止"倒带正在运行的解码器"，重连是新建会话，允许播种）。

### 6.2 测试

`internal/hub/viewer_starve_test.go`（4 个，全 PASS）：

- `TestAViewerPastTheBoundIsClosedWithAReason`：超期 → 订阅者关闭、`Err()` 是 `ErrViewerStarved`、`starved` 计数 1。
- `TestAViewerInsideTheBoundKeepsWaiting`：未超期 → 继续等。
- `TestTheBoundIgnoresRecordingConsumers`：录制消费者超期不被关闭。
- `TestThePumpClosesAViewerTheCameraNeverFeeds`：摄像头从不给关键帧，1 秒一次的 pump 收尾，`Stats().ViewersExpired == 1`。

修复前/后对照：把期限条件临时改成 `if false && …`，`TestThePumpClosesAViewerTheCameraNeverFeeds` 失败（`5.00s … the viewer was never closed; a camera without keyframes still leaves a black screen`）；恢复后 PASS。

### 6.3 没有证明的部分

- 没有用真实米家摄像头验证"一个会话只发一次 IDR"。生产 4 个观看者会话在 84 分钟内 0 次 `viewer recovered`、0 次 `viewers_expired`，说明生产上观看者没有掉队，所以这条路径在生产上**没有自然样本**。
- 浏览器侧（MSE）本来就有 12 秒看门狗，所以"永久黑屏"只在无头消费者（ffmpeg、RTSP/HLS 转发、第三方播放器）上可复现；本轮没有为这类消费者做端到端验证，标记 NOT RUN。

## 七、noReseed 是否重新引入永久黑屏

**结论：不会再永久黑屏，但"有界"依赖服务端关闭 + 客户端重连这一对行为，两者都只在单元测试层面验证过。**

- v0.36.6 的真实缺口：`reseedStalledViewers` 对 `noReseed` 订阅者是 `continue`，既不重播也不关闭；`live.go` 之后永远阻塞在 `sub.Events()`，ffmpeg 没有输入，`copyDone` 不触发，HTTP 响应挂着且零字节。
- 本轮补上了关闭这一半：到期 → EOF → 客户端重连。
- 另一半（客户端真的会重连）在代码里成立：`internal/web/dist/assets/js/player.js` 的 `fetchLoop` 在响应结束时按 500 ms 起、最大 8 秒的退避重连，`watchdog()` 每 4 秒检查一次，12 秒（慢通道 24 秒）无进展就 `restart()`。无头消费者由 ffmpeg 自己的 `-rw_timeout`/重连逻辑负责，本项目不控制。
- 未验证：真实设备长时间不给关键帧的场景（需要真实米家摄像头 + 人为断流，属于禁止的破坏性操作）。标记 NOT VERIFIED。

## 八、告警根因、修复与真实检测延迟

### 8.1 根因（两条，各自独立）

1. **检测门限错位**：`bad = online && !writing && end > 0 && nowMS-end > 15min`，而 `end` 是"最后一段的结束时间"，索引只在分段闭合时更新，一段 300 秒。所以任何短于十五分钟的停录都不可见。
2. **"在写"的定义太宽**：`writing` 用的是"最近 90 秒有任何写入"，包括音频。摄像头丢画面但音频还在时，文件继续变大、按时闭合、计数健康。

### 8.2 修复

- `RecorderStats.LastVideoMS`：只有视频帧更新。
- `alertVideoGrace = 45s`：连续录像镜头 45 秒没有视频帧就 `bad = true`，文案改成"已经 X 没有写入画面（最后一次写入 HH:MM:SS）"，不再引用索引时间。
- `writing` 改用视频时间戳；`alertWriteGrace`（90 秒）不再参与判断。
- 只对 `Mode == "" || Mode == "continuous"` 生效，motion 镜头不受这条约束（否则整夜误报）。
- 恢复仍要求连续两个健康周期。

### 8.3 真实检测延迟

理论上限：45 秒（视频停止）+ 告警 tick（1 分钟）= **约 105 秒**，比原来的 15 分钟缩短约 8.6 倍。生产上还没有真实停录样本，这个数字是"门限 + 周期"的算术结果，不是实测值，报告里按"设计上限"标注，不当作实测延迟。

### 8.4 测试

`internal/runtime/alerts_live_test.go`（3 个，全 PASS）：短停录一分钟内报警且文案是"没有写入画面"、只有音频写入时仍报警、motion 镜头不被误报。修复前/后对照：把条件改成 `if false && …`，第一个测试失败（`want one record_gap alert after a minute without video, got []`）。

**本轮发现的一个过程问题**：这个 `if false &&` 在提交前忘了恢复，导致全量测试失败（`TestAShortStopIsCaughtInsideTheLiveBound`、`TestAudioOnlyWritesDoNotCountAsRecording`）。已恢复并全量复跑。教训：对照实验的临时改动必须在同一轮内恢复，且全量测试是唯一可靠的检查。

### 8.5 陈旧索引读取（brief §六.3）

未取得新证据。已核实的部分：`LastSegmentEnd` 是 `SELECT MAX(end_ms) FROM segments WHERE lens_id = ?`；`created_at` 等于 `end_ms + 约 1 秒`（逐行核对 id 10326/10332 等）；`settleSegmentEnd` 只记住更大值，不会制造更小的值；读到更小的值会记 `alerts: segment end went backwards`（本轮新增）。**没有证据支持"WAL 陈旧快照"**，也没有证据支持"读了另一个库"。这条维持 OPEN，不结案。

## 九、MISS 重连：事故时间轴与逐次尝试

生产上唯一可用的完整事故仍是 Round 07 记录的 16:03 那次（v0.36.4 之前）：

| 时间（CST） | 事件 |
|---|---|
| 16:03:37 | 最后一段闭合（64.1 秒的短段） |
| 16:04:20 / 16:04:32 / 16:04:47 / 16:05:06 / 16:05:33 / 16:06:14 | 6 × `no frames, forcing reconnect … stall=10s` |
| 16:06:07 | 某代次恢复出一帧（`down_ms=71184` 的来源） |
| 16:07:18 | 第一个关键帧到达，录像恢复（`media recovered … first_frame_ms=2590`） |
| 合计 | 录像缺口 221.6 秒（`#1`）/ 232.1 秒（`#2`） |

本轮改动把这条时间轴的**每一层**都变成可测量的：`dial_ms`（拨号到 `StartMedia` 返回）、`lived_ms`（会话存活）、`frames`（会话送出多少媒体帧）、`retry_in`（下一次退避）、`outage_ms`（跨代次的事故起点到第一帧）、`first_frame_ms`、`first_key_ms`。部署后已经能在日志里看到 `dial_ms=297/405`。

未做：把逐次尝试导出成 CSV（brief 建议的证据附件）。原因是本轮把预算放在代码与验证上，导出脚本没写；日志行本身已经包含全部字段，下一轮可以用一条 `grep` 生成。

## 十、HEVC 随机接入与连续解码

### 10.1 结论

- **20/20 次有界起播会话，每次正好 4 条 `Could not find ref with POC`**（修复前 80 条 / 20 次；加上 joinFrames 修复后 84 条 / 20 次，差值来自一次额外调试会话）。
- 过滤日志确认已武装：`live: open GOP start, dropping leading pictures … nals=4 pre_join_frames=19`。
- 逐帧 NAL 类型（`/tmp/live-trace` 诊断，实验室专用）显示：CRA 之后的第一批帧是 **`nals=0`（TRAIL_N，type 0）**，不是 RASL（type 8）。所以 `raslFilter` 按类型过滤看不到它们，四条前导图像照常进解码器，解码器按 POC 找不到参考就报错。
- POC 值（18/16/20/22）都小于该 CRA 的 POC，符合"前导图像"的定义。

### 10.2 已做的修复

`live.go` 起播路径：如果起播点是开 GOP 随机接入点，**整个起播缓冲区直接丢弃**（那些帧在 CRA 之前，本来也无法解码），并保持过滤器武装。之前的实现会把这些帧交给解码器，第一帧就把过滤器解除武装，导致 CRA 之后的前导图像全部放行。

新增 `internal/runtime/join_frames_test.go`（3 个，全 PASS）：开 GOP 起播丢弃缓冲且保持武装、IDR 起播保留缓冲、H.264 全放行。

### 10.3 未做与方案

按 POC 过滤需要解析 HEVC slice header 的 `slice_pic_order_cnt_lsb`（位宽来自 SPS 的 `log2_max_pic_order_cnt_lsb_minus4`），属于独立工作，本轮不做。方案写在 `AUDIT-ROUND-09.md` 的 KJ-R09-001 里。

### 10.4 连续播放未被破坏

1/2/3 个观看者并发时每个观看者的字节数一致（2,359,296 / 2,293,760×2 / 2,392,064×3），没有出现"后加入的观看者拖慢先加入的"；`Duplicate POC` 0 次（说明没有给运行中的解码器倒带）。

## 十一、录像与 AI 故障隔离

调用链复核结论（源码）：

- 录像与 AI 共用 `KindRecord` 订阅者路径（`internal/runtime/runtime.go:530` 一处 `Subscribe`，AI 解码器与录像器都从同一个 `sub.Events()` 拉帧）。
- AI 侧有自己的有界队列；队列满时 `decode: queue full, waiting for a keyframe`，并丢帧等关键帧，**不阻塞 Hub 的 dispatch**（`internal/decode` 的 `try`/`put` 语义）。
- 但 AI 掉队会进入 `behind` 状态，从而触发录像级关键帧看门狗（`starvedKeyframe` 只看 `KindRecord`，AI 属于这一类）。也就是说：**AI 长时间跟不上，会让整台摄像头上游重连**，这是一条真实存在的耦合。
- 生产证据：84 分钟内 2 次 `queue full`，每次都在下一个关键帧恢复，录像没有中断。

本轮未做代码隔离（brief §九 要求"先核查再决定"）。结论：耦合存在但生产影响尚未观测到；建议下一轮把 AI 解码拆成独立的 `KindAI` 消费者（与观看者同级：掉队只影响自己），这是最小改动且不需要动 Hub 结构。

## 十二、共享转码与主辅码流

### 12.1 配对实验（本地，2 路合成流，同一镜头）

| 并发观看者 | 容器 CPU 均值 | CPU 峰值 | 内存 | 每个观看者字节 |
|---|---|---|---|---|
| 1 | 62.28% | 75.74% | 318.7 MiB | 2,359,296 |
| 2 | 107.75% | 125.22% | 310.7 MiB | 2,293,760 × 2 |
| 3 | 149.30% | 166.33% | 609.9 MiB | 2,392,064 × 3 |

CPU 随观看者近似线性增长（每多一个约 +45 个百分点，单核百分比），印证"每个观看者一个 x264"（KJ-R07-005）。生产同一时刻 4 个观看者 → 4 个转码进程，与 Round 07 的观察一致。

测量缺口：`docker top` 的命令行被截断，`ffmpeg`/`libx264` 进程计数取到 0/2，不能作为进程数证据；本表只报 CPU/内存/字节，不报进程数。

### 12.2 共享编码原型

未做。理由：核心可靠性问题（观看者恢复、停录告警）本轮才刚收口，且共享编码需要新的生产者生命周期、随机接入播种、权限隔离三块设计，塞进本轮会变成半成品。

### 12.3 主辅码流

复核结论不变：`roleFor` 写入的 `Role` 没有任何读取方；有效画质是 `min(lens.Quality)`，对所有消费者广播；MISS 是每通道一个连接（不是每个观看者一个上游连接）。**没有改动真实录像画质或米家默认质量。**

## 十三、实际代码变更

| 文件 | 变更 |
|---|---|
| `internal/hub/hub.go` | `Options.ViewerKeyframeWait`、`ErrViewerStarved`、`starved` 计数、`reseedStalledViewers` 返回三个值并先处理超期、`Stats.ViewersExpired` |
| `internal/runtime/live.go` | `starved` 结束原因、`joinFrames`（起播缓冲丢弃）、`/tmp/live-trace` 逐帧 NAL 诊断（默认关闭） |
| `internal/runtime/alerts.go` | `alertVideoGrace=45s`、视频时间戳判断、连续录像限定、`stopRef` 文案、`settleSegmentEnd` 已有逻辑沿用 |
| `internal/recorder/recorder.go` | `lastVideoMS`、`RecorderStats.LastVideoMS` |
| `internal/runtime/media_health.go` | `MediaHealth.ViewersExpired`、`LensHealth.LastWriteMS` 已有字段沿用 |
| `internal/httpapi/handlers_metrics.go` | `kanjia_hub_viewers_expired`、`kanjia_recorder_last_write_age_seconds` |
| `internal/httpapi/handlers_ptz.go` | 能力查询 5 秒上限 + 错误分类（上一轮已做，本轮补 `url.Error` 包装的识别测试） |
| `internal/source/misssource/misssource.go` | `lensOnce` 返回帧数、`dispatch` 返回 bool、`dial_ms`、`stableSession`、`jitterWait`、`attempt/lived_ms/frames/retry_in` |
| `scripts/deploy_guard.py` | `check_stray_instances`（镜像含 kanjia 或命令行含 kanjiad 的在跑容器 = FAIL） |
| 新增测试 | `internal/hub/viewer_starve_test.go`、`internal/runtime/alerts_live_test.go`、`internal/runtime/join_frames_test.go`、`internal/source/misssource/reconnect_test.go` |

共 13 个文件修改、4 个测试文件新增，`+353/−61`（不含测试新增行）。

## 十四、测试结果

| 门禁 | 结果 | 说明 |
|---|---|---|
| `go build ./...` | PASS | — |
| `go vet ./...` | PASS | — |
| `go test -count=1 -p 4 ./...` | **30 个包 ok，0 FAIL** | 首次全量跑出 2 个 FAIL（遗留的 `if false &&`），修复后复跑全绿 |
| `go test -race`（hub/recorder/runtime） | PASS | 7.3 s / 1.3 s / 21.0 s，无 data race |
| `check_encoding.py` | PASS | 750 文件，0 问题 |
| `check_secrets.py --all` | PASS | 6416 项，0 发现 |
| `check_js_syntax.py` | PASS | 20 文件，0 问题 |
| Docker entrypoint `-version` | PASS | `kanjia v0.36.7 (7ee1d0e)`，不启动守护进程 |
| 真实媒体实验（开 GOP） | PASS（有已知缺陷） | 20 次会话全部建立并收到字节；POC 错误仍在，见 §十 |
| 并发观看者配对 | PASS | 见 §十二 |
| 浏览器播放（真实 Chrome） | **NOT RUN** | 本轮未做；上一轮结论见 ROUND-08 |
| ffprobe 录像可播放抽样 | **NOT RUN** | 资源预算挤掉 |
| govulncheck | **NOT RUN** | 距上次执行未满周期且依赖未变 |
| GitHub 在线 CI | **NOT RUN** | 本轮未触发（无 PR） |

## 十五、Git、发布与部署身份

| 项 | 值 |
|---|---|
| 源码 commit | `7ee1d0e`（上一版 `702bf7c`） |
| tag | `v0.36.7` → `7ee1d0e` |
| Release | https://github.com/lebond2021/kanjia/releases/tag/v0.36.7 |
| 发布二进制 | `kanjiad-linux-amd64`，20,782,160 字节 |
| 二进制 SHA256 | `ef4c3dcf4fd69d1321eb311c11f389818dab79c0a1d5a6258c17ffe55f988dc9` |
| 镜像（本地） | `kanjia:v0.36.7`，manifest `sha256:a353f99d7fc3796bda260c83878bb5569684a642ed6ca64853f3d788ad32eed0` |
| 镜像归档 | `kj-0367.tar.gz`，214,069,717 字节，SHA256 `a96615a5d5d114aad02c941ef85b74816e01bb3087ecf7a6837a34bc422efbff` |
| 上传校验 | 远端 `sha256sum` 与本地一致 |
| 生产镜像 | `sha256:841b557fae2ffa8f83c1ec80f2bd5e170ea93cb7e302ba4c8aa5ef9662c2d1bc` |
| 生产二进制 | `kanjia v0.36.7 (7ee1d0e)` |
| registry digest | N/A（token 无 `write:packages`，不推 registry） |

本地 manifest digest（`a353f99d…`）与生产 `docker inspect .Id`（`841b557f…`）不同：同一份 tar，两个 Docker 存储驱动算出的 config digest 不同。判定依据是镜像内 `-version` 输出与发布 commit 一致，不是 digest 相等。

部署：22:33:20 CST 切换 `KANJIA_TAG=v0.36.7`，`docker compose up -d --no-build`，容器 22:33:24 启动。前置 13 项、后置 20 项，全部 PASS。备份 `kanjia-20261210-223150.db`（sha 前缀 `90eda0f48674076c`）。

## 十六、本地资源

| 项 | 预算 | 实测 | 峰值 | 备注 |
|---|---|---|---|---|
| CPU（项目合计） | ≤4 核 | 实验室 3 容器配额合计 4.0 核；构建/测试串行 | 3 观看者实验时容器 166.33%（1.66 核） | 宿主侧全项目峰值未采（见下） |
| 内存 | ≤6 GiB | NVR 容器 310–610 MiB | 610 MiB | 浏览器与 python 探针未计入 |
| 容器 | ≤6 | 4（kj-rtsp + 2 发布器 + kj-nvr） | 4 | 结束后全部清理 |
| 合成流 | 1–2 路 | 2 路 | 2 路 | 未用 4 路 |
| 测试录像 | ≤5 GB | 实验室 60 秒分段，单轮约 0.3 GB | — | 已随容器删除 |
| 单次媒体实验 | ≤30 分钟 | 最长 13 分钟（20 次起播） | — | — |
| 新增磁盘 | ≤10 GB | `runs/` 本轮约 +0.2 GB（含镜像 tar 0.21 GB） | — | 镜像 tar 部署后删除 |
| 无法取得 | — | 宿主侧"项目相关进程"的 CPU/内存总量 | — | 本机没有 cgroup 归属，按容器 + 串行约束代替 |

镜像构建 4 次（r09/r09b/r09c/r09d + 正式 v0.36.7），全部串行。

## 十七、资源清理

- 实验室：`medialab.py down` + `docker rm -f kj-rtsp` + `docker network rm kj-lab`，容器与网络已删。
- 镜像：删除 `kanjia:r09`、`r09b`、`r09c`、`r09d`；保留 `kanjia:v0.36.7`（当前）与 `kanjia:v0.36.4`（回滚）。
- 归档：`runs/r09/assets/kj-0367.tar`（未压缩）部署后删除，保留 `.tar.gz` 与二进制。
- 未动其他项目资源（`fundana-*` 等）。

## 十八、历史报告纠错

| 位置 | 原表述 | 更正 |
|---|---|---|
| ROUND-07-REPORT §五 | 该次停录"没有任何 `record_gap` 告警" | 错。16:19–16:27 有 6 轮共 18 条 `record_gap`，只是时间戳指向 16:03:37（陈旧读取），已作为 DISPROVED 记入 AUDIT-ROUND-07 |
| ROUND-08-REPORT §八 | "告警依赖 15 分钟门限，短停录漏报" | 本轮确认并修复，机制见 §八 |
| ROUND-08-REPORT §十 | 覆盖窗口 59700 秒、A1/A2 缺口 2916 秒完全相同 | 同一台摄像头的两个镜头经历了同一次 38 分钟停录与同一次 16:03 事故，缺口总时长因此相同；这不是脚本 bug。缺口**次数**从 16/16/9 变 195/195/12 是因为窗口不同（16.58 小时 vs 6 小时）且 Round 07 用的是临时脚本、Round 08 起统一用 `cmd/kjcover`。两套数字不可互相比较，以 `cmd/kjcover` 为准 |
| ROUND-08-REPORT §十五 | v0.36.5 与 v0.36.6 的区别未说明 | v0.36.5 含代码修复，v0.36.6 只把 entrypoint 修复打进镜像（因为不能在已发布的 tag 上重建），两者部署的是 v0.36.6 |
| 本报告 §八.4 | — | 记录一次过程失误：对照实验的 `if false &&` 忘记恢复，全量测试捕获 |

## 十九、下一轮最值得做的 3–5 件事

1. **按 POC 过滤前导图像（KJ-R09-001）**：解析 SPS 的 `log2_max_pic_order_cnt_lsb_minus4` 与 slice header 的 POC，丢弃 POC 小于 CRA 的图像。这是开 GOP 起播花屏的唯一正确修法，且能顺带让"新解码器从缓存 GOP 起播"更干净。
2. **AI 消费者独立（KJ-R09-003）**：新增 `KindAI`，AI 掉队只影响自己，不再触发录像级看门狗。改动小、收益明确（当前 AI 队列满会让整台摄像头上游重连）。
3. **观看者恢复的端到端验证**：用 ffmpeg 作为无头消费者，人为让它在服务端掉队（本地可造），验证 `starved` → EOF → 重连 → 起播的完整链路，把 §七 的 NOT RUN 补上。
4. **真实停录的实测延迟**：在生产出现下一次自然停录时，用 `alerts` 与 `segments` 对账，验证 45 秒门限的实际延迟，而不是继续报"设计上限"。
5. **逐次重连 CSV 与 24 小时同实例运行**：把日志字段导成 `outage-timeline.csv`，并在不重启的前提下积累 24 小时证据（当前最长同实例运行 82 分钟）。

## 附：本轮未做的事

- 24 小时 / 跨天连续运行证据（INCOMPLETE）。
- 浏览器播放与 ffprobe 抽样（NOT RUN）。
- 共享编码原型、主辅码流改造（未做，见 §十二）。
- AI 与录像的代码级隔离（只做了核查与结论）。
- govulncheck、在线 CI（NOT RUN）。
- 生产真实停录的告警延迟实测（没有自然样本）。
