# Round 04 报告：媒体链路真实语义与录像可靠性

- 项目：Kanjia NVR（Go + SQLite + FFmpeg + ONNX）
- 仓库基线：`f9911af`（v0.35.1），工作区未提交
- 本轮性质：**双轨**——A 轨收口 v0.36.0，B 轨建立可重复的媒体测试能力并修复媒体链路的真实缺陷
- 结论：B 轨有实质进展（两个 P0 媒体缺陷已修复并有前后证据）；A 轨仍未达发布条件（生产凭据未轮换、真机与带载未验证）

## 1. 执行摘要

| # | 事项 | 结果 |
|---|---|---|
| 1 | 媒体实验室（C） | 建成 `scripts/testing/medialab.py`：合成 ffmpeg 流 → MediaMTX → Kanjia，1/4/8 路，可一键起停 |
| 2 | RTSP 录像（KJ-R04-001） | **确认 P0 并修复**：40 s 内从 0 段变为正常出段，首段可 `ffprobe` 解码 |
| 3 | H.264 解码（KJ-R04-002） | **确认 P0 并修复**：H.264 镜头从 0 帧到 158 帧/90 s；解复用器按首包选择 |
| 4 | 全站录像被单路重连切断（KJ-R04-003） | 确认并修复：`ResetLens` 只重置自身镜头 |
| 5 | 录制器并发安全（KJ-R04-004） | 确认并修复：加锁 + 快照接口 |
| 6 | 刷盘失败被记成正常分段（KJ-R04-005） | 确认并修复：`segments.error` 列 + 计数 + 日志 |
| 7 | 模型身份（B2） | 确认 4 个缺陷并修复：不再自动“盖章”、不再按名称兜底、登记一律重算、隔离行可被重建 |
| 8 | 存储身份（B1） | 重写：身份落库、启动比对、不一致拒写、管理员确认 |
| 9 | 取消语义（B4） | 新增：取消是决定不是失败，恢复与“全部重试”都不会复活 |
| 10 | 健康诊断（H） | 新增 `GET /api/cameras/health`：帧龄、首帧、卡住、分段错误、存储身份 |
| 11 | 缺口检测（G） | 新增 `internal/coverage` + `cmd/kjcover`：按时间轴算覆盖、给每个空洞归因 |
| 12 | 凭据（A） | pre-commit 钩子此前从未启用（KJ-R04-013），已启用并校验；宽口径扫描 0 命中 |
| 13 | 性能（I） | 1/4/8 路基准完成；重连与长跑见 §15 |
| 14 | 门禁（K） | 见 §16 |

**没有做的事**：没有重写媒体引擎，没有引入新中间件，没有动生产环境，没有 push/tag/release，没有删除任何真实数据。

## 2. 版本与代码快照

| 项 | 值 |
|---|---|
| HEAD | `f9911afc9cafde922de1ed95abf6ecde03f3b1d3` |
| describe | `v0.35.1-dirty` |
| 分支 | `main`（无远端推送） |
| 未提交 | 44 个已跟踪文件修改（+2590 / −363）、55 个未跟踪文件，`git status --short` 共 99 行；`git diff --check` 无空白错误（stderr 只有仓库既存的 CRLF 警告） |
| 构建版本串 | `kanjia v0.36.0-r04 (f9911af) linux/amd64 go1.26.12` |
| 镜像 | `kanjia:r04`，digest 见 §16.4 |
| Go | 1.26（容器 `golang:1.26-bookworm`） |

## 3. 安全事故闭环

1. **凭据扫描扩面**：`scripts/check_secrets.py` 增加 `--ignored`、`--assets`、`--docker`、`--sensitive`、`--hook`、`--all`。覆盖工作区、被忽略文件、`runs/` 产物、镜像层与 `docker inspect` 环境、以及按文件名识别的敏感文件。
2. **本轮新发现并修复**：`runs/r03/soak.py` 硬编码初始化口令（KJ-R04-014），已改为环境变量或随机生成；`scripts/_sftp_speed.py` 的历史口令问题在 Round 03 已修复。
3. **pre-commit 从未启用**：`git config --get core.hooksPath` 为空。已设置 `core.hooksPath=.githooks`，并让扫描器用 `--hook` 自检，避免“以为有钩子”。顺带修掉钩子自身的一个缺陷：它只按 `command -v py` 判断，而 Windows 的 `py` 必须带 `-3` 才能用，结果每次提交都因“Python was not found”而失败；现在逐个候选解释器实际试跑（`python3` / `py -3` / `python`），并已用探针文件验证会真正拦下。
4. **宽口径扫描结果**：工作区 + 被忽略 + 产物 + 敏感文件名 + 镜像，0 命中（见 §16.1 的具体命令与计数）。
5. **仍未闭环**：历史里的两条口令记录需要所有者先轮换口令，再决定是否重写历史；本轮不重写、不 force push。

