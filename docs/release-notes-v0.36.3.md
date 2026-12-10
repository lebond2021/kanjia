# v0.36.3 — 看画面的人不再能把整台摄像头拽下去；断流按会话代次计量

发布日期：2026-12-10
上一版本：v0.36.2

## 一、这版修的是什么

v0.36.2 的关键帧看门狗解决的是"消费者等一个永远不来的关键帧"。它的判据是"有订阅者落后且 30 秒内没等到关键帧，就重启上游会话"。

这个判据没有区分**是谁**在落后。录像、AI 解码、HLS、RTSP 转发、浏览器直播都是 Hub 的订阅者，走同一条路径。于是一个网络慢的手机打开直播、落在 GOP 中间、迟迟等不到关键帧，30 秒后就会触发整台摄像头重连——而那台摄像头的两个镜头会一起断录，包括与这个观看者毫无关系的录像。

这不是理论风险：v0.36.2 在生产上停录 38 分钟的那次，触发点就是解码器掉队。当时掉队的是录像自己，所以重启上游是对的；换成观看者掉队，重启代价一样，但收益是零——观看者要么自己重连，要么干脆不看，录像不该陪着断。

## 二、修法：订阅者分两类

- `hub.KindRecord`（录像、AI 解码）：默认类型，仍然受关键帧看门狗保护——它们是"必须持续拿到帧"的消费者。
- `hub.KindViewer`（HLS / RTSP 转发 / WHEP / 浏览器直播）：**不参与**关键帧看门狗。落后就落后，恢复手段是它自己的订阅者级别重连（或客户端重新拉流），不会让上游会话重启。

`Subscribe` 保持原语义（`KindRecord`），新增 `SubscribeViewer`，所以旧调用不会因为这次改动行为反转。四个观看路径已切到 `SubscribeViewer`：`internal/runtime/live.go`、`hls.go`、`rtsp.go`、`webrtc.go`。

**回归证据**：把 `starvedKeyframe()` 里的 `if sub.kind != KindRecord { continue }` 去掉，`TestViewerStarvationNeverRestartsTheCamera` 立刻失败——`upstream opened 2 times, want 1: a viewer must not restart the camera`；加回去通过。8 个用例覆盖：观看者饥饿不重启上游、录像饥饿仍会重启、观看者停滞但录像继续写、关键帧释放停滞消费者、消费者关闭后状态清理、`Subscribe` 默认是录像类型、重复拥塞不反复重连、`Hub.Close()` 会断开全部消费者。

## 三、断流计时换成"会话代次"，不再看字节数

Round 04 的重连测试用"录像字节数停止增长"来猜断流。这个口径是坏的：录像字节只在分段**闭合**时才变（默认 300 秒一段），所以它测出来的 `stopped_s` 是 0.02 秒。20 次重连的报告说"恢复 0.05–0.56 秒"，而同一批重连里日志记的是另一回事。

现在每个会话代次记录三个时刻：上一代最后一帧、本代会话建立、本代第一帧。第一帧到达时打一行：

```
INFO msg="media recovered" camera=<id> gen=<n> down_ms=575 first_frame_ms=5762
```

样本（本地合成 RTSP 流，20 次重连，每次重启推流进程）：

| 指标 | 含义 | 20 次实测 |
|---|---|---|
| `down_ms` | 上一代最后一帧 → 本代会话建立 | 566–620 ms（均值 ≈575）|
| `first_frame_ms` | 会话建立 → 本代第一帧 | 5711–5874 ms（均值 ≈5.7 s）|
| 合计 | 这次断流实际丢了多少媒体 | ≈6.3 s |

差的这 5.7 秒不在"重连"，在**新会话出第一帧**：RTSP 源 ffmpeg 需要建连、探测、等一个完整 GOP。旧口径把这 5.7 秒整个漏掉了，因为它只盯着"字节有没有动"。生产上米家会话的这个数值不同（走 CS2/P2P，与 RTSP 无关），所以报告里两者分开写，不互相套用。

## 四、新增指标：能看见"在线但没在录"

以前"摄像头在线"和"录像正常"在监控上区别不大：`kanjia_camera_status` 只说明会话建立了。新增：

| 指标 | 用途 |
|---|---|
| `kanjia_hub_keyframe_age_seconds` | 上游最后一个关键帧距今多久；持续增长 = 这个镜头的关键帧断了 |
| `kanjia_hub_record_consumers` | 录像/AI 订阅者数量（正常应 ≥1）|
| `kanjia_hub_viewers` / `kanjia_hub_viewers_stalled` | 观看者数量与其中停滞的数量 |
| `kanjia_hub_down_ms` | 本代断流时长（未发生为 -1）|
| `kanjia_recorder_waiting_keyframe` | 录像器正在等关键帧（不是"在写"）|
| `kanjia_recorder_segment_errors_total` | 分段关闭时的 flush/close 错误数 |

