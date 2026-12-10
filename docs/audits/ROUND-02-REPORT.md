# Kanjia NVR — Round 02 交接报告

> 面向外部审计（ChatGPT）自包含阅读。所有结论以本轮实际代码与可复现命令为准；未执行的事项明确标注 **NOT RUN**，不用推测填空。
> 上一轮报告保留在 `docs/audits/ROUND-01-REPORT.md`，未改动。

---

## 1. 执行摘要

### 1.1 本轮做了什么

| 项 | 结果 |
|---|---|
| 后台任务消费者（B1） | **从无到有**。新增 `internal/runtime/face_worker.go`，服务启动即拉起，队列不再依赖用户点页面 |
| 重试语义（B2） | **修复**。旧版「最多 3 次 + 2m/15m/1h」中 1 小时那档永远走不到；改为 4 次执行 + 分类退避 |
| 错误分类（B3） | **修复**。旧版把 `os.ErrNotExist` 判永久失败，挂载抖动一次就把全部录像判死；改为 12 个原因码 + 「环境阻塞」永不判死 |
| 租约与过期写入（B4） | **修复**。新增 claim token，完成/失败/释放都校验认领者 |
| 队列生命周期（B5） | **部分修复**。事件删除级联删队列行、认领排序改 `next_try_ms` 防饥饿、索引重做（100k 时认领快 44 倍）；done 行自动清理未做，列为债务 |
| 数据一致性（C1） | **修复**。缩略图改为临时文件 + 原子重命名；候选「先写新后清旧」；清理永不碰人工标注 |
| 模型版本（C2） | **未做指纹**，给出证据与理由（见 §3.7），并保留「升级不触发全库重扫」的护栏 |
| 实时链路保护（D2） | **部分**。实现了「有人看直播就让路 + 单批 3 个 + 事件间隔 2s」，**但 P95 劣化目标未测**（生产未部署） |
| 可观测性（D3） | **完成**。`/api/faces/status` 增加 `queue` / `worker` 两块 + 暂停/继续接口 |
| CI（E1） | **完成**。`.github/workflows/ci.yml` 重写，2 个 job，含 ffmpeg、race、govulncheck、JS 语法、镜像构建与启动冒烟 |
| 构建可复现（E2） | **完成**。`go mod download` 不再吞错误、加 HEALTHCHECK、加 `.dockerignore`；镜像本地构建通过 |
| 安全（E3） | **部分**。CSP Report-Only + Permissions-Policy + 队列错误脱敏；未做 Cookie 鉴权迁移（有意） |
| 文档/供应链（E4） | **完成**。模型许可、小米 BYOB、密码传递方式全部改正 |
| 真实媒体测试（F1） | **完成**（合成媒体）。4 个真 ffmpeg 测试，捕获真实 stderr 后发现并修复了一个分类 bug |
| 升级/回滚（F3） | **完成**（隔离环境）。用真实 v0.35.1 schema 建库、升级、校验、备份、还原、旧语句回归 |
| 长跑（F4） | **部分**。30 分钟空载基线完成；2 小时 / 24 小时 **NOT RUN** |
| 真机端到端（F2） | **NOT RUN**。生产仍是 v0.35.1，本轮未部署（红线禁止） |
| 凭据扫描（E3 附带） | **发现真实泄露**。`scripts/_sftp_speed.py` 曾把生产 SSH 口令写死在文件里，且该文件在公开仓库的首个提交中。HEAD 已修，历史未清理，**口令必须由用户轮换**（见 §9.5） |

### 1.2 主要发现（按严重度）

1. **P0｜生产 SSH 口令曾以明文存在于公开仓库。** `scripts/_sftp_speed.py` 把主机、账号、口令写在一起并提交（首个提交 `8bfe7bc` 起），仓库未登录即可访问。已从 HEAD 移除并改为读环境变量；历史仍在，**口令轮换之前这一条独立构成发布阻塞**。详见 §9.5。
2. **P0｜回扫实际上没有后台执行者。** Round 01 的队列只在 HTTP 请求存续期间被消费；浏览器一关，队列就停在原地。外部审计的判断是对的，Round 01 报告里「任务会继续推进」的表述不成立。本轮新增 worker 修复。
3. **P0｜一次挂载抖动可以永久放弃全部录像。** `scanFailurePermanent` 把 `os.ErrNotExist` 判为不可恢复，而「录像根目录暂时不可用」正是这个错误。修复后按 `mount_missing` 处理，30 分钟一轮，永不判死。
4. **P1｜「最多三次」与「2m/15m/1h」自相矛盾。** 第三次尝试即终态，1 小时那档是死代码。
5. **P1｜过期执行者能覆盖新结果。** `Finish*` / `Release` 不校验认领者。
6. **P1｜`moov atom not found` 被我自己的分类器误判。** 用真实 ffmpeg 抓 stderr 才发现：录制器正在写的分段也是这个报错，判成「永久损坏」会放弃正在录的录像。改为「文件 5 分钟内还在变 → segment_pending」。
7. **P1｜hub 回放测试在 `-race` 下偶发失败。** 测试在会话 goroutine 重置 GOP 之前就注入帧，竞态窗口内会拿到 reset 事件。这是本轮 race 门禁抓出来的真实缺陷（测试侧），已修。
8. **P2｜队列错误信息带本机绝对路径。** `last_error` 原样存了 `data_dir` / `recordings_dir`，会经 `/api/faces/status` 暴露给任何登录用户。已脱敏为 `<data>`。

### 1.3 结论

**技术结论：NO-GO（待验证）。** 代码与本地门禁全绿，升级/回滚演练通过，但发布门禁里还有 5 项没拿到证据：生产口令轮换、真机端到端、2h/24h 长跑、实时链路 P95 劣化、正式发布资产。详见 §13。

其中**只有第 0 项（口令轮换）是紧急的**：它与其他门禁无关，也不依赖本轮任何代码，越早做越好。

---

## 2. 版本及代码快照

| 项 | 值 |
|---|---|
| 起始 HEAD | `f9911afc9cafde922de1ed95abf6ecde03f3b1d3`（= 公开版本 v0.35.1） |
| 结束 HEAD | `f9911afc9cafde922de1ed95abf6ecde03f3b1d3`（**本轮未创建任何 commit**） |
| 分支 | `main` |
| `git describe --tags --always --dirty` | `v0.35.1-dirty` |
| 工作树 | 脏：26 个已跟踪文件修改（+1603 / −213），16 个未跟踪文件 |
| `git diff --check` | 无空白错误（stderr 只有仓库既存的 CRLF 转换警告） |
| 构建版本串 | 见 §2.2 |

### 2.1 变更范围

`git diff --stat`（已跟踪文件）与 `git ls-files --others --exclude-standard`（未跟踪文件）合计构成本轮全部改动；**只依据 `diff --stat` 会漏掉新增文件**，所以两者都列。

```
M .github/workflows/ci.yml                M internal/runtime/face_native.go
M Dockerfile                              M internal/runtime/face_scan.go
M NOTICES.md                              M internal/runtime/face_scan_test.go
M README.md                               M internal/runtime/face_store.go
M docs/design-notes.md                    M internal/runtime/runtime.go
M docs/roadmap.md                         M internal/store/events.go
M go.mod / go.sum                         M internal/store/face_candidates.go
M internal/httpapi/handlers_cameras.go     M internal/store/schema.sql
M internal/httpapi/handlers_face_scan.go  M internal/store/store.go
M internal/httpapi/middleware.go          M internal/web/dist/assets/js/views/settings.js
M internal/httpapi/router.go              M scripts/_sftp_speed.py
M internal/hub/hub_test.go                M scripts/deploy.py
M internal/runtime/face.go

?? .dockerignore                          ?? internal/store/backup_restore_test.go
?? docs/audits/ROUND-01-REPORT.md         ?? internal/store/face_scan_queue_scale_test.go
?? docs/audits/ROUND-02-REPORT.md         ?? internal/store/face_scan_tasks.go
?? docs/release-notes-v0.36.0.md          ?? internal/store/face_scan_tasks_test.go
?? internal/httpapi/faces_scan_api_test.go ?? internal/store/migrate_v035_test.go
?? internal/httpapi/security_headers_test.go ?? internal/store/testdata/schema-v0.35.1.sql
?? internal/runtime/face_native_media_test.go ?? scripts/check_js_syntax.py
?? internal/runtime/face_scan_classify.go
?? internal/runtime/face_worker.go
```

`internal/store/face_scan_tasks.go` 与 `face_scan_tasks_test.go` 仍是**未跟踪文件**（Round 01 起就如此），本轮所有构建与测试都在包含它们的工作树上执行，交付快照必须带上。

### 2.2 构建产物

| 项 | 值 |
|---|---|
| 构建命令 | `docker build --build-arg VERSION=ci-local --build-arg COMMIT=f9911af -t kanjia:ci .` |
| 版本串 | `kanjia ci-local (f9911af) linux/amd64 go1.26.12` |
| 镜像 | `kanjia:ci`，image id `658652936269`，digest `sha256:658652936269eeb767a6eca2413988951d138fca00efcc1ba65adcb74393ff90`，800 MB |
| 启动冒烟 | 无摄像头启动后 `GET /api/health` → `{"ok":true,"uptime_s":11}`，`docker inspect` → `true healthy` |
| 正式发布资产 | **未构建**（未打标签、未推送、未生成 `.sha256`） |

> 该镜像是**本地验证产物**，`VERSION=ci-local` 是刻意取的假版本号，避免被误当成正式发布版本。

---

## 3. Round 01 外部复审问题逐项回复

判定口径：**确认存在** = 本轮复核确认是缺陷；**当前代码已解决** = 复核后认为原判定不成立或已被 Round 01 修掉；**本轮已修复** = 本轮改代码修掉；**仍需验证** = 机制在但缺证据；**不适用**。