## 4. 源码基线与扫描范围

- 扫描对象：`git ls-files` 全集 + 未跟踪文件 + `runs/`、`dist/` 产物 + 本地 kanjia 镜像 + 敏感文件名模式（`.env*`、`.netrc`、`id_rsa*`、`*.pem/key/p12/pfx/kdbx/ovpn/jks`、`credentials`）。
- 私有地址（RFC1918）按 `--strict` 统计为“提示”，不视为泄漏；报告不引用具体地址。
- 结论：仓库内无有效凭据；`runs/` 下的临时脚本曾是最大风险面，本轮已清理为环境变量。

## 5. B1 存储身份

**旧实现的问题**（确认）：身份只存在内存里，且在第一次成功写分段时才建立基线；`rememberStorageRoot()` 还在解码成功后调用。后果是——重启后如果挂错了盘，第一次写入就把错误磁盘“扶正”；如果那块盘上恰好有能解码的同名文件，还会再确认一次。

**新实现**：

- `storage_identity` 表（`root` 主键、`source`、`fstype`、`mount_point`、`major/minor`、`updated_ms`、`note`）。
- 启动时 `initStorageGuard`：`/proc/self/mountinfo` 取最长匹配挂载点 → 与库中记录比对 `source + fstype + mount_point`；`major/minor` **不参与**判定（重启会变），变化时只刷新记录并写 `note`。
- 不一致：`ok=false`，录像器 `RootCheck` 拒绝开段，人脸回扫把错误归类为 `mount_missing`（阻塞而非永久失败）。
- 管理员可 `POST` 确认新卷（`AdoptStorageVolume`），确认后恢复写入。
- 未确认（首次运行且无记录以外的异常）与“已确认”是两种状态，`/api/cameras/health` 的 `storage.ok/why` 直接暴露。

**验证**：`TestStorageGuardSurvivesARestart`（重启后仍拦截、确认后恢复）、`TestStorageGuardIgnoresRenumberedDevices`（设备号变化不算换卷）、`TestMovedVolumeClassifiesAsMountMissing`、`TestParseMountInfoPicksTheLongestMountPoint`。

**未覆盖**：12 个场景里“同一卷被重新挂载到不同路径”“目录被 bind mount 覆盖”两类只在单测层面推演，没有在真机文件系统上演练。

## 6. B2 模型身份

审计子报告 `docs/audits/round-04/model-identity-audit.md` 确认了 4 个缺陷（KJ-R04-006…009），本轮全部修复：

1. **不再自动盖章**：升级遇到“有旧特征但没有身份记录”时，状态置为 `legacy`，旧特征只与同样未验证的特征比较；管理员确认后（`POST /api/faces/model/adopt`）才转为 `ok`。
2. **不再按名称兜底**：指纹未知时只匹配“同样未记录指纹”的向量，不再跨空间比较。
3. **登记一律重算**：`EnrollFromCandidate` 不再复用候选里的旧向量，避免把旧向量盖上新指纹。
4. **隔离行可被重建**：`FacesWithOtherModel` 增加指纹条件，同名换模型后隔离的行能被 `rebuild` 选中。

`/api/faces/status` 增加 `model_fp`、`model_fp_state`、`faces_quarantined`、`faces_legacy`、`model_action`，页面显示“身份已确认 / 旧特征待确认 / 模型文件换过 / 身份未知”。

**边界**：指纹只做隔离，不重算特征；换模型后需要管理员显式确认或重建，系统不会静默把两个空间混在一起。

## 7. B3 幂等与租约边界