`GET /api/cameras/health` 同步补了这些字段，`queue`/`worker` 之外现在能看到"这台摄像头到底有没有在用可用帧喂录像"。

## 五、部署前自动检查：不再靠人记得备份

v0.36.0 第一次部署时，镜像里残留的 `KANJIA_DATA_DIR=/data` 覆盖了配置，程序对着空库启动并创建了新管理员。当时靠看日志发现、立刻回滚，没有写坏真实数据——但这属于"运气好 + 人警觉"，不该是流程。

新增 `scripts/deploy_guard.py`：

- `pre`：配置里的 `data_dir`、数据库存在与 `quick_check`、业务表齐全、摄像头/分段数量、`storage_identity` 与当前挂载是否一致、磁盘余量、上一可用镜像 ID，可选 `--backup` 顺带做 `VACUUM INTO`。生产实测 10 项 PASS。
- `post`：运行版本与 commit、容器状态与重启数、**是否出现 `first administrator created`**（空库信号）、`data_dir`、模型加载、`quick_check`、业务计数与升级前对比、最新分段距今多久（录像是否在推进）、近 10 分钟 ERROR 数。

任一 FAIL 就不升级 / 视为验收未通过。命令与判读见 `docs/production-runbook.md` 第二、四节。

## 六、生产录像索引对账：Round-05 那个"3276 条缺失"是测量错误

Round-05 报告写过"单镜头 3412 条索引、3276 条指向缺失文件、缺失率 96%"。本轮做了只读对账（`file:...?mode=ro`，不写库）：

| 镜头 | 索引行 | 文件 | 缺失行 |
|---|---|---|---|
| lens A#1 | 3329 | 3330 | 0 |
| lens A#2 | 3308 | 3309 | 0 |
| lens B#1 | 3391 | 3392 | 0 |
| 合计 | 10028 | 10031 | 0 |

多出来的 3 个文件就是三个**正在写**的分段（有文件、还没落库，正常）。`PRAGMA quick_check` = ok。

结论：没有需要修复的失效索引，也没有执行任何删除或修改。Round-05 的数字来自"按多天窗口数索引行、按单天目录数文件"，是我自己的统计错误。索引先行删除的顺序（v0.36.1 引入）继续保留，作为预防。

## 七、升级注意

- 只加代码，无 schema 变更；旧二进制可以读新库，回滚只换镜像。
- 一次计划内重启；升级窗口内录像中断约 10–30 秒。
- 观看者不再触发上游重连是**行为变化**：如果你依赖"打开网页把卡住的摄像头踢活"，请改用 `POST /api/cameras/{id}/restart`（或重启容器）。刻意保留这个副作用会是更糟的设计。
- 生产镜像仍用 `docker save` + `docker load` 分发（token 无 `write:packages`），没有 registry digest，记录为 N/A。

## 八、测试与验证

- 全量 Go 测试、race（hub / recorder / runtime / store / httpapi）、编码与凭据检查见 `docs/audits/ROUND-06-REPORT.md` 第六、七节。
- 媒体路径：本地合成 RTSP 流（H.264 + HEVC）跑 20 次重连，20/20 恢复，0 次 `no keyframe since`、0 次 `record_gap`、0 次写入失败。
- 慢消费者实验**没有**复现出观看者饥饿（1 KB/s 拉 45 秒，缓冲全吃下了，`viewers_stalled` 始终 0），所以"观看者不拖累录像"的证据是单元测试，不是这次实验——报告里按这个写。

## 九、已知限制

- 观看者隔离只有单元测试证据，没有生产复现样本；生产上观看者本来也不多。
- 主辅码流分离仍未做（`Role` 写了没人读，实际质量取 `min(lens.Quality)`），继续留到独立版本。
- 生产带载（多观看者 + 回扫同时）未测；不宣称首帧 P95 或录像优先级达标。
- 长跑只有现有部署的自然运行，未单独起 24 小时容器。
- 会话级"请求关键帧"仍然没有实现（设备侧不可靠），录像侧拿不到关键帧时依旧是重连上游。

## 十、发布资产

| 项 | 值 |
|---|---|
| 源码 commit | 见本版 tag |
| 二进制 | `kanjiad-linux-amd64`（SHA256 见 Release 附件）|
| 镜像 | `kanjia:v0.36.3`（本地构建，tar.gz 分发）|
| 部署校验 | `scripts/deploy_guard.py pre` / `post` |
| Registry digest | N/A（token 无 `write:packages`）|