### 3.1 B1 是否存在真正的后台消费者 — **确认存在，本轮已修复**

复核结论：Round 01 只有「按需消费」。`ScanNativeFaces`（`internal/runtime/face_scan.go:161`）在 HTTP 请求里跑完认领循环，请求一返回，队列就没人管了。所以 Round 01 报告里「崩溃恢复 + 退避重试」只在「用户再次点击」时才发生。

本轮修复：新增 `internal/runtime/face_worker.go`，`Runtime.Start` 末尾调用 `startFaceWorker()`（`internal/runtime/runtime.go`）。

| 复审关注点 | 实现 | 证据 |
|---|---|---|
| 独立于 HTTP 的消费者 | `faceWorkerLoop`（face_worker.go:142），`r.wg.Add(1)` 挂到 Runtime 生命周期 | `TestWorkerDrainsQueueWithoutAClient`：只 kick 一次，不发任何 HTTP 请求，任务被消费完 |
| 启动恢复待处理 | `faceWorkerLoop` 首轮 `faceWorkerRecover` → `RecoverFaceScanTasks` + `PruneOrphanFaceScanTasks` | `TestInterruptedTaskResumesOnce`（把认领时间设到租约之前，恢复后队列里恰好一条 done） |
| 退避到期自动继续 | `faceWorkerWait` 用 `NextFaceScanDueMS` 算下一次唤醒，钳在 `[2s, 5min]` | `TestRecoverableFailureIsRetried`、`TestBlockedRowsWaitWithoutGivingUp` |
| 客户端断开/刷新 | 任务在 SQLite 里，与请求无关；请求取消只影响当前这一批 | 同上 `TestWorkerDrainsQueueWithoutAClient` |
| 单批 200 之后是否继续 | 单次 API 的 `limit` 只是「这一次最多认领多少」，worker 每批 3 个、循环到队列空或时间用完，与 200 无关 | 代码路径 `faceWorkerTick`（face_worker.go:186） |
| 是否遵守窗口/镜头边界 | 入队只按 `fromMS` + `type='person'`；worker 只消费已入队行，不会自己扩大范围 | `TestEnqueueRespectsTheWindow`（老事件与 vehicle 事件不入队） |

**必须明确回答的问题（也写在 §4.6）：用户不再点击页面时，任务会继续执行。** 条件是进程活着、`face.enabled=true`、没有暂停。

### 3.2 B2 重试生命周期 — **确认存在，本轮已修复**

复核结论：`scanMaxAttempts = 3` 与 `scanBackoffFor(task.Attempts)` 组合起来，第 3 次认领即终态，`scanBackoff[2] = 1h` 永远取不到。这是实打实的死代码。

本轮：`scanMaxAttempts = 4`（执行次数，不是重试次数），`scanBackoff = [3]{2m, 15m, 1h}`，`scanBackoffFor(attempts)` 从 `attempts-1` 取。`scanRetryPlan`（face_scan.go:351）是唯一判定点。

| 语义 | 行为 | 证据 |
|---|---|---|
| 首次执行 | `attempts=0` 入队，认领时 `attempts+1` → 1 | `TestScanRetryPlan` |
| 实际重试 | 第 1 次失败 → +2m；第 2 次 → +15m；第 3 次 → +1h | `TestScanRetryPlan`、`TestScanBackoff` |
| 重试耗尽 | 第 4 次执行失败 → `failed`，不再重试 | `TestPermanentFailureStopsRetrying`、`TestScanRetryPlan` |
| 环境阻塞 | `blocked` 类 → 30 分钟后重试，**不计入耗尽** | `TestBlockedRowsWaitWithoutGivingUp` |
| 租约回收 | 10 分钟未完成 → 回 `pending`，reason=`interrupted` | `TestInterruptedClaimIsRecovered` |
| 用户取消 | `ReleaseFaceScanTask` 回 `pending`，`attempts-1` | 代码路径 `runScanTask` 的 cancelled 分支 |
| 确认永久失败 | `permanent` 类 → `failed`，首次即终态 | `TestPermanentFailureStopsRetrying` |

测试用的是可控时间戳（`atMS` 参数），不等待真实分钟数；并且断言的是「这一行在 `next_try_ms` 之前不可认领、之后可认领」，不是只测函数返回值。

### 3.3 B3 错误分类 — **确认存在，本轮已修复**

复核结论：旧 `scanFailurePermanent` 把 `os.ErrNotExist` 与 `os.ErrPermission` 判永久，等于把「挂载点掉了」「权限暂时不对」判成「录像没了」。

本轮：`internal/runtime/face_scan_classify.go`，`classifyScanFailure`（:60）返回 `scanFailure{Reason, Permanent, Blocked, Err}`。

| 复审列出的错误 | 旧判定 | 新判定 |
|---|---|---|
| `os.ErrNotExist` | 永久 | `mount_missing`（根目录不可用）/ `io_timeout`（单文件没了）→ 都可重试 |
| `os.ErrPermission` | 永久 | `permission` → blocked，30 分钟一轮，永不判死 |
| `no segment covers` | 永久 | `segment_pending` → 正常退避 |
| `no such file` | 永久 | `io_timeout` → 可重试 |
| `invalid data found` | 永久 | `corrupt` → 永久（真损坏） |
| `moov atom not found` | 永久 | **视文件是否还在增长**：在长 → `segment_pending`；不在长 → `corrupt` |
| `could not find codec parameters` | 永久 | `corrupt` |
| `no picture at` | 永久 | `io_timeout` → 可重试 |
| `permission denied` | 永久 | `permission` → blocked |
| `i/o timeout` | 可重试 | `io_timeout` → 可重试 |
| `context.Canceled` | 未区分 | `cancelled` → 不重试、不判死 |

七类必须能区分：`mount_missing` / `segment_pending` / `permission` / `io_timeout` / `retention_deleted` / `corrupt` / `cancelled`，加上 `no_frame`、`store_failed`、`event_deleted`、`interrupted`、`unknown` 共 12 个原因码，定义在 `internal/store/face_scan_tasks.go:40-70`，`ReasonBlocked()` 决定「永不判死」。

人工重试入口不再一把梭：`RetryFailedFaceScanTasks(ctx, fromMS, reasons, atMS)` 支持按原因码过滤，`RetryableScanReasons()`（face_scan.go:134）默认只排可恢复的那几类，`corrupt` / `retention_deleted` / `event_deleted` / `cancelled` 不会因为点一下按钮被重新扫。

证据：`TestScanFailureClasses`（13 行表，含真实 ffmpeg 报错串）、`TestRetryReasonsNarrowTheScope`。

### 3.4 B4 租约与过期写入 — **确认存在，本轮已修复**

复核结论：旧 `FinishFaceScanTask` / `FinishFaceScanFailure` / `ReleaseFaceScanTask` 都只按 `event_id` 更新，没有认领者校验。租约到期被别人重新认领后，旧执行者仍能写结果。

本轮：`ClaimFaceScanTask`（face_scan_tasks.go:216）在同一个 `writeTx` 里 `SELECT` 后 `UPDATE ... SET claim_token = ?`，token 由 `newClaimToken()`（crypto/rand 8 字节 hex）生成；三个写入口全部带 `AND claim_token = ?`，0 行返回 `ErrFaceScanClaimLost`。

| 复审关注点 | 结论 |
|---|---|
| 唯一认领标识 | claim_token，16 位十六进制 |
| 完成/失败/释放校验认领者 | 是，三处都是 `WHERE event_id=? AND claim_token=?` |
| 租约到期后旧执行者能否提交 | 不能，返回 `ErrFaceScanClaimLost`，`runScanTask` 丢弃结果并记日志 |
| 长任务是否续租 | 否。单事件最坏几秒（推理 ~1.7s/帧），10 分钟租约足够；这是有意的简单化，见债务 D3 |
| 重启时正在执行的任务 | `RecoverFaceScanTasks` 清 token 回 `pending`，reason=`interrupted` |
| 两个进程/两个连接下的认领 | `ClaimFaceScanTask` 的 SELECT+UPDATE 在同一 `writeTx`（写锁串行），8 goroutine × 60 事件并发测试无重复认领 |

证据：`TestExpiredClaimCannotOverwrite`（恢复 → 重新认领 → 旧 token 写入必须失败且行状态不变）、`TestClaimIsExclusiveUnderConcurrency`。

### 3.5 B5 队列生命周期与性能 — **部分修复**

| 复审关注点 | 结论 |
|---|---|
| 事件删除后留无意义队列行 | **确认存在，已修**。`DeleteEvent`（`internal/store/events.go`）现在级联 `DELETE FROM face_scan_tasks WHERE event_id = ?`；另有 `PruneOrphanFaceScanTasks` 兜底。证据 `TestDeletingAnEventDropsItsTask` |
| 保留策略与任务状态的关系 | **仍需验证**。保留策略删录像后，任务会以 `retention_deleted` 或 `corrupt` 收尾，不会无限重试；但「保留策略主动通知队列」没有做（目前靠取帧失败发现） |
| 查询是否限定镜头/时间/范围 | **已解决**。队列行在入队时就已限定 `type='person'` 且 `end_ms >= fromMS`，worker 只消费行，不自己拼查询。证据 `TestEnqueueRespectsTheWindow` |
| 旧失败项污染新统计 | **已解决**。`FaceScanQueue` 统计按 state 分区，`retry_failed` 默认只挑可恢复原因码；失败行不会让新任务看起来更多 |
| 新事件持续入队导致老任务饥饿 | **确认存在，已修**。认领排序从 `start_ms DESC` 改为 `next_try_ms ASC, event_id ASC`——谁到点谁先跑 |
| 已完成任务的保存与清理 | **未做自动清理**。done 行保留（是审计线索，且随事件删除级联），列为债务 D2 |
| 大时间窗入队是否阻塞写入 | **已测**。100k 事件单条 `INSERT OR IGNORE … SELECT` 142 ms，期间持写锁；生产库规模（万级事件）远低于此 |
| 1000/10000/100000 合成事件专项测试 | **已做**，见 §7.2 |
| 不能把队列吞吐说成回扫吞吐 | 遵守，见 §7.1 与 §7.2 分开表述 |