- 认领令牌（claim token）在事务第一条语句校验，过期执行者无法提交任何业务写入；已由 `TestStaleExecutorCannotCommitBusinessWrites` 与 `TestStalePassLeavesNoFilesOrRows` 覆盖。
- 重试采用 `vec_hash` 唯一索引，同一帧换个文件名不会重复入库（`TestRetryWithANewGenerationIsIdempotent`）。
- 本轮补：取消行（`last_reason='cancelled'`）不被恢复流程、“全部重试”复活；只有显式指定该原因才会重新排队。

## 8. B4 暂停、取消与进程退出

三种语义现在可区分：

| 动作 | 队列 | 会不会自动回来 |
|---|---|---|
| 暂停（pause） | 不动 | 恢复后继续 |
| 取消（cancel） | 置为 failed/cancelled | 不会，除非显式按原因重试 |
| 进程退出 | 运行中的行带租约，下次启动 `RecoverFaceScanTasks` 回收 | 会（这是期望行为） |

接口：`POST /api/faces/scan/pause|resume|cancel`，均 `requireAuth`，审计日志分别记录。前端目前只有暂停/继续按钮，取消只在 API 层提供。

## 9. B5 对账与发布说明修正

- 人脸文件对账保持**只读**：`POST /api/faces/files/reconcile`，`dry_run:false` 返回 400 `read_only`，不提供删除入口。
- 录像缺口检测新增 `cmd/kjcover`，把“索引里有行”和“文件真能播”分开：`-probe` 用 ffprobe 实测可播时长，索引覆盖与可播覆盖分别报告。
- 发布说明按实际行为修正：自动后台消费、4 次执行、2m/15m/1h + 阻塞 30 分钟、原因码、模型身份边界、回滚方式。

## 10. C 媒体测试平台

`scripts/testing/medialab.py`：

- `up --streams N --size WxH`：起 MediaMTX、N 个 ffmpeg 发布者（H.264/HEVC 交替）、一台 Kanjia，改配置（60 s 分段、1 GB 最小空闲、1 天保留），建摄像头。
- `bench`：每 5 s 采样 CPU/内存/PID/ffmpeg 数/分段/字节/丢帧/移动帧/首帧耗时，写 CSV。
- `reconnect`：重启发布者模拟断流，分两段计时——停止（字节不再增长）与恢复（字节重新增长）。
- `down`：清理容器，保留 RTSP 服务。

首帧探测口径：容器内 `ffmpeg -frames:v 1 -f null -` 的进程总耗时（含进程启动），不是协议层首包时间。这一点在报告里必须写清楚，否则会被误读成“播放器起播时间”。

## 11. D 调用链与 E 流共享 / FFmpeg 生命周期

`docs/audits/round-04/media-callchain.md`（606 行）逐模块记录了创建者、生命周期、goroutine、缓冲、锁与关停路径。要点：

1. 一个逻辑摄像头只有一条上行会话，与录像/实时/AI 无关；MISS 例外，每通道一条连接。
2. 录像与观众走**同一条订阅者路径**，队列满时丢帧跳关键帧、不阻塞发布者。
3. 七个 ffmpeg spawn 点，全部 `exec.CommandContext`；本轮修掉了解码器“硬编码 hevc + stderr 被吞”的组合。
4. hub 上游会话原本挂在 `context.Background()`，关停靠最后一个订阅者；本轮改为继承 Runtime 的 ctx。
5. 分段切换瞬间会短暂多出若干进程（8 路时 `pids` 从 17 跳到 23、`ffmpeg` 从 16 跳到 22），来自分段索引/探测路径——属于已知进程churn，未改。

## 12. F 时间戳与播放可靠性

- PTS 一律取到达时间；设备时间只进 `SrcTS` 诊断字段。
- 录像自维护 `dts` 累加器，重连以 `Close("gap")` 结束当前分段，不拼接、不产生跨断点的坏文件。
- 分段文件先以最终名创建、`Sync` 后 `Close`，再写库；文件先于行存在由对账的 90 秒冷却期覆盖。
- 本轮补：`Sync/Close` 失败写入 `segments.error` 并计数，不再伪装成正常分段。

## 13. G 录像可靠性与缺口检测

`internal/coverage` + `cmd/kjcover`：