### 3.6 C1 事务与故障注入 — **本轮已修复/已测**

| 场景 | 处理 | 证据 |
|---|---|---|
| 缩略图写成功、DB 插入失败 | 缩略图先写临时文件再 `rename`（`saveFaceThumbGen`），DB 插入失败时文件是完整但无引用的孤儿，不会出现「行指向半个 jpg」 | 代码 + `TestFailedCandidateWriteKeepsExistingRows` |
| 首个候选成功、后续失败 | 每个候选独立入库；失败的不入，成功的不回滚 | `TestFailedCandidateWriteKeepsExistingRows` |
| 候选入库成功、任务状态更新失败 | 任务仍是 `running`，租约到期后重跑；重跑文件名带新 generation，不撞 `UNIQUE(event_id, thumb_path)` | `TestInterruptedClaimIsRecovered` |
| 取帧成功、推理失败 | `out.frames>0` 但 `err!=nil` → 记为失败原因，**不写 `no_face`** | `TestFailedInferenceIsNotDone`（断言 `face_status` 仍为空） |
| 部分抽帧成功 | 用成功的帧继续，`sampled` 计数只算成功解码的 | 代码 `sampleFrames` |
| 特征提取失败 | 该候选跳过，计 `rejected`，不影响其它候选 | 代码 `scanEvent` |
| 处理途中进程退出 | 行停在 `running`，重启后回收 | `TestInterruptedClaimIsRecovered` |
| 完成前用户人工标注 | 清理语句带 `AND id NOT IN (SELECT candidate_id FROM face_labels)` 且跳过 `person_id<>0` | `TestDeleteFaceCandidatesForEventKeepsNamedRows` |
| 重试时 generation 不同 | `gen = base36(now)`，文件名 `e{event}-{idx}-{gen}.jpg` | 代码 `scanEvent` |
| 文件系统与 DB 不一致 | 原子重命名 + 先写后清；孤儿文件可由 `.tmp` 后缀识别，本轮只做识别不做自动删除 | 见债务 D1 |

### 3.7 C2 历史状态与模型版本 — **部分：不给匹配键加指纹，给证据与护栏**

复核结论：`(*Engine).ModelName()`（`internal/face/engine.go:163`）只返回 `arcface-r50` 或 `sface-128`，是**按算法种类**而不是按文件内容。`faces.model` 与 `KnownFaces` 都用它做匹配键。

本轮的判断：**不把内容指纹塞进匹配键**。理由是那会让现有整个人员库的向量与新的键失配，等于强制全库重扫——正好是复审禁止的做法。

已经做到的护栏：

1. 升级不会触发全库重扫：`RequeueFaceScanTasksForModel` 只翻转 `model <> '' AND model <> ?` 的行，老库里 `model` 为空的候选不会被翻。
2. 历史失败事件不会被误判成 done：入队 `CASE` 只把「有 ≥0.5 质量候选」或「扫过且 `face_status` 非空」的行初始化为 done。证据 `TestUpgradeFromV0351` 的 5 个样本事件（marked+空 status → pending；marked+no_face → done；未动过 → pending；有候选 → pending；vehicle → 不入队）。
3. 特征维度不兼容由 SQL 层挡住：`KnownFaces` 只取长度 128/512 的向量，且按 model 精确匹配，跨空间不会混。
4. 同名模型文件被替换**检测不到**——这一条如实写进发布说明「已知限制」，并要求换模型后执行 `POST /api/faces/rebuild`。

未做（列为债务 D4）：把模型文件的大小/首块哈希暴露到 `/api/faces/status` 供人判断，以及「同名换模型 → 自动提示重建」。

### 3.8 D/E 阶段对应关系

| 项 | 状态 |
|---|---|
| D1 资源竞争测量 | **部分**：空载基线已测（§7.3），带载 3 个场景 **NOT RUN**（无生产部署权限） |
| D2 资源保护 | **部分**：实现「看直播就让路 + 单批 3 + 间隔 2s」；P95 劣化目标未测 |
| D3 可观测性 | **完成**：`queue`/`worker` 两块 + pause/resume |
| E1 CI | **完成**（本地等价执行，远端 CI 未触发） |
| E2 构建 | **完成** |
| E3 安全 | **部分**：见 §9.3 |
| E4 文档/供应链 | **完成**：见 §9.4 |

---

## 4. 当前任务系统架构

### 4.1 状态机

```
                 ┌──────────── enqueue (INSERT OR IGNORE … SELECT) ────────────┐
                 │  已确认过的直接 done；其余 pending                            │
                 ▼                                                            │
   ┌──────────┐  claim   ┌──────────┐  success   ┌──────┐                      │
   │ pending  │─────────▶│ running  │───────────▶│ done │                      │
   └──────────┘          └──────────┘            └──────┘                      │
      ▲   ▲                   │                                                │
      │   │                   │ retryable failure (2m/15m/1h)                  │
      │   └───────────────────┤                                                │
      │                       │ blocked (mount_missing / permission, 30m)     │
      │                       │                                                │
      │   lease expired 10m   │ permanent failure                              │
      │   (claim_token 清空)  ▼                                                │
      │                  ┌────────┐                                            │
      └──────────────────│ failed │                                            │
                         └────────┘                                            │
```

四个状态 + `last_reason` 原因码，没有新增状态（避免前端与 API 兼容问题）。

### 4.2 worker 生命周期

| 阶段 | 行为 |
|---|---|
| 启动 | `Runtime.Start` → `startFaceWorker()` → `r.wg.Add(1)` + `go faceWorkerLoop(r.ctx)` |
| 首轮 | `faceWorkerRecover`：`RecoverFaceScanTasks`（租约过期回 pending）+ `PruneOrphanFaceScanTasks` |
| 循环 | `select { ctx.Done / scanKick / time.After(wait) }`，`wait` 由 `NextFaceScanDueMS` 算出，钳在 `[2s, 5min]` |
| 单轮 | `scanMu.TryLock` → `scanEngine()` → 若有人看直播且未超 10 分钟让路窗口 → 否则认领最多 3 个任务，逐个跑，事件间 2 秒 |
| 让路 | `liveBusy()`：`hub.Stats()` 里任一镜头 `Subs > 1`（录制+AI 共用第一个订阅者，>1 说明有人在看）。累计让路超过 `scanMaxDefer=10min` 会强制跑一批，防饿死 |
| 暂停/继续 | `PauseFaceScan` / `ResumeFaceScan`（继续时 kick 一次） |
| 关闭 | `r.cancel()` → loop 退出 → `r.wg.Wait()` 在 Runtime 的 20s 预算内 |

资源开销：一个 goroutine，空闲时不占 CPU（`time.After` 睡眠），唤醒时一次 `MIN(next_try_ms)` 查询（100k 规模 48–90 µs）。

### 4.3 认领与租约

- 认领在一个 `writeTx` 内完成 SELECT + UPDATE，写锁天然串行，两个进程/两个连接也不会重复认领。
- token 每次认领新生成，写结果必须带 token。
- 租约 10 分钟；不续租（单事件远小于 10 分钟）。

### 4.4 重试与取消

- 重试计划集中在 `scanRetryPlan`，四个分支：permanent → 终态；blocked → 30 分钟后且永不终态；执行次数用尽 → 终态；其余 → 按 `scanBackoff` 退避。
- 取消（`ctx.Done`）→ `ReleaseFaceScanTask`，行回 `pending` 且 `attempts-1`，不占重试预算，也不会被记成失败。

### 4.5 模型版本与队列清理

- 入队时把 `eng.ModelName()` 写进 `model` 列；`RequeueFaceScanTasksForModel` 只在模型名变化时翻转**自己写过的**行。
- 清理：事件删除级联删行；`PruneOrphanFaceScanTasks` 清掉事件已不存在的行；done 行不自动删（债务 D2）。

### 4.6 「用户不再点击页面时，任务是否继续执行」

**是。** 三条独立证据：

1. 代码：worker 由 `Runtime.Start` 拉起，与 HTTP 无关；`ScanNativeFaces` 只负责「入队 + kick」，不负责消费。
2. 测试：`TestWorkerDrainsQueueWithoutAClient` 全程不发 HTTP 请求，只入队 + kick，任务被消费完并记为 done。
3. 语义：客户端断开只会取消当前请求的 ctx；已入队的行留在 SQLite 里，worker 下一轮照常认领。

例外（必须说清楚）：`face.enabled=false`、用户点了暂停、进程没起来——这三种情况下不会执行。

---

## 5. 数据一致性与故障注入报告

| # | 场景 | 预期 | 实际 | 对应代码/测试 |
|---|---|---|---|---|
| 1 | 缩略图写成功、DB 插入失败 | 无「行指向半个 jpg」；旧候选不丢 | 通过：临时文件 + rename，插入失败时文件完整无引用 | `saveFaceThumbGen`；`TestFailedCandidateWriteKeepsExistingRows` |
| 2 | 首候选成功、后续失败 | 成功的留下 | 通过 | `scanEvent` 循环 |
| 3 | 候选入库成功、任务状态更新失败 | 任务重跑不产生重复业务记录 | 通过：重跑用新 generation 文件名，`UNIQUE(event_id, thumb_path)` 不会撞 | `TestInterruptedClaimIsRecovered` |
| 4 | 取帧成功、推理失败 | 不写成 `no_face`/done | 通过：`face_status` 保持空，行回 pending | `TestFailedInferenceIsNotDone` |
| 5 | 部分抽帧成功 | 用成功的帧，计数只算成功 | 通过 | `sampleFrames` |
| 6 | 特征提取失败 | 该候选 rejected，不影响其它 | 通过 | `scanEvent` |
| 7 | 处理途中进程退出 | 重启后回收并完成一次 | 通过 | `TestInterruptedTaskResumesOnce` |
| 8 | 完成前用户人工标注 | 标注行与已命名候选不被清理 | 通过 | `TestDeleteFaceCandidatesForEventKeepsNamedRows` |
| 9 | 重试时 generation 不同 | 文件名不冲突 | 通过 | 代码 + `TestFailedCandidateWriteKeepsExistingRows` |
| 10 | 文件系统与 DB 不一致 | 可识别孤儿 | 部分：`.tmp` 残留可识别，自动对账未做（D1） | — |

补充：`PruneFaceCandidates` 现在在 `writeTx` 内执行，并额外清理「引用已消失候选」的 `face_labels` 行，避免标注表悬挂。

---

## 6. 生产环境只读审计

**方法**：SSH 只读命令（`docker inspect` / `docker top` / `docker logs` / `ls` / `du`），未做任何写操作，未停止任何容器。

### 6.1 两个实例的真实归属

| 容器 | 镜像 | 网络 | 版本 | 挂载 | 结论 |
|---|---|---|---|---|---|
| `kanjia`（生产） | `sha256:6b828f1a…`（本地构建的 `kanjia:latest`，无仓库 digest） | host | **v0.35.1 (f9911af)** | `/vol5/1000/kanjia -> 同名路径`、`/dev/dri`、`/dev/sda…/dev/sdg` | 真正的生产实例，健康检查 `GET /api/health` 每 30s |
| `<遗留调试容器>`（名称略） | `sha256:06e2171e…` | bridge | **v0.27.3-1-g1032e7e-dirty** | 只有 `/dev` | 遗留调试容器：**没有挂载数据目录**，因此把默认配置写进了自己的 overlay（日志里 `wrote default config`、随机管理员口令、`MIoT library not found`），无共享数据库、无摄像头会话、无宿主端口、无录像 |

**这不是「两个实例抢同一个数据库」。** 关键证据是挂载表：该容器只挂了 `/dev`，而它的 `KANJIA_CONFIG` 指向 `/vol5/1000/kanjia/config.yaml`——那个路径在它的命名空间里不存在，于是它走了首次启动流程。

处理建议（**未执行**，需要授权）：`docker stop <遗留调试容器> && docker rm <遗留调试容器>`。停止它不影响生产实例；不建议动它的镜像 `06e2171e…`，直到确认没有其它引用。

### 6.2 数据与资源

| 项 | 值 |
|---|---|
| 数据库 | `data/kanjia.db` 11,206,656 B + WAL 173,072 B + SHM 32,768 B，mtime 活跃 |
| 数据目录总量 | 216 GB（录像/切片/缩略图/缓存），`faces` 1.9 MB，`models` 649 MB，`logs` 33 MB |
| 生产进程 | CPU 33.13%、RSS 1.191 GiB、**187 个 PID**（三条常驻 ffmpeg 解码器） |
| 常驻 ffmpeg | `-f hevc -i pipe:0 -vf fps=2,scale=960:960…` = 实时 AI 取帧，不是回扫 |
| 悬空镜像 | 约 230 个未打标签的 588–603 MB 层，合计约 135 GB |

`187 个 PID` 与 `135 GB 悬空镜像` 是两条运维债务（D6/D7），不属于本轮改动范围。

### 6.3 日志证据（脱敏）

```
msg="face: no face found" event=87xx lens=<lens>#1 frame=960x960 persons=1 native=true ms=1680
msg="clip backfill" made=7 failed=0 skipped=1 bytes=1764978 ms=0
msg="ai event" kind=person objects=1 score=0.805
msg="face: enrolled from candidate" candidate=<id> person=<name>
```

- `native=true ms=1680` 且 `persons=1`：有人的事件里，人脸检测在 960×960 上跑了 1.68 秒仍然没找到脸——这正是「回扫要重试、要能失败重来」的现实依据。
- 一段时间的 401 来自一个过期浏览器会话，不是服务端故障。
- 生产仍是 v0.35.1：**没有 `face_scan_tasks` 表，旧回扫 bug 仍在生产运行**。这决定了本轮不能声称任何真机改进。

---

## 7. 性能报告

### 7.1 测试环境

Windows 11 宿主 + Docker Desktop（WSL2），容器 `golang:1.26-bookworm`，Go 1.26.12，`modernc.org/sqlite`（纯 Go），单文件 SQLite，`PRAGMA journal_mode=WAL`（沿用项目默认）。**不是生产硬件**，绝对值只能做相对比较。

### 7.2 数据库队列性能（合成事件）

`go test -run TestQueueScale ./internal/store/`，每个规模 200 次认领+完成：

| 事件数 | 建库 | 入队 | 认领+完成（单次） | 队列统计 | 下次到期查询 |
|---|---|---|---|---|---|
| 1,000 | 17 ms | 5 ms（1000 行） | 65 ms / 200 次 = **0.33 ms** | 1.10 ms | 42 µs |
| 10,000 | 165 ms | 37 ms（10000 行） | 57 ms / 200 次 = **0.29 ms** | 8.14 ms | 60 µs |
| 100,000 | 1.77 s | 142 ms（43200 行） | 70 ms / 200 次 = **0.35 ms** | 35.5 ms | 89 µs |

100k 时入队只插了 43200 行，是因为 `end_ms >= fromMS`（30 天窗口）把更老的事件排除了——这本身是窗口过滤生效的旁证。

**修复前后对比（100k 规模）**：

| 指标 | 修复前 | 修复后 | 倍数 |
|---|---|---|---|
| 单次认领 | 13.45–14.96 ms | 0.34 ms | **≈44×** |
| 下次到期查询 | 7.6–9.0 ms | 48–89 µs | **≈158×** |
| 查询计划 | `SEARCH … idx_face_scan_tasks_state` + `USE TEMP B-TREE FOR ORDER BY` | `SEARCH … idx_face_scan_tasks_state_due (state=? AND next_try_ms<?)`，无临时 B 树 | — |

根因：索引原来是 `(state)`，认领要读出整个 state 分区再排序。改成 `(state, next_try_ms, event_id)` 复合索引后，等值 + 范围 + 排序一个结构走完。**部分索引 `… WHERE state='pending'` 试过，SQLite 不用它**（即使把 state 写成字面量），所以没有保留。

注意：`FaceScanQueue`（统计）在 43k pending 时仍要 35 ms，因为它是覆盖索引扫描整个 state 分区。它只在 `GET /api/faces/status` 按需调用，生产库规模（万级）约 1 ms，可接受；如果将来要在 metrics 里高频抓取，需要改成增量计数（D5）。

**这些数字是数据库队列吞吐，不是 AI 回扫吞吐。** 真实回扫速度由推理决定（真机单帧人脸 ~1.68 s），两者不可换算。

### 7.3 30 分钟空载基线（真实执行）

- 命令：`runs/r02/soak-idle.ps1`，容器 `kanjia:ci`，`-p 18601:8600`，无摄像头、无模型、无媒体。
- 采样：每 30 秒一次，`docker stats --no-stream` + `GET /api/health` + `docker top`。
- 实际窗口：`2026-12-09T16:15:22` → `2026-12-09T16:45:14`，58 个有效样本。

| 指标 | 最小 | 平均 | 最大 |
|---|---|---|---|
| CPU % | 0.00 | 0.18 | 3.45 |
| RSS (MiB) | 12.33 | 25.77 | 77.20 |
| 健康检查 | 58/58 `ok` | — | — |
| 线程数 | 1 | 1 | 1 |

- `uptime_s` 单调（23 → 1815），**期间没有重启**。
- RSS 从启动时的 ~77 MiB 稳定下降到 ~20 MiB（前 10 个样本均值 63.0 MiB，后 10 个 20.6 MiB），是 GC 回收后的稳态，**不是增长趋势**。
- 这只证明「空载不崩、不涨、健康检查稳定」。它**不能**证明有摄像头、有回扫时的行为。

### 7.4 带载场景（D1 要求 4 个）

| 场景 | 状态 |
|---|---|
| 正常监控、无回扫 | **NOT RUN**（需要生产部署） |
| 正常监控 + 回扫 | **NOT RUN** |
| 多画面实时 + 回扫 | **NOT RUN** |
| 高负载 + 回扫 | **NOT RUN** |

因此 §D2 的验收目标（首帧 P95 劣化 ≤10%、实时 AI 延迟 P95 劣化 ≤10%）**本轮没有数据，不能声称达标**。

---

## 8. 真实媒体与真机测试

### 8.1 合成媒体（已执行）

环境：容器内 `ffmpeg 5.1.9-0+deb12u1`（Debian 12），`libx264` 可用。命令：`go test -count=1 -v -run 'TestFrameAt' ./internal/runtime/`。

| 测试 | 输入 | 期望 | 结果 |
|---|---|---|---|
| `TestFrameAtReadsARealRecording` | `testsrc` 320×240 / 3 s / libx264 | 解出 320×240 RGB | PASS (0.24s) |
| `TestFrameAtPastTheEndIsNotAnError` | 同上，seek 30 s（超出片长） | 归类可重试，不是永久失败 | PASS (0.23s) |
| `TestFrameAtTellsAnOpenSegmentFromABrokenOne` | 垃圾字节 .mp4：刚写的 vs 改到 1 小时前的 | 前者 `segment_pending`，后者 `corrupt` | PASS (0.16s) |
| `TestFrameAtMissingAndEmptyFiles` | 不存在的文件 / 老的空文件 | 前者 `io_timeout`，后者 `corrupt` | PASS (0.15s) |