- 覆盖按区间并集计算，重叠分段不重复计。
- 空洞归因：`event_without_recording`（有事件没录像）、`write_error`（邻近分段刷盘失败）、`before_retention`（早于最老分段）、`unexplained`（无法归因）、`short`（小于最小空洞阈值）。
- `-probe` 额外给出可播时长与不可播分段数，明确区分“索引存在”与“能播”。

未做：保留策略删除后的“已删除但仍被播放器引用”状态没有建模。

## 14. H 健康诊断与可观测性

`GET /api/cameras/health`（只读）：

- 摄像头：`online/running/stalled/codec/subs/frames/resets/reconnects/drops/last_frame_ms/last_key_ms/first_frame_ms/last_error`
- 镜头：`recording/open/bytes/segments/segment_errors/dropped/last_end_ms/waiting_key/mode`
- 存储：`root/volume/ok/why`

标签保持低基数：没有 event id、镜头 id、错误原文进入指标标签。`segment_errors` 同时出现在指标与数据库列，一个是速率、一个是历史。

## 15. I 性能、重连与长跑

见 §15.1–15.3（数据来自 `runs/r04/bench-*.csv`、`runs/r04/reconnect.csv`、`runs/r04/soak.csv`）。

### 15.1 本地合成流基准

| 场景 | 样本 | CPU 均值 | CPU 中位 | CPU P95 | 内存均值 | 首帧均值 | 首帧 P95 |
|---|---|---|---|---|---|---|---|
| 1 路 1280x720 | 16 | 9.28% | 8.55% | 11.45% | 150 MiB | 888 ms | 919 ms |
| 4 路 1280x720 | 14 | 48.86% | 40.00% | 93.19% | 528 MiB | 1174 ms | 1536 ms |
| 8 路 640x360 | 15 | 44.12% | 33.63% | 100.33% | 702 MiB | 941 ms | 1255 ms |

读法：P95 与中位差距大，是因为每 60 秒分段轮转时会出现一次 CPU 尖峰（`pids`/`ffmpeg` 同时跳增），采样点正好落在尖峰上。**不要用均值描述这个系统**，它由轮转节拍支配。

### 15.2 重连

`runs/r04/reconnect.csv`，100 轮，每轮重启一次发布端（`docker restart kj-pub1`），检测器分两段：先等 `kanjia_recorder_bytes` 停止增长（中断），再等它重新增长（恢复）。

| 指标 | 有效样本 | 均值 | P50 | P95 | 最大 |
|---|---|---|---|---|---|
| 停止耗时 `stopped_s` | 55 | 11.31 s | 11.52 s | 14.66 s | 29.73 s |
| 恢复耗时 `recover_s` | 55 | 12.37 s | 12.60 s | 15.67 s | 32.37 s |

- 100 轮共产生 63 个分段（起始 2 个，结束时 63 个），没有出现分段损坏或 0 字节文件。
- **只有 55/100 轮测到完整的两段**：另外 45 轮里计数器在两次 0.5 秒采样之间就完成"停—续"，检测器看不到"停止"。这是**测量口径的限制**，不是 45 次没恢复；按实际测到的 55 次给数，不做推算、不补齐。
- 节奏单独测过：每 5 秒读一次 `docker inspect -f '{{.State.StartedAt}}'`，120 秒内 4 次重启 ≈ 30 秒/轮，100 轮约 48 分钟。早先用 `docker events --filter event=restart` 数出的"40 分钟 7 次"是过滤/时区假象，已废弃。

### 15.3 长跑

`runs/r04/soak.csv`：4 路 1280x720 合成流，持续 1794 秒（08:55:32 → 09:25:26），每 15 秒采样一次，共 103 个样本。

| 指标 | 均值 | P50 | P95 | 最大 | 最小 |
|---|---|---|---|---|---|
| CPU | 51.73% | 44.89% | 86.61% | 116.45% | 38.96% |
| 内存 RSS | 563.2 MiB | 567.2 MiB | 625.2 MiB | 657.2 MiB | 474.6 MiB |
| 进程数 | 9.43 | 9 | 12 | 13 | 9 |
| ffmpeg 进程 | 8.43 | 8 | 11 | 12 | 8 |
| 首帧 | 1224 ms | 1034 ms | 1925 ms | 2381 ms | 721 ms |