这组测试的价值不在覆盖率，而在于**用真实 ffmpeg 的 stderr 校正了分类器**：我原先按字符串把 `moov atom not found` 判为永久损坏，实测发现录制器正在写的分段就是这个报错——那会把正在录的录像判死。修复方式见 §3.3。

在没有 ffmpeg 的环境（`golang:1.26-bookworm` 默认镜像）这 4 个测试会 **SKIP**，全量测试里那 4 个 skip 就是它们；CI 里装了 ffmpeg，所以 CI 上会真跑。

### 8.2 真机端到端（F2）

**NOT RUN。** 生产仍是 v0.35.1，本轮红线禁止部署。因此：

- 没有 v0.35.1 vs 候选版本的对照数据；
- 没有真实米家摄像头下的回扫命中率对比；
- 没有真实人脸样本的漏检/误检统计。

已知的真机数字只有一个：单帧人脸推理 1.68 s（960×960，`persons=1`，未检出人脸）。它是一次日志，不是平均值或最坏值。

---

## 9. CI、安全及供应链

### 9.1 CI 配置（已改）

`.github/workflows/ci.yml` 两个 job：

**test**：checkout → setup-go（版本取自 `go.mod`）→ `python3 scripts/check_encoding.py` → 安装 ffmpeg → `CGO_ENABLED=1 go build ./...` → `go vet ./...` → `go test -count=1 ./...` → `go test -race -count=1 ./internal/store/ ./internal/runtime/ ./internal/httpapi/ ./internal/hub/` → setup-node 22 + `python3 scripts/check_js_syntax.py` → `go install golang.org/x/vuln/cmd/govulncheck@v1.10.0` + 执行（**没有 `|| true`**）。

**docker**：`docker build --build-arg VERSION=ci-<sha> --build-arg COMMIT=<sha>` → `docker run --rm kanjia:ci -version` → 无摄像头启动（`-p 18600:8600`）→ 轮询 `/api/health` 60 次 × 1 s → 打印 `docker inspect -f '{{.State.Running}}'` → 日志过滤 `password|administrator`（首次启动会打印随机管理员口令）→ 不健康则失败 → `always()` 清理容器。

固定版本：`GOVULNCHECK_VERSION: v1.10.0`、`NODE_VERSION: "22"`。工具安装失败不会被当成通过：`check_js_syntax.py` 找不到 node 时 **exit 2**，govulncheck 安装失败会让步骤直接失败。

**实际状态：远端 CI 未触发（本轮不推送）。** 上述步骤已在本地容器里逐条等价执行，结果见 §10。不能声称「线上 CI 已通过」。

### 9.2 构建可复现（已改）

| 项 | 修复前 | 修复后 |
|---|---|---|
| `go mod download` | `|| true`（失败被吞） | 不加 `|| true`，下载失败即构建失败 |
| 健康检查 | 无 | `HEALTHCHECK --interval=30s --timeout=5s --start-period=25s --retries=3 CMD curl -fsS http://127.0.0.1:8600/api/health` |
| 构建上下文 | 无 `.dockerignore`（`dist/`、`runs/`、`android/` 全进上下文） | 新增 `.dockerignore` |
| 版本注入 | 有（`VERSION`/`COMMIT`） | 保留 |

本地验证：`docker build --build-arg VERSION=ci-local --build-arg COMMIT=f9911af -t kanjia:ci .` 成功；`docker run --rm kanjia:ci -version` → `kanjia ci-local (f9911af) linux/amd64 go1.26.12`；无摄像头启动后 `GET /api/health` → `{"ok":true,...}`，`docker inspect` → `true healthy`。

**未做**：把生产容器改成非 root。理由是按复审要求，`data_dir` 现有属主与非 root 运行的兼容性没有验证过，本轮不冒险。

### 9.3 安全（部分）

| 项 | 结论 |
|---|---|
| 回扫/重试接口权限 | `POST /api/faces/scan`、`/pause`、`/resume` 均为 `requireAuth`；只读 API key 被 `requireAuth` 以 403 `read_only` 拒绝；`/api/faces/rebuild` 是 `requireAdmin` |
| token 出现在 URL/日志 | 缩略图与 HLS 支持 query token（既有设计），日志里 `queryForLog` 已脱敏；本轮未新增 token 入 URL 的地方 |
| 任务错误泄露本机路径 | **确认存在，已修**：`last_error` 原样存绝对路径，经 `/api/faces/status` 可读。现在 `scanErrorText` 把 `data_dir` / `recordings_dir` 替换成 `<data>` |
| 任务错误泄露摄像头凭据 | 未发现：错误来源是 ffmpeg 与文件系统，不含 RTSP URL |
| 实际监听范围 | 生产是 `network_mode: host`，`http :8600`、`rtsp [::]:8654`。**host 网络不等于只监听局域网**，是否可达取决于宿主防火墙；这一点写进报告但未改（改网络模式属于部署决策） |
| CSP | 新增 `Content-Security-Policy-Report-Only` + `Permissions-Policy: camera=(), microphone=(), geolocation=(), payment=(), usb=()`；`X-Frame-Options`、`Referrer-Policy`、`X-Content-Type-Options` 保持 |
| 为什么 CSP 只 Report-Only | 前端用 `innerHTML` 拼 DOM、播放器用 `blob:`/XHR；直接强制会打断实时预览。先观察一轮违规再切强制 |
| Cookie 鉴权迁移 | **未做**（有意）。会影响 Android、API Key、Home Assistant、播放器与 CSRF，属于独立课题 |

CSP 审查依据：无内联 `<script>`（0 命中）、无内联事件属性（9 处命中是 `content="` 误报）、无外部主机（除 `ntfy.sh` / `example.com` / `w3.org` 字面量）、无 vendored hls.js（原生 HLS + MSE）、blob URL 出现在 `api.js` / `player.js` / `settings.js` / `share.js`。

### 9.4 供应链与许可（已改）

| 项 | 处理 |
|---|---|
| InsightFace 代码 vs 权重 | `NOTICES.md` 明确：代码 MIT，**`buffalo_l` 权重仅限非商业研究**；把权重打进镜像需要另行授权 |
| 实际分发的模型 | 仓库与发布资产**都不含 `.onnx`**（`git ls-files` 验证，`.gitignore` 有 `models/*.onnx`、`lib/*.so`）。README 原来说「yolo11n.onnx 随仓库提供」是错的，已改 |
| Ultralytics YOLO | 默认 AGPL-3.0，商用需其商业许可；本项目不分发模型，由使用者自备 |
| OpenCV Zoo（YuNet/SFace） | 逐模型许可，以该目录声明为准 |
| 小米 SDK BYOB | 保持「不打包、不镜像、运行时自行放置」，`NOTICES.md` 已写明非 OSI 许可与禁止再分发 |
| go2rtc | 依赖 `github.com/AlexxIT/go2rtc v1.10.0`（Apache-2.0），未复制其源码到本仓库 |
| 发布/部署命令的密码传递 | `scripts/deploy.py` 不再把密码拼进远端命令（会出现在主机 `ps` 里），改为写 stdin；`--password` 保留但警告，推荐 `KANJIA_SSH_PASS` 或交互输入 |

**govulncheck 通过只代表该次扫描范围内没有已知漏洞通告，不代表系统没有漏洞。**

### 9.5 发现的真实凭据泄露（本轮新增，优先级高于功能修复）

做凭据扫描（`runs/r02/cred_scan.py`，正则匹配 `pass/password/secret/token/apikey` 赋值字面量，覆盖全部 `git ls-files`）时发现：

- **`scripts/_sftp_speed.py` 里硬编码了生产主机的 SSH 口令**，账号名、主机地址也一并写在同一处。该文件**已被 git 跟踪**，并且存在于仓库的**第一个提交**（`8bfe7bc`）里。
- 仓库 `https://github.com/lebond2021/kanjia` 未登录即可访问（`HEAD` 请求返回 200），也就是说这个口令从初始提交起就公开可读。
- 用 `git log --all -S "<口令>"` 能定位到 1 个提交，说明它在历史里只有一处，但**只在 HEAD 里删掉并不等于从历史里删掉**。

处理：

1. 已把该脚本改成从环境变量读取（`KANJIA_HOST` / `KANJIA_USER` / `KANJIA_SSH_PASS`，样本路径可用 `KANJIA_SAMPLE` 覆盖），文件里不再有任何口令字面量。
2. **没有**改写 git 历史、没有 force push（属于破坏性操作，需要单独授权）。
3. 报告与所有文档里都不出现该口令本身，只描述位置与影响。

**必须由用户执行的动作（本轮无权代办）：**

- **立即更换该账号口令**，并检查该账号是否被用于其他服务（口令复用会放大影响）。改完之后旧提交里的字符串才真正失效。
- 若要让历史里也不再出现，需要在获得授权后用 `git filter-repo`（或 BFG）重写历史并 force push；这会改写所有已发布提交的哈希，需要所有克隆重新拉取，属于发布流程决策，不在本轮范围。
- 顺带：`scripts/` 下还有约 170 个一次性探针脚本硬编码了内网地址（不是凭据，但会暴露网络拓扑），建议在正式发布前整体清理或移出仓库。

这一条不改变本轮「回扫」的技术结论，但它单独构成**发布阻塞项**：在口令轮换完成前，不建议对外宣传新版本，也不建议把该仓库当作可公开引用的示例。

---

## 10. 全量测试记录

所有命令在容器 `golang:1.26-bookworm` 内执行（`scripts/go.ps1` 因 Windows 执行策略无法运行，改用等价的 `docker run`）：