- `segments` 1 → 117、`rec_bytes` 56 KB → 2.49 GB，两者**全程单调递增**，说明容器没有重启、录像没有中断。
- `client_failures` 103/103 为 0；`dropped` 全程恒为 45（是长跑开始前累计的，长跑期间没有新增丢帧）。
- 内存前 10 个样本均值 533.1 MiB，后 10 个 490.2 MiB（−42.9 MiB），CPU 前 10 均 56.0%、后 10 均 50.1%：30 分钟内没有增长趋势。**但 30 分钟不足以证明没有慢泄漏**，只能说这段窗口内没看到。
- 2 小时并发长跑与 24 小时稳定性 **NOT RUN**；本表只覆盖 30 分钟。

## 16. K 门禁、技术债与建议

### 16.1 门禁

| # | 门禁 | 结果 |
|---|---|---|
| 1 | 编码一致性（713 文件） | PASS |
| 2 | 凭据扫描（工作区+忽略+产物+镜像+钩子，6101 项） | PASS，0 命中 |
| 3 | pre-commit 钩子实际启用并真的拦截 | PASS（`core.hooksPath=.githooks`；暂存含口令的探针文件后 `git hook run pre-commit` 退出 1 并报 assigned-secret） |
| 4 | `go build ./...` | PASS |
| 5 | `go vet ./...` | PASS |
| 6 | `go test ./... -count=1` | PASS（计数见 §16.2） |
| 7 | `-race`（store/runtime/httpapi/hub） | PASS |
| 8 | govulncheck | PASS（无已知漏洞） |
| 9 | 前端 JS 语法（20 个文件） | PASS |
| 10 | 镜像构建 + 无摄像头起服 + 健康检查 | PASS |
| 11 | 实验室 H.264 / HEVC 双路出帧与出段 | PASS |
| 12 | 生产升级与回滚演练 | BLOCKED（无生产授权） |
| 13 | 配对负载（A0–D1） | NOT RUN（无生产快照） |
| 14 | 24 小时长跑 | NOT RUN |

### 16.2 测试计数

| 项目 | 命令 | 结果 |
|---|---|---|
| 全量 | `go test -count=1 ./...` | exit 0 |
| 明细计数 | `go test -count=1 -v ./...` | **551 PASS / 0 FAIL / 6 SKIP** |
| 6 个 SKIP 的真因 | 无 ffmpeg 的 golang 镜像 | `TestExtractorDecodesH264`、`TestExtractorDecodesHEVC`、`TestFrameAt*` 共 6 个 |
| 装上 ffmpeg 5.1.9 后重跑 | `go test -run 'TestExtractorDecodes|TestFrameAt' ./internal/decode/ ./internal/runtime/` | `ok decode 0.841s` / `ok runtime 0.882s`，6 个全部 PASS |
| 竞态 | `go test -race ./internal/store/ ./internal/runtime/ ./internal/httpapi/ ./internal/hub/` | 全部 ok（store 111.762s、runtime 22.061s、httpapi 54.255s、hub 2.044s），无 DATA RACE |
| 漏洞 | `govulncheck ./...` | No vulnerabilities found |

本轮新增/改写的测试（全部计入上面的 551）：

| 包 | 测试 | 覆盖 |
|---|---|---|
| `internal/source/rtspsource` | `TestArgsPutParameterSetsBeforeEveryKeyframe`、`TestArgsPickTheMuxerThatMatchesTheCodec`、`TestArgsUseTheConfiguredTransport` | KJ-R04-001 参数集 |
| `internal/decode` | `TestExtractorDecodesH264`、`TestExtractorDecodesHEVC` | KJ-R04-002 解复用器 |
| `internal/recorder` | `TestResetLensLeavesOtherCamerasAlone`、`TestSegmentFlushFailureIsReported` | 重连只影响自己、落盘失败可见 |
| `internal/store` | `TestCancelledRowsStayCancelled`、`TestStaleFacesIncludeSameNameOtherFingerprint`、`TestLegacyStateKeepsMatchingUntilConfirmed`、`TestUnknownIdentityMatchesOnlyUnverifiedVectors` | 取消语义、模型身份 |
| `internal/runtime` | `TestStorageGuardSurvivesARestart`、`TestStorageGuardRecordsTheFirstVolume`、`TestStorageGuardIgnoresRenumberedDevices`、`TestParseMountInfoPicksTheLongestMountPoint`、`TestMovedVolumeClassifiesAsMountMissing` | B1 存储身份 |
| `internal/coverage` | `TestMergeJoinsOverlappingSegments`、`TestAnalyzeCountsOverlapOnce`、`TestGapWithMotionIsAnIncident` 等 9 个 | G 缺口归因 |
| `internal/httpapi` | `TestMediaHealthReportsTheTimestamps`、`TestMediaHealthIsReadableByAViewer`、`TestMediaHealthWithoutRuntimeSaysSo`、`TestFaceScanCancelReportsWhatItDropped` | H 健康接口、B4 取消 |
| `internal/face` | `TestIdentitySeparatesSameSizeDifferentTail`、`TestIdentityIgnoresModTime`、`TestIdentityReportsReadFailure`、`TestHashFileStreamsLargeInput` | 模型内容指纹 |