```
docker run --rm -v "C:\Users\nick\Documents\micamera\kanjia:/src" -w /src \
  -v kanjia-gomod:/go/pkg/mod -v kanjia-gocache:/root/.cache/go-build \
  -e CGO_ENABLED=1 -e GOPROXY=https://goproxy.cn,direct -e GOFLAGS=-mod=mod \
  golang:1.26-bookworm <cmd>
```

| # | 命令 | 退出码 | 结果 |
|---|---|---|---|
| 1 | `python3 scripts/check_encoding.py` | 0 | `660 files scanned, 0 with problems` |
| 2 | `go build ./...` | 0 | — |
| 3 | `go vet ./...` | 0 | — |
| 4 | `go test -count=1 ./...` | 0 | 全部包 ok（store 7.9s、httpapi 15.1s、runtime 4.7s、hub 1.0s） |
| 5 | `go test -race -count=1 ./internal/store/` | 0 | ok 108.2s |
| 6 | `go test -race -count=1 ./internal/runtime/` | 0 | ok 11.9s |
| 7 | `go test -race -count=1 ./internal/httpapi/` | 0 | ok 45.1s |
| 8 | `go test -race -count=1 ./internal/hub/` | 0 | ok 2.0s（修复前 FAIL，见 §3.1 第 6 条发现） |
| 9 | `go run golang.org/x/vuln/cmd/govulncheck@latest ./...` | 0 | `No vulnerabilities found.` |
| 10 | `python3 scripts/check_js_syntax.py` | **2** | 容器内没有 node → 明确失败（不是静默通过）。在装有 Node 24 的 Windows 上执行同一脚本：`20 files checked, 0 with problems` |
| 11 | `go test -run TestQueueScale -v ./internal/store/` | 0 | 3 个规模全通过，数字见 §7.2 |
| 12 | `go test -v -run 'TestFrameAt' ./internal/runtime/`（装 ffmpeg 后） | 0 | 4/4 PASS，见 §8.1 |
| 13 | `go test -count=1 -v ./...` 汇总计数（日志 `runs/r02/test-verbose.log`） | 0 | `501 PASS` / `0 FAIL` / `4 SKIP` |
| 14 | `node --input-type=module -e "import('./views/settings.js')"`（Windows, Node 24） | 0 | `IMPORT-OK`——整条模块图能解析、标识符都能解析到，不只是语法过 |
| 15 | `docker build … -t kanjia:ci .` + `docker run --rm kanjia:ci -version` | 0 | `kanjia ci-local (f9911af) linux/amd64 go1.26.12`，digest 见 §2.2 |
| 16 | 无摄像头启动 + `GET /api/health` + `docker inspect` | 0 | `{"ok":true,"uptime_s":7}`，`running healthy`；`GET /assets/js/views/settings.js` 里能搜到 `fScanPause`，确认新前端真的进了二进制 |

计数（`go test -count=1 -v ./...` 汇总）：**501 PASS / 0 FAIL / 4 SKIP**。4 个 SKIP 是 §8.1 的 ffmpeg 依赖测试（容器内无 ffmpeg），装 ffmpeg 后单独执行全部通过。

### 10.1 本轮新增/改写的测试

| 文件 | 内容 |
|---|---|
| `internal/store/face_scan_tasks_test.go` | 16 个用例：幂等入队、可恢复失败重试、永久失败终止、租约回收、1050 条长历史覆盖、8 goroutine 并发认领、写失败保留旧候选、模型变更只翻自己的行、计数与库一致、老库自动建表、**过期认领不能覆盖**、事件删除级联、窗口边界、阻塞行不判死、按原因码收窄重试、统计与行一致 |
| `internal/runtime/face_scan_test.go` | 退避表、重试计划（4 次执行/终态/阻塞不终态）、13 行错误分类表（含真实 ffmpeg 串）、二次回扫 409、未启用时的提示、**无客户端也能跑完队列**、暂停/继续、推理失败不算完成、中断后只恢复一次、有人看直播时让路 |
| `internal/store/migrate_v035_test.go` | 真实 v0.35.1 schema 建库 → 升级 → 列/索引/计数/初始化状态/`integrity_check` 全查；再用旧语句形状回归（回滚证据） |
| `internal/store/backup_restore_test.go` | `VACUUM INTO` 一致性备份 → 重开 → 完整性/行数/可认领 |
| `internal/store/face_scan_queue_scale_test.go` | 1k/10k/100k 规模 + `EXPLAIN QUERY PLAN` 断言（必须用 `idx_face_scan_tasks_state_due`，不得出现 `TEMP B-TREE`） |
| `internal/runtime/face_native_media_test.go` | 4 个真 ffmpeg 测试（无 ffmpeg 时显式 SKIP） |
| `internal/httpapi/security_headers_test.go` | 断言 CSP-Report-Only / Permissions-Policy / 三个基础头，且**没有**强制 CSP |
| `internal/httpapi/faces_scan_api_test.go` | 接口契约：回扫返回的 13 个字段都在（页面逐个打印）、`/api/faces/status` 带 `queue`+`worker` 且数值与库一致、暂停/继续真的翻转运行时状态、viewer 账号三个写接口全部 403 `read_only` 且**没有触达运行时**、读状态仍然 200 |

G 阶段 15 条要求的对应关系：

| 要求 | 覆盖 |
|---|---|
| 1 后台任务到期自动推进 | `TestWorkerDrainsQueueWithoutAClient`、`TestRecoverableFailureIsRetried` |
| 2 客户端取消/断开/退出 | 取消 → `ReleaseFaceScanTask`；退出 → `TestInterruptedTaskResumesOnce` |
| 3 过期执行者不能覆盖 | `TestExpiredClaimCannotOverwrite` |
| 4 重试次数与退避时间 | `TestScanRetryPlan`、`TestScanBackoff` |
| 5 挂载丢失后恢复不被判死 | `TestBlockedRowsWaitWithoutGivingUp` |
| 6 取帧成功但推理/入库失败不算完成 | `TestFailedInferenceIsNotDone` |
| 7 部分候选失败不丢旧候选 | `TestFailedCandidateWriteKeepsExistingRows` |
| 8 提交前退出不产生重复 | `TestInterruptedClaimIsRecovered` |
| 9 人工标注与回扫并发 | `TestDeleteFaceCandidatesForEventKeepsNamedRows` |
| 10 事件删除后队列清理 | `TestDeletingAnEventDropsItsTask` |
| 11 不超出请求窗口/镜头 | `TestEnqueueRespectsTheWindow` |
| 12 旧库迁移与回滚 | `TestUpgradeFromV0351`、`TestOldQueriesStillWorkOnAnUpgradedDatabase` |
| 13 模型标识变化/未知版本 | `TestModelChangeRequeuesOnlyItsOwnRows`（同模型名换文件仍是已知缺口，见 §3.7） |
| 14 前端/API 状态与权限一致 | `TestFaceScanEndpointReportsEveryOutcome`（13 个字段名与页面一致）、`TestFaceScanPauseResumeRoundTrips`、`TestFaceScanNeedsWriteAccess`、`TestSecurityHeaders`；页面侧另有 `node --input-type=module -e "import('./views/settings.js')"` → `IMPORT-OK`（模块图能解析、标识符都能解析到） |
| 15 回扫负载下实时链路受保护 | **未覆盖**（需要带载环境），代码里只有 `liveBusy` 让路逻辑 |

---

## 11. 升级及回滚验收

全部在隔离环境（临时目录 + 真实 v0.35.1 schema）执行，未接触生产数据库。

### 11.1 备份

`ExecWrite(ctx, "VACUUM INTO ?", backup)`——与 `internal/httpapi/handlers_backup.go:175` 用的是同一个原语，WAL 模式下能得到一致快照，不需要停机复制。测试 `TestBackupAndRestoreRoundTrip` 验证：快照 → 重开 → `integrity_check` ok → persons/faces/face_labels/face_candidates/events/face_scan_tasks 行数一致 → 快照上能正常认领任务。

### 11.2 旧库迁移（真实 schema）

`internal/store/testdata/schema-v0.35.1.sql` 是 `git show f9911af:internal/store/schema.sql` 的原样导出。`buildV0351` 按它建库并灌入：1 个摄像头、1 个镜头、1 个人物（含 512 维向量）、5 个事件、1 个候选、1 条人工标注、1 个录像段。

5 个事件刻意覆盖初始化矩阵：

| 事件 | 老状态 | 期望 | 实际 |
|---|---|---|---|
| 1 | `face_scan_ms>0`，`face_status` 空 | pending（要重扫） | pending ✓ |
| 2 | `face_scan_ms>0`，`face_status='no_face'` | done（已确认过） | done ✓ |
| 3 | 未动过 | pending | pending ✓ |
| 4 | 有候选（质量 0） | pending（不算已确认） | pending ✓ |
| 5 | `type='vehicle'` | 不入队 | 无行 ✓ |

其他断言：`claim_token` / `last_reason` 列存在；认领计划已用 `idx_face_scan_tasks_state_due`；persons/faces/face_labels/face_candidates 各 1 行不变；`faces.model` 回填为 `sface-128`；`PRAGMA integrity_check` = ok。耗时 0.35 s。

### 11.3 回滚

`TestOldQueriesStillWorkOnAnUpgradedDatabase` 在升级后的库上执行 v0.35.1 的语句形状（插入事件、更新 `face_scan_ms`/`face_status`、按时间倒序取候选、列人物事件、`faces JOIN persons` 取向量、取标注、删 `event_faces`），全部成功。

结论：**回滚只需换回旧二进制**，因为升级只「新增一张表 + 两个列 + 改索引」，没有改任何既有列或语义。`DROP TABLE face_scan_tasks` **不是**回滚步骤（会丢队列历史），只在确认不再需要时手工执行。`testdata/schema-v0.35.1.sql` 是纯测试夹具，不参与运行时。

### 11.4 未验证的部分

- 生产库真实迁移（需要在生产上执行，需授权）；
- 回滚窗口期内新产生的录像与事件的处置（方案：它们会留在 events 表，旧版本正常读取；队列行在回滚后不参与任何查询）；
- 备份文件的异地保存与恢复演练（本轮只验证了本机快照与还原）。

---

## 12. 实际代码修改

### 12.1 新增文件

| 文件 | 作用 | 关键点 |
|---|---|---|
| `internal/runtime/face_worker.go` | 后台消费者 | `startFaceWorker` / `faceWorkerLoop` / `faceWorkerTick` / `liveBusy` / `PauseFaceScan` / `FaceWorkerStatus` |
| `internal/runtime/face_scan_classify.go` | 失败分类 | `classifyScanFailure`、`scanFailureEnv`、`scanErrorText`（路径脱敏） |
| `internal/store/face_scan_tasks.go` | 队列持久层（Round 01 引入，本轮重写） | claim token、12 个原因码、`FaceScanQueue` 统计、`NextFaceScanDueMS` |
| `internal/runtime/face_native_media_test.go` | 真 ffmpeg 测试 | 4 个用例 |
| `internal/store/migrate_v035_test.go` + `testdata/schema-v0.35.1.sql` | 迁移/回滚演练 | 真实旧 schema |
| `internal/store/backup_restore_test.go` | 备份还原 | `VACUUM INTO` |
| `internal/store/face_scan_queue_scale_test.go` | 规模测试 | 查询计划断言 |
| `internal/httpapi/security_headers_test.go` | 安全头 | 断言 Report-Only |
| `internal/httpapi/faces_scan_api_test.go` | 接口契约与权限 | 字段名与页面一致、暂停/继续真的翻转状态、viewer 403 |
| `scripts/check_js_syntax.py` | JS 语法门禁 | node 缺失 → exit 2 |
| `.dockerignore` | 构建上下文 | 排除 `dist`/`runs`/`android` |
| `docs/audits/ROUND-02-REPORT.md` | 本报告 | — |

### 12.2 关键逻辑前后对照

**认领排序**

```go
// 之前：新事件优先，老任务永远排不上
ORDER BY start_ms DESC, event_id DESC LIMIT 1

// 现在：谁到点谁先跑，同时生成认领令牌
ORDER BY next_try_ms ASC, event_id ASC LIMIT 1
// 同一个 writeTx 内 UPDATE ... SET state='running', attempts=attempts+1, claim_token=?
```

**失败判定**

```go
// 之前：字符串命中即永久
func scanFailurePermanent(err error) bool {
    if errors.Is(err, os.ErrNotExist) { return true }   // 挂载掉了 → 全部判死
    ...
}

// 现在：先看环境，再看错误类型，最后才看字符串
if !env.RootOK { return scanFailure{Reason: ReasonMountMissing, Blocked: true} }
if errors.Is(err, errSegmentOpen) { return scanFailure{Reason: ReasonSegmentPending} }
```

**缩略图写入**

```go
// 之前：直接写目标路径，崩溃会留下半个 jpg 被 DB 引用
fh, _ := os.Create(path); jpeg.Encode(fh, img, ...)

// 现在：临时文件 + 原子重命名
fh, _ := os.Create(path + ".tmp")
if jpeg.Encode(...) != nil { os.Remove(tmp); return "" }
if fh.Close() != nil { os.Remove(tmp); return "" }
if os.Rename(tmp, path) != nil { os.Remove(tmp); return "" }
```

**清理保护**

```sql
DELETE FROM face_candidates
 WHERE event_id = ?
   AND quality < ?
   AND thumb_path NOT IN (...)                       -- 本轮新写入的保留
   AND id NOT IN (SELECT candidate_id FROM face_labels)  -- 人工标注永不清
```

**索引**

```sql
-- 之前：单列 state，认领要排序整个分区
CREATE INDEX idx_face_scan_tasks_state ON face_scan_tasks(state);
-- 现在：等值 + 范围 + 排序一个结构
CREATE INDEX idx_face_scan_tasks_state_due ON face_scan_tasks(state, next_try_ms, event_id);
```

### 12.3 接口变更

| 接口 | 变更 | 兼容性 |
|---|---|---|
| `POST /api/faces/scan` | 请求体新增可选 `retry_failed`、`reasons`；响应新增 `blocked`、`requeued`、`queue_failed` | 增量，旧客户端不受影响 |
| `POST /api/faces/scan/pause` | 新增 | — |
| `POST /api/faces/scan/resume` | 新增 | — |
| `GET /api/faces/status` | 新增 `queue`、`worker` 两个对象 | 增量 |
| `GET /metrics` | 未改（避免高基数标签） | — |

### 12.4 前端与文档

前端是预构建的纯 ES 模块（`internal/web/dist/`，无打包步骤，`//go:embed` 进二进制），所以改动直接落在 `assets/js/views/settings.js`：

| 改动 | 内容 | 为什么 |
|---|---|---|
| 新增「暂停回扫 / 继续回扫」按钮 | 调 `POST /api/faces/scan/pause` / `resume`，按钮文案跟随 `worker.paused` | 有人要用全部算力看回放时，需要一个开关，而不是去改配置重启 |
| 新增队列状态行 `#fQueue` | 由 `queueText(st)` 生成：后台在跑/已暂停/未运行、上次动作、那批几个、让路次数、待处理/到期/环境阻塞/已放弃/已完成、原因前 3 名、最近错误 | 以前「没进展」有三种完全不同的原因（在退避、存储没挂、真的没脸），界面上长得一模一样 |
| 原因码中文映射 `reasonLabel` | 12 个原因码 → 「存储没挂上」「分段还没写完」「权限不对」「读取超时」「文件损坏」「录像已被清理」… | 让 `last_error` 里的机器码能被人读懂，同时不把英文错误串直接摊在界面上 |
| 回扫结果摘要加 `blocked` | 「N 个等存储恢复」 | 挂载类失败既不是失败也不是完成，必须单独说 |
| 按钮空值保护 | `const pauseBtn = body.querySelector("#fScanPause"); if (pauseBtn) …` | 旧版缓存页面不会因为找不到元素就整块渲染失败 |

文档同步（`README.md` / `docs/roadmap.md` / `docs/design-notes.md` / `docs/release-notes-v0.36.0.md` / `NOTICES.md`）：

- `README.md`：把「回扫是队列」那一段改写成「队列 + 后台消费者」，补上关掉页面也继续、4 次执行与三段时间、环境故障永不判死、认领令牌、让路与暂停、`retry_failed` + `reasons`、`queue`/`worker` 两个观测入口；`limit` 的说明从「硬上限」改成「这一轮最多认领几个事件」。
- `docs/roadmap.md`：新增 v0.36.0 第二轮条目（现象/根因一~五/修法/附带/状态）。
- `docs/design-notes.md`：新增一节说明为什么消费者要独立于 HTTP、为什么每批 3 个、为什么要暂停、为什么重试从 3 次改 4 次、「文件不存在」为什么不再等于永久失败、为什么认领要带 token、索引为什么换成三列复合、以及没做的资源隔离。
- `NOTICES.md`：新增模型文件许可表（YOLO AGPL、OpenCV Zoo 逐模型、InsightFace 代码 MIT ≠ buffalo_l 权重仅限非商用研究）。
- `scripts/deploy.py`：`--password` 不再拼进远端命令行（`ps` 可见），改用 stdin 传 sudo 密码，并支持 `KANJIA_SSH_PASS` / 交互式 `getpass`。

---

## 13. 发布审核表

| # | 门禁 | 判定 | 证据 |
|---|---|---|---|
| 1 | 已确认 P0 缺陷全部修复 | **PASS** | 后台消费者、挂载误判两条 P0 均已修，测试见 §10.1 |
| 2 | 任务生命周期专项测试通过 | **PASS** | 16 + 6 个用例，§10.1 |
| 3 | 候选数据一致性专项测试通过 | **PASS** | §5 十项，其中第 10 项部分（孤儿文件只识别不清理） |
| 4 | 全量测试通过 | **PASS** | 501 PASS / 0 FAIL / 4 SKIP（skip 为缺 ffmpeg，装后 4/4 通过） |
| 5 | race 测试通过 | **PASS** | store 108.2s / runtime 11.9s / httpapi 45.1s / hub 2.0s，无 DATA RACE |
| 6 | 编码门禁通过 | **PASS** | 660 文件 0 问题 |
| 7 | govulncheck 通过 | **PASS** | No vulnerabilities found |
| 8 | Docker 镜像从明确源码快照构建成功 | **PASS** | `kanjia:ci` digest `sha256:65865293…`，`-version` 输出 `ci-local (f9911af)`，`/api/health` ok，`docker inspect` healthy |
| 9 | 无摄像头最小启动 | **PASS** | 容器启动后 `/api/health` ok，`healthy` |
| 10 | 真实媒体端到端 | **PARTIAL** | 合成媒体 4/4 通过；**真机 NOT RUN** |
| 11 | 升级演练 | **PASS**（隔离） | `TestUpgradeFromV0351` |
| 12 | 回滚演练 | **PASS**（隔离） | 旧语句回归通过；生产未演练 |
| 13 | 人工标注/历史数据无丢失 | **PASS** | 迁移后各表行数不变；清理语句带标注保护 |
| 14 | 实时链路资源保护达标（P95 ≤10%） | **BLOCKED** | 无带载数据 |
| 15 | 2 小时并发 / 24 小时稳定性 | **NOT RUN** | 只完成 30 分钟空载 |
| 16 | 发布说明与实际行为一致 | **PASS** | `docs/release-notes-v0.36.0.md` 已按实际重写，限制如实列出 |
| 17 | 正式发布资产构建与校验 | **NOT RUN** | 未打标签、未推送、未生成 `.sha256` |
| 18 | 线上 CI 通过 | **NOT RUN** | 本地等价执行；远端未触发 |
| 19 | 仓库内无有效凭据 | **FAIL** | §9.5：`scripts/_sftp_speed.py` 曾硬编码生产 SSH 口令，且存在于公开仓库的首个提交。HEAD 已修，历史未清理，口令**尚未轮换** |