### 16.3 技术债（按风险排序）

| ID | 债务 | 风险 | 说明 |
|---|---|---|---|
| D1 | 分段没有大小上限 | 中 | 不产生 IDR 的摄像头会把单文件写到无限大 |
| D2 | 录像与观众共用订阅者队列 | 中 | 录像会自己丢帧；队列策略需要按消费者区分 |
| D3 | 主辅码流没有按消费者选择 | 中 | `Role` 字段写了没人读，全部通道同一清晰度 |
| D4 | MISS 每通道一条上行连接 | 中 | 多客户端时上游连接线性增长 |
| D5 | 保留策略删除与播放列表无显式状态 | 中 | “已删但仍在列表里”只能靠对账发现 |
| D6 | 分段轮转时的进程churn | 低 | 8 路时轮转瞬间多出 6 个进程，CPU 尖峰约 3× 中位 |
| D7 | 前端无取消入口 | 低 | 取消只在 API 层，页面只能暂停 |
| D8 | 媒体页无浏览器级 E2E | 低 | 现有 E2E 只覆盖人脸设置页 |
| D9 | 真实设备完全未验证 | 高 | 所有米家结论来自源码 |

### 16.4 构建产物

| 产物 | 值 |
|---|---|
| 镜像 | `kanjia:r04`，id `d68775d280d9`，digest `sha256:d68775d280d98e4848d72948479dc6b0676853f6f169298dbfb8e5caa7c0d4ee`，800 MB |
| 版本串 | `kanjia v0.36.0-r04 (f9911af) linux/amd64 go1.26.12` |
| 二进制 | `runs/r04/kanjiad-linux-amd64`，20,736,848 字节 |
| 二进制 SHA256 | `143de534dfe9bd7ac47b1fdd43b31b1f41c5438e813a06d0859c883587f6e130` |
| 起服冒烟 | 容器 `kj-smoke` 映射 18611，`/api/health` → `{"ok":true,"uptime_s":24}`，`docker inspect` → `running healthy` |

说明：镜像是**本地构建**，没有推送到任何仓库、没有打 git tag、没有生成 `.sha256` 发布文件；按 §十 的红线，这些都需要单独授权。

### 16.5 下轮建议

1. **录像优先的队列策略**（D2）：给录像一个独立订阅者或独立缓冲，把“丢帧”从录像路径上移走，再用 `cmd/kjcover` 的覆盖报告验收。
2. **分段大小上限与轮转策略**（D1/D6）：按字节与时长双阈值轮转，并把轮转时的 ffprobe 索引挪到后台串行。
3. **主辅码流按消费者选择**（D3）：实时页与 AI 用辅流、录像用主流，先从 RTSP 做起。
4. **真机小规模灰度**（D9）：需要所有者授权与一台可断网的真实设备，只做只读观测与重连计时，不做破坏性注入。
5. **保留策略与播放列表一致性**（D5）：删除时同步播放索引，并由 `kjcover` 的 `before_retention` 归因做回归验证。

### 16.6 结论

B 轨达到了本轮的核心目标：**有了可重复的媒体测试能力**，并且用它抓到了两个 P0 级、此前完全不可见的缺陷（RTSP 录不出文件、H.264 永不解码）。这两个缺陷在真实部署里意味着“摄像头在线、AI 有事件、但没有可播放录像”，而旧版本不会有任何报错。

A 轨没有推进到可发布：生产凭据未轮换、真机与带载未验证、回滚未演练。**v0.36.0 仍然 NO-GO**。