### 最终结论：**NO-GO（待验证）**

阻塞项按顺序：

0. **生产 SSH 口令轮换**（门禁 19）：口令曾出现在公开仓库的历史提交里，轮换之前其他一切发布动作都没有意义。这一项只能由用户执行。
1. **真机端到端**（门禁 10）：需要在生产或等价环境部署候选版本，跑一轮真实回扫并对比 v0.35.1。
2. **带载资源数据**（门禁 14）：四个场景的 P50/P95/P99。
3. **长跑**（门禁 15）：2 小时与 24 小时。
4. **发布资产**（门禁 17）：打标签、构建、`sha256`、镜像 digest 与源码快照对应。

即使这四项补齐，也只代表「技术上具备发布资格」，不代表获得推送、打标签、正式发布或生产部署的授权。

---

## 14. 技术债务与后续建议

按「风险 × 收益 ÷ 复杂度」排序：

| # | 债务 | 风险 | 收益 | 复杂度 | 依赖 |
|---|---|---|---|---|---|
| D1 | 孤儿缩略图/`.tmp` 文件没有对账工具 | 中（磁盘缓慢增长，`data/faces` 已 1.9 MB 不致命） | 中 | 低 | 需要先有「DB 引用集合」查询，已有 `face_candidates` 全表 |
| D2 | done 队列行不自动清理 | 低（每行 ~100 B，10 万事件约 10 MB） | 低 | 低 | 需要先定保留天数策略 |
| D3 | 长任务不续租（10 分钟租约） | 低（单事件秒级） | 低 | 中 | 若将来做整段视频分析才需要 |
| D4 | 模型文件同名替换检测不到 | **中高**（换模型后准确率静默下降） | 高 | 低 | 把文件大小/首块哈希放进 `/api/faces/status`，换模型时提示重建 |
| D5 | `FaceScanQueue` 每次全分区扫描 | 低（35 ms @43k，按需调用） | 中 | 中 | 若要进 `/metrics` 需改增量计数 |
| D6 | 生产 187 个 PID、约 135 GB 悬空镜像 | 中（磁盘与进程数） | 高 | 低 | 需要用户授权清理 |
| D7 | 遗留调试容器仍在跑（见 §6） | 低（无共享数据） | 中 | 低 | 需要用户授权停止 |
| D8 | 回扫与实时无独立资源配额 | 中（真机表现未知） | 高 | 高 | 需要 D1 的带载数据先落地 |
| D9 | 前端没有浏览器级自动化测试 | 低（本轮用接口契约测试 + 模块图导入 + 构建产物核对代替） | 中 | 中 | 本机 `npm` 是桩（`npm cli not found`），playwright 起不来；需要先修工具链 |

### Round 03 建议（3–5 项）

1. **真机灰度部署与对照**：把候选版本部署到生产（需授权），同一事件窗口对比 v0.35.1 的覆盖率、候选数、失败分类与耗时；这是解除 NO-GO 的唯一路径。
2. **带载性能测量与保护**：按 D1 的四个场景采样，验证「看直播就让路」是否足够；若 P95 劣化 >10%，再引入后台 ffmpeg 并发上限或推理排队优先级。
3. **模型身份可见化（D4）**：状态页显示识别模型文件的大小/哈希，换模型后提示「需要重建人物库特征」，避免静默掉准确率。
4. **孤儿文件对账（D1）**：先出 dry-run 报告（按 DB 引用判断），确认无风险后再提供删除入口。
5. **长跑与运维清理**：补齐 2h/24h 稳定性；清理悬空镜像与遗留容器（需授权）。

### 前端验证到什么程度

本轮**没有**做真人点击测试：本机的 `npm`/`npx` 是 DeepSeek Harness 的桩（执行报 `npm cli not found`），playwright 无法启动。替代证据有三条：① `node --input-type=module -e "import('./views/settings.js')"` 返回 `IMPORT-OK`，整条模块图能解析、标识符都能解析到；② `TestFaceScanEndpointReportsEveryOutcome` 断言页面会打印的 13 个字段名全部存在、`queue`/`worker` 数值与库一致，`TestFaceScanPauseResumeRoundTrips` 断言暂停/继续真的翻转运行时状态；③ 重新构建镜像后从容器里 `GET /assets/js/views/settings.js` 能搜到 `fScanPause`，确认新前端确实进了二进制而不是只改了源码。这三条覆盖「字段名对不上」「状态没生效」「改了没打进去」三类真实故障，但不覆盖布局错位与交互细节。

### 是否可以进入「视频引擎与录像可靠性优化」阶段

**建议：先不要。** 理由：视频引擎优化的前提是「能稳定测量回扫对实时链路的影响」，而本轮的门禁 14/15 都还没有数据；在没有带载基线的情况下改媒体引擎，无法判断改动是变好还是变坏。建议 Round 03 先完成真机部署与带载测量，再进入该阶段。

---

## 15. 附录

### 15.1 关键 SQL

```sql
-- 入队（一条语句覆盖整个窗口，幂等）
INSERT OR IGNORE INTO face_scan_tasks
  (event_id, lens_id, start_ms, state, attempts, next_try_ms, model, created_at)
SELECT e.id, e.lens_id, e.start_ms,
       CASE WHEN EXISTS (SELECT 1 FROM face_candidates fc
                          WHERE fc.event_id = e.id AND fc.quality >= 0.5)
              OR (e.face_scan_ms > 0 AND e.face_status <> '')
            THEN 'done' ELSE 'pending' END,
       CASE WHEN e.face_scan_ms > 0 THEN 1 ELSE 0 END,
       ?, ?, ?
  FROM events e
 WHERE e.type = 'person' AND e.end_ms >= ?
   AND NOT EXISTS (SELECT 1 FROM face_scan_tasks t WHERE t.event_id = e.id);

-- 认领（写事务内 SELECT + UPDATE）
SELECT event_id, lens_id, start_ms, state, attempts, next_try_ms, claimed_ms,
       claim_by, model, last_error, frames, faces, stored, finished_ms, created_at,
       claim_token, last_reason
  FROM face_scan_tasks
 WHERE state = 'pending' AND next_try_ms <= ?
 ORDER BY next_try_ms ASC, event_id ASC
 LIMIT 1;

-- 完成（认领者校验）
UPDATE face_scan_tasks
   SET state='done', frames=?, faces=?, stored=?, finished_ms=?, claim_token=''
 WHERE event_id = ? AND claim_token = ?;

-- 队列视图
SELECT state, COUNT(*) FROM face_scan_tasks GROUP BY state;
```

### 15.2 查询计划（修复后）

```
claim:    SEARCH face_scan_tasks USING INDEX idx_face_scan_tasks_state_due (state=? AND next_try_ms<?)
next_due: SEARCH face_scan_tasks USING COVERING INDEX idx_face_scan_tasks_state_due (state=?)
stats:    SCAN face_scan_tasks USING COVERING INDEX idx_face_scan_tasks_state_due
```

修复前：

```
claim:    SEARCH face_scan_tasks USING INDEX idx_face_scan_tasks_state (state=?)
          USE TEMP B-TREE FOR ORDER BY
```

### 15.3 脱敏日志样本

```
### encoding        check_encoding: 660 files scanned, 0 with problems
### test            ok kanjia/internal/store 7.505s / runtime 4.538s / httpapi 12.299s
### race-hub        ok kanjia/internal/hub 2.041s
### govulncheck     No vulnerabilities found.
### js-syntax       check_js_syntax: 20 files checked, 0 with problems   (Windows, node 24)
### media tests     --- PASS: TestFrameAtReadsARealRecording (0.24s) … 4/4
```

生产日志（已脱敏，不含 IP、口令、人名）：

```
msg="face: no face found" event=87xx lens=<lens>#1 frame=960x960 persons=1 native=true ms=1680
msg="clip backfill" made=7 failed=0 skipped=1 bytes=1764978 ms=0
```

### 15.4 本轮使用的占位符

| 占位符 | 指代 |
|---|---|
| `<data>` | 运行时的 `data_dir` 或 `recordings_dir`（队列错误信息里替换） |
| `<lens>` | 摄像头镜头标识 |
| `<name>` | 人物姓名（生产日志中出现过，报告里一律省略） |
| `ci-local` / `f9911af` | 本地构建版本串与提交号 |

### 15.5 复现步骤（任一条都可独立执行）

```bash
# 全量门禁
docker run --rm -v "$PWD:/src" -w /src -v kanjia-gomod:/go/pkg/mod \
  -v kanjia-gocache:/root/.cache/go-build -e CGO_ENABLED=1 \
  -e GOPROXY=https://goproxy.cn,direct -e GOFLAGS=-mod=mod \
  golang:1.26-bookworm sh /src/runs/r02/gate2.sh

# 队列规模与查询计划
docker run --rm ... golang:1.26-bookworm \
  go test -count=1 -v -run TestQueueScale ./internal/store/

# 真实 ffmpeg 媒体测试（需 ffmpeg）
docker run --rm ... golang:1.26-bookworm sh /src/runs/r02/media.sh

# 旧库升级/回滚
docker run --rm ... golang:1.26-bookworm \
  go test -count=1 -v -run 'TestUpgradeFromV0351|TestOldQueriesStillWork|TestBackupAndRestore' ./internal/store/
```
