# Kanjia NVR Round 03 报告

> 本文自包含：不依赖 Round 01/02 报告也能读懂本轮做了什么、没做什么、凭什么这么判断。
> 历史报告保留原文：`docs/audits/ROUND-01-REPORT.md`、`docs/audits/ROUND-02-REPORT.md`、`docs/audits/AUDIT-ROUND-02.md`。
> 原始实施计划保留：`docs/plans/ROUND-03-IMPLEMENTATION.md`（本报告取代其验收口径，差异见 §3.3）。

## 1. 执行摘要

### 1.1 本轮实际完成的事

| # | 事项 | 结果 |
|---|---|---|
| 1 | 凭据事故状态建立 | 已定性为「已泄露」，明确在轮换确认前不连接生产；`SECURITY.md` 写入处置顺序（先轮换、后决定历史重写） |
| 2 | 全范围凭据扫描工具化 | `scripts/check_secrets.py`（工作树 / 暂存区 / 历史三种模式，只报位置不报值） |
| 3 | 扫描接入门禁 | CI 强制步骤 + `.githooks/pre-commit`（`git config core.hooksPath .githooks` 启用） |
| 4 | 源码快照可追溯 | `scripts/source_snapshot.py` → `docs/audits/round-03/source-snapshot.json`（36 改 + 52 新增，逐文件 SHA256） |
| 5 | **C1 过期执行者越权写入** | 确认存在 → 业务写入全部并入事务内令牌校验（`CommitFaceScan`） |
| 6 | **C2 重试不幂等** | 确认存在 → `vec_hash` + 部分唯一索引，文件名变化不再绕过去重 |
| 7 | **C3 挂载身份** | 确认存在（更严重：录像会写进系统盘）→ 设备号校验 + recorder 拒绝开段 |
| 8 | C4 调度公平性 | 现有实现正确，补 4 个用例证明「永久观看者不会饿死队列」 |
| 9 | D1 模型完整指纹 | 加载时流式 SHA256（1 MB 缓冲），缓存于 `Engine`，状态接口暴露短哈希 |
| 10 | D2 特征兼容 | 指纹变化时旧向量隔离而非删除，`KnownFaces` 只匹配当前指纹；人物库与标注不动 |
| 11 | E 人脸文件对账 | 只读 dry-run，覆盖 `faces` 与 `face_candidates` 两个引用来源，无删除入口 |
| 12 | 浏览器 E2E | Playwright + chromium 驱动真实容器，17/17 通过 |
| 13 | 发布资产（本地候选） | 二进制 `v0.36.0-rc1` + sha256 + 镜像 digest，未打标签未推送 |

### 1.2 本轮发现并修复的缺陷

| ID | 级别 | 一句话 |
|---|---|---|
| KJ-R03-001 | P0 | 生产 SSH 口令曾在公开仓库历史中，轮换未确认（**未闭环**） |
| KJ-R03-002 | P0 | 租约过期的执行者仍可写候选、删旧候选、改事件状态 |
| KJ-R03-003 | P0 | 录像目录没有挂载身份校验，卷卸载后录像会写进系统盘 |
| KJ-R03-004 | P1 | 重试换文件名让 `(event_id, thumb_path)` 唯一索引失去幂等作用 |
| KJ-R03-005 | P1 | 模型身份只有名称，换同名文件后旧特征静默参与匹配 |
| KJ-R03-006 | P2 | 状态接口把「空闲」显示成「后台未运行」 |
| KJ-R03-007 | P2 | 回扫失败时用户只看到英文错误码 `scan_failed` |
| KJ-R03-008 | P2 | 没有人脸文件对账能力 |
| KJ-R03-009 | P2 | 5 个维护脚本用 `echo` 把口令喂给 `sudo -S`，主机上 `ps` 可见 |
| KJ-R03-010 | P3 | 约 170 个探针脚本硬编码内网地址（未处理，记债） |

其中 KJ-R03-006 / 007 是**浏览器 E2E 发现的**，不是读代码想出来的——这是本轮补 E2E 的直接收益。

### 1.3 发布结论

**NO-GO（待验证）**，分阶段结论见 §13.2。代码层两条 P0 已修复并有回归测试；阻塞在凭据轮换、源码提交、真机对照与带载数据这四件事上，其中只有第一件必须由用户完成。

### 1.4 没做的事（明确声明，不含糊）

- 真实摄像头、真实模型、真机回扫：**未执行**（环境中没有任何 `.onnx`，也没有摄像头）。
- 2 小时 / 24 小时长跑：**未执行**；只有 30 分钟空闲基线。
- 配对带载性能（首帧 P95、AI 延迟 P95）：**未测量**，因此不能声称 ≤10% 达标。
- 生产 A/B 对照、灰度部署、生产回滚：**BLOCKED**（未获授权，且凭据事故未闭环）。
- 线上 CI：**未触发**；只有本地等价执行。

---

## 2. 安全事故闭环

### 2.1 事件定性

Round 02 的凭据扫描发现 `scripts/_sftp_speed.py` 硬编码了生产主机、用户名与 SSH 口令，该文件从仓库**第一个提交**起就存在，且仓库可匿名访问。因此本轮按「已泄露」处理，不再假设「内网所以没事」。

本轮没有连接生产主机，没有尝试用旧口令登录（避免触发锁定），也没有把口令写进任何文档、日志或命令参数。

### 2.2 已完成

| 项 | 状态 | 证据 |
|---|---|---|
| 工作树清除 | 完成 | `scripts/_sftp_speed.py` 改为读 `KANJIA_HOST` / `KANJIA_USER` / `KANJIA_SSH_PASS`，缺值直接退出 |
| 同类模式清除 | 完成 | 5 个脚本的 `echo … \| sudo -S` 改为 SSH 通道 stdin（`scripts/_ssh.py`），口令不再出现在远端命令行 |
| 扫描工具化 | 完成 | `scripts/check_secrets.py`，规则 8 条 + 建议规则 1 条 + 私网地址建议项 |
| 白名单机制 | 完成 | `scripts/secrets-allow.txt`，格式 `路径:规则`，只登记已复核的测试假值（当前 4 条） |
| CI 门禁 | 完成 | `.github/workflows/ci.yml` 增加 `credential scan` 步骤，失败即构建失败 |
| 提交前门禁 | 完成 | `.githooks/pre-commit` 扫暂存区；缺 python 时明确失败而不是放行 |
| 安全策略文档 | 完成 | `SECURITY.md`：报告渠道、支持范围、凭据规则、扫描边界、历史处置顺序、部署建议 |

### 2.3 扫描结果

| 范围 | 结果 |
|---|---|
| 工作树（含未跟踪未忽略文件） | 708 个文件，**0 命中** |
| 暂存区 | 0 命中（当前无暂存内容） |
| 历史（74 个提交） | **2 命中**：`8bfe7bc`（首个提交）与 `911524e`，规则 `assigned-secret` |
| `--strict`（含建议项） | 220 条：私网地址与 `echo \| sudo -S` 变量形式，无凭据 |

历史命中的处理：**先轮换，再决定是否重写历史**。重写会改变所有 commit id，影响 fork、旧克隆与已发布资产，需要单独授权；且不能指望第三方副本自动消失。

### 2.4 仍需所有者执行（本轮无法代做）

1. 轮换该账号口令，并检查其他系统是否复用。
2. 核实 SSH 是否公网可达、有无端口转发与防火墙例外。
3. 检查异常登录、`authorized_keys`、新增账户、计划任务、异常进程与容器。
4. 改用 SSH 密钥认证，验证新凭据能正常登录且有 sudo 权限（避免把自己锁在外面）。
5. 如发现入侵迹象，停止常规部署，转事故调查。

用户只需回复「已轮换」即可，不需要把新口令写进对话。

### 2.5 残余风险

- 历史里的旧口令在轮换前始终有效，**这是唯一一条阻断发布的 P0**。
- 扫描器是形状匹配，不能证明「没有秘密」；不扫二进制、模型权重与 `runs/`。
- 约 170 个探针脚本仍硬编码内网地址（KJ-R03-010），属于拓扑泄露而非凭据泄露，本轮只登记未清理。

---

## 3. 源码版本

### 3.1 起止状态

| 项 | 值 |
|---|---|
| 起始 HEAD | `f9911afc9cafde922de1ed95abf6ecde03f3b1d3` |
| 结束 HEAD | `f9911afc9cafde922de1ed95abf6ecde03f3b1d3`（本轮**未提交**） |
| `git describe` | `v0.35.1-dirty` |
| 分支 | `main` |
| 已跟踪修改 | 36 个文件，+2068 / −285 |
| 未跟踪文件 | 52 个（新增测试、脚本、文档、审计数据） |
| `git diff --check` | 无空白错误（stderr 仅有仓库既存的 CRLF 警告） |
| 构建身份 | 二进制与镜像均为 `v0.36.0-rc1 (f9911af) linux/amd64 go1.26.12` |

### 3.2 快照清单

`docs/audits/round-03/source-snapshot.json` 记录每个修改与新增文件的 SHA256、字节数、diffstat 尾部，以及一句话说明「这是工作树快照，不是 commit」。

**没有本地提交**：本轮未获得提交授权。按提示词要求，此时不伪称有 commit，也不擅自提交。

### 3.3 与原实施计划的差异

| 计划项 | 原方案 | 本轮实际 |
|---|---|---|
| T5 模型身份 | 前 1 MB SHA256 | 完整文件流式 SHA256（提示词 §D1 否决了前缀方案） |
| T3 性能 | 单场景测量 | 配对场景（A0/A1、B0/B1、C0/C1、D0/D1），但**未执行** |
| T6 对账 | 只查 `face_candidates.thumb_path` | 覆盖 `faces` + `face_candidates` 两个引用来源 |

---

## 4. 外部复审问题逐项回复

判定口径：**确认缺陷**（本轮确认存在并修复）、**已解决**（Round 02 已修，本轮补证据）、**仍需验证**、**不适用**。

### 4.1 §C1 claim token 是否保护完整业务写入

**判定：确认缺陷（P0），本轮已修复。**

修复前 `internal/runtime/face_scan.go` 的 `scanEvent` 按顺序做四件事，全部发生在任何令牌校验之前：

1. `saveFaceThumbGen(...)` 写缩略图文件；
2. `r.storeCandidateID(...)` 插入候选行；
3. `r.st.DeleteFaceCandidatesForEventExcept(...)` 删除旧候选；
4. `r.setFaceStatus(...)` 写事件结论。

只有最后的 `FinishFaceScanTask` / `FinishFaceScanFailure` 带令牌。也就是说：执行者 A 认领后挂起 → 租约过期 → B 重新认领并完成 → A 醒来，A 仍然会把候选、文件和 `face_status` 全部改掉，只是队列行写不进去。复审的判断是对的。

修复方式：把 4 步合并成一次事务提交 `Store.CommitFaceScan`，事务第一件事是

```sql
SELECT state, claim_token FROM face_scan_tasks WHERE event_id = ?
```

行不存在、`state != 'running'` 或令牌不匹配 → 返回 `ErrFaceScanClaimLost`，整个事务回滚，什么都没写。文件写入在事务之前，失败时由 `commitScanPass` 删掉本次写出的文件——过期执行者在磁盘上也不留痕迹。

测试：
- `internal/store/face_scan_commit_test.go:TestStaleExecutorCannotCommitBusinessWrites`（A 挂起 → 恢复 → B 完成 → A 提交被拒；已有行保留，`face_status` 为空；B 再提交成功）
- `internal/runtime/face_scan_commit_test.go:TestStalePassLeavesNoFilesOrRows`（过期 pass 之后缩略图文件不存在、无候选、`face_status` 为空）

租约续期：**未实现**，也不需要——单次任务的最坏耗时（取帧 + 推理 + 写库）远小于 10 分钟租约，且 `scanEvent` 的取帧带 ctx 超时；如果将来出现超长任务，`RecoverFaceScanTasks` 会把它当作中断重来一次，语义仍然是安全的（幂等见 §6）。

### 4.2 §C2 幂等性是否只是文件名唯一

**判定：确认缺陷（P1），本轮已修复。**

修复前：唯一索引是 `(event_id, thumb_path)`，而每次重试都用新的 generation 文件名（`e12-0-m9x2k.jpg`），所以同一张脸在崩溃重试后会变成两行候选。文件名唯一不等于业务幂等，复审的质疑成立。

修复方式：新增 `vec_hash`（128 位特征向量的 SHA256，截断 16 字节）与部分唯一索引：

```sql
CREATE UNIQUE INDEX idx_face_candidates_event_vec
  ON face_candidates(event_id, vec_hash) WHERE vec_hash <> '';
```

`INSERT OR IGNORE` 被忽略时把该路径记进 `Orphans`，由调用方删除文件——结果是「一张脸一行，多出来的文件被清理」，而不是「两行都留着」。

一个事件有多张脸仍然合法：不同脸的向量不同，`vec_hash` 不同。

测试：`TestRetryWithANewGenerationIsIdempotent`（同向量、新路径 → `inserted=0`、`orphans=[e1-0-gen2.jpg]`、库里仍 1 行）。

### 4.3 §C3 挂载身份是否只看目录存在

**判定：确认缺陷（P0，比复审描述更严重），本轮已修复。**

复审问的是「目录还在但挂载没了会不会误判」。核查后发现更严重的问题：**录像模块本身没有挂载校验**。`internal/recorder/recorder.go` 的 `open()` 直接 `os.MkdirAll`，卷卸载后目录仍在（落在父文件系统上），于是按摄像头/日期建目录、把整天的视频写进宿主机系统盘，直到盘满。分类器同样只看 `os.Stat` 是否成功，把「卷没挂上」判成「录像被删」，于是把事件永久放弃。

修复分三层：

1. **身份**：`storage_guard.go` 在启动时记住录像根目录的 `st_dev`，`checkStorageRoot` 在每次开新分段前比对；设备号变了就拒绝开段（`recorder: refusing to open a segment: …`）。用设备号而不是 inode，因为 overlayfs 会复用 inode，设备才是「同一个文件系统」的可靠信号。
2. **分类**：`scanEnv.Moved` 为真时映射为 `mount_missing`（blocked，不终态，30 分钟后重试），排在所有文件名字符串匹配之前。
3. **自愈**：`scanEvent` 一旦成功解码出一帧，就调用 `rememberStorageRoot()` 更新记录——解码成功本身就证明卷在正确的位置，重新挂载后告警自动消失。

测试：`TestStorageMoveIsDetectedByDevice`、`TestRootCheckBlocksASegmentOnAnotherDisk`（断言根目录仍为空）、`TestMovedVolumeClassifiesAsMountMissing`。

`mtime` 的角色：只用于区分「分段还在写」与「文件已损坏」（`moov atom not found` + mtime 在 5 分钟内 → `segment_pending`），不作为永久失败的判据。

### 4.4 §C4 后台任务调度

**判定：现有实现正确，本轮补证据（另有 1 条显示缺陷，见 KJ-R03-006）。**

| 要求 | 实现 | 证据 |
|---|---|---|
| 启动恢复 | `faceWorkerLoop` 第一件事 `faceWorkerRecover`（Recover + PruneOrphan） | `TestInterruptedTaskResumesOnce` |
| 退避到期自动推进 | `faceWorkerWait` 取 `MIN(next_try_ms)`，clamp 到 [2 s, 5 min] | `TestWorkerDrainsQueueWithoutAClient` |
| 暂停/继续/取消 | `PauseFaceScan` / `ResumeFaceScan`（继续会 kick）/ 客户端断开走 `ReleaseFaceScanTask` | `TestWorkerPausesAndResumes`、`TestFaceScanPauseResumeRoundTrips`、E2E |
| 范围隔离 | 认领只取窗口内 `type='person'` 的事件；`enqueue` 的 SQL 带 `end_ms >= fromMS` | `TestEnqueueRespectsTheWindow` |
| 有界并发 | `scanMu.TryLock()` + 每批 3 个 + 间隔 2 s | 代码 |
| 观看者公平性 | `liveBusy()` 为真时让路，但 `scanMaxDefer`(10 min) 后强制推进 | `TestAPersistentViewerCannotStarveTheQueue` |
| 负载降低后恢复 | 下一 tick（`liveBusy` 为假）立即执行 | `TestWorkerResumesWhenTheViewerLeaves` |

「永久打开实时页面」不会让回扫永久停摆：10 分钟封顶后照样干活。这是复审 §C4 特别提醒的那条，已有专门用例。

### 4.5 §D1 / §D2 模型身份

**判定：确认缺陷（P1），本轮已实现。**

见 §7。

### 4.6 §E 文件对账

**判定：能力缺失，本轮已实现（只读）。**

见 §8。

---

## 5. 后台任务架构

### 5.1 状态机

```
                    ┌─────────────┐
  enqueue ─────────▶│   pending   │◀──────────────┐
                    └──────┬──────┘               │
                           │ claim（写 token）    │ ReleaseFaceScanTask
                           ▼                      │（取消 / 进程优雅退出）
                    ┌─────────────┐               │
                    │   running   │───────────────┘
                    └──┬───────┬──┘
        Finish（成功）  │       │  FinishFailure
                       ▼       ▼
                  ┌────────┐  ┌──────────────────────────┐
                  │  done  │  │ pending（retry + 退避）  │
                  └────────┘  │ failed（终态）           │
                              └──────────────────────────┘
```

四个状态 `pending / running / done / failed`，另有 `last_reason` 记录原因（12 个码）。没有引入第五个状态——复审允许「四状态 + 原因字段」，这样旧版本的 UI 与查询都不受影响。

### 5.2 认领与租约

- 认领：`SELECT … WHERE state='pending' AND next_try_ms<=? ORDER BY next_try_ms, event_id LIMIT 1` 与 `UPDATE … SET state='running', claim_token=?` 在同一个写事务里完成，返回令牌。
- 令牌：crypto/rand 8 字节 hex，每次认领重新生成。
- 租约：10 分钟。`RecoverFaceScanTasks` 把 `running` 且 `claimed_ms` 超期的行改回 `pending`，清空令牌，原因记 `interrupted`。
- 双进程安全：认领是「先选后改」但整体在一个事务内，且 `UPDATE` 带 `state='pending'` 条件——两个进程同时选到同一行时，只有一个 `UPDATE` 影响 1 行。`TestClaimIsExclusiveUnderConcurrency`（8 goroutine × 60 事件）验证无重复认领。

### 5.3 重试与退避

| 执行次数 | 间隔 |
|---|---|
| 第 1 次失败后 | 2 分钟 |
| 第 2 次失败后 | 15 分钟 |
| 第 3 次失败后 | 1 小时 |
| 第 4 次失败 | 终态 `failed` |

`scanMaxAttempts = 4` 是**执行次数**，不是重试次数。Round 02 的 `scanMaxAttempts=3` 让 1 小时这一档永远走不到（第 3 次就终态），复审指出的「语义矛盾」确实存在，已改。

环境阻塞（`mount_missing` / `permission`）单独处理：固定 30 分钟后再试，**永不进入终态**——卷没挂上不是录像的错。

### 5.4 取消

客户端断开或服务退出时 `ReleaseFaceScanTask`：状态回 `pending`，`attempts - 1`（不算一次失败），令牌清空。进程优雅退出走 `stop()` → cancel ctx → worker 循环返回 → `wg.Wait()`。

### 5.5 队列清理

- 事件删除时 `DeleteEvent` 同事务删掉对应任务行（否则留下永远无法认领的僵尸行）。
- `PruneOrphanFaceScanTasks` 在启动与每小时恢复时清理「任务存在但事件已不在」的行。
- `done` 行保留（用于统计与「上次动作」显示），不自动删除；体量由事件保留策略间接控制。

### 5.6 用户不再点击页面时，任务是否继续执行

**是。** 三条独立证据：

1. **代码**：`Runtime.Start()` 末尾 `r.startFaceWorker()`，`faceWorkerLoop` 是常驻 goroutine，`select` 在 `ctx.Done()` / `scanKick` / `time.After(wait)` 上等待，与任何 HTTP 请求无关。
2. **测试**：`TestWorkerDrainsQueueWithoutAClient` 全程不调用任何 HTTP 接口，只 enqueue + kick，断言队列从 `pending` 变 `done` 且 `Processed == 1`。
3. **运行时**：30 分钟 soak 中每 30 秒采样一次 `/api/faces/status`，`worker.loop` 全程为 `true`（见 §11.1），期间没有任何人打开页面。

同时保留「点一下也会立刻开始」：`ScanNativeFaces` 结束时 `kickFaceWorker()`，不需要等下一个到期时间。

---

## 6. 数据一致性与幂等性

### 6.1 十条故障注入场景（本轮结果）

| # | 场景 | 期望 | 结果 | 证据 |
|---|---|---|---|---|
| 1 | 缩略图写成功、DB 插入失败 | 无「行指向半个 jpg」 | 通过：临时文件 + rename + 失败删除 | `saveFaceThumbGen`、`TestStalePassLeavesNoFilesOrRows` |
| 2 | 首候选成功、后续失败 | 成功的留下 | 通过 | `scanEvent` 循环 |
| 3 | 候选入库成功、任务状态更新失败 | 重跑不产生重复业务记录 | **本轮修好**：同向量第二次插入被 `vec_hash` 索引拒绝，多余文件进 `Orphans` 并被删除 | `TestRetryWithANewGenerationIsIdempotent` |
| 4 | 取帧成功、推理失败 | 不写成 `no_face`/`done` | 通过 | `TestFailedInferenceIsNotDone` |
| 5 | 部分抽帧成功 | 用成功的帧，计数只算成功 | 通过 | `sampleFrames` |
| 6 | 特征提取失败 | 该候选 rejected，不影响其它 | 通过 | `scanEvent` |
| 7 | 处理途中进程退出 | 重启后回收并完成一次 | 通过 | `TestInterruptedTaskResumesOnce` |
| 8 | 完成前用户人工标注 | 标注行与已命名候选不被清理 | 通过：清理语句带 `person_id=0` 与 `NOT IN face_labels` | `TestCommitKeepsNamedAndLabelledRows` |
| 9 | 重试时 generation 不同 | 文件名不冲突且业务不重复 | **本轮修好** | 同 #3 |
| 10 | 文件系统与 DB 不一致 | 可识别孤儿与缺失引用 | 通过：对账工具（只读） | `TestFaceFilesReconcileSeparatesOrphansFromMissing` |

### 6.2 过期执行者的「有效业务提交」证明

要证明的不是「最终状态更新失败」，而是「A 什么都没改」。测试断言了四件事：

1. A 的 `CommitFaceScan` 返回 `ErrFaceScanClaimLost`；
2. 结果结构体里的计数全为 0（没有声称插入）；
3. 事件原有候选行仍在，`face_status` 仍为空；
4. 磁盘上 A 写的文件被删除。

第 4 条容易被忽略：文件写在事务外，如果只回滚数据库，磁盘上会留下一个没人引用的 jpg。`commitScanPass` 在任何错误下都清理 `newPaths`。

### 6.3 幂等的边界

幂等键是 `(event_id, vec_hash)`，不是「一次扫描只允许一行」。同一事件里两个不同的人 → 两个不同向量 → 两行，正确。

已知限制：向量由模型产生，模型换了以后同一张脸的向量会变，`vec_hash` 不同 → 会被当成新候选。这正是 §7 要解决的问题（旧特征隔离），但**同一次升级前后**的重复候选仍可能出现——因为旧候选是在旧模型下生成的。当前策略是：模型指纹变化时，旧向量隔离、不再参与匹配，但候选表不批量删除（删除会丢历史）。这一点写进发布说明的限制里。

---

## 7. 模型身份管理

### 7.1 问题

`(*face.Engine).ModelName()` 只返回 `arcface-r50` 或 `sface-128`——它描述的是向量宽度，不是文件身份。换一个同样输出 512 维的模型文件，名字不变、`faces.model` 不变，于是新旧向量混在同一个匹配空间里比较，相似度没有意义却不会报错。

### 7.2 实现

| 环节 | 做法 |
|---|---|
| 计算时机 | `face.New()` 加载模型后立刻计算，每次进程只算一次 |
| 算法 | `sha256` + `io.CopyBuffer`，1 MB 缓冲，流式读，不把 200 MB 模型读进内存 |
| 缓存 | `Engine.recID / detID`（`ModelIdentity`），推理路径不重复计算 |
| 对外 | `GET /api/faces/status` 返回 `model_fp`（完整）、`model_fp_short`（前 12 位）、`model_fp_state`（ok/changed/unknown）、`faces_quarantined` |
| 文件大小/mtime | 只作为诊断字段随身份一起返回，不参与判断 |

### 7.3 兼容策略

| 情形 | 行为 |
|---|---|
| 首次升级（库里无指纹） | `AdoptLegacyFaces`：把现有 `faces.model_fp=''` 的行填成当前指纹（只填空值，永不覆盖），状态记 `ok` |
| 指纹未变 | 只更新内存缓存，不做任何写 |
| 指纹变化 | 状态记 `changed`，`note` 写「模型文件内容已变，旧特征已隔离」，`KnownFaces` 只返回当前指纹的向量；旧行**保留**，`FaceModelSplit` 报出 `total/usable/quarantined` |
| 模型读不到（权限/损坏） | 身份为 `unknown`，不阻断启动；匹配退回「按名称」的旧行为，并在状态里显示 unknown |
| 想重新启用旧特征 | 管理员显式执行 `POST /api/faces/rebuild`（重建人物库特征），不自动做 |

**没有把 `faces.model` 直接换成哈希**：那会让整个人物库失配，等于强制重建。新增一列 `model_fp` 而不是改主键，就是为了让「升级」和「重建」两件事分开。

### 7.4 测试

- `TestIdentitySeparatesSameSizeDifferentTail`：同大小、前 1 MB 相同、尾部不同 → 哈希不同（直接否掉「前缀哈希」方案）。
- `TestIdentityIgnoresModTime`：只改 mtime，哈希不变。
- `TestHashFileStreamsLargeInput`：3 MB 文件流式读取正确。
- `TestChangedModelQuarantinesInsteadOfMixing`：两个指纹的向量共存时，`KnownFaces` 只看到 1 条，`FaceModelSplit` 报 2/1/1，`ListFaces` 仍是 2 行、人物仍是 1 个。
- `TestLegacyVectorsAreAdoptedOnce`：只填一次空指纹，第二次换哈希不覆盖。

### 7.5 未验证

没有真实 `.onnx` 文件，所以「真实模型替换」只在单元测试层面验证（用两个字节流模拟）。真实场景需要一次有模型的演练，列入 Round 04。

---

## 8. 文件对账

### 8.1 引用来源

| 来源 | 为什么必须算 |
|---|---|
| `face_candidates.thumb_path` | 候选缩略图 |
| `faces.thumb_path` | 已录入人脸的缩略图——只查候选表会把它判成孤儿 |

### 8.2 报告字段

`dry_run, scanned, referenced, orphans, missing, temp, escaped, refs, truncated, took_ms, at_ms, sample_orphans[], sample_missing[]`

- `orphans`：磁盘上有、没有任何行引用。
- `missing`：行引用了、磁盘上没有（样本形如 `candidate:41`，只给行号不给路径）。
- `temp`：`.tmp` 文件——正在写入的临时文件，不算垃圾。
- `escaped`：解析后跑出 `data/faces` 的符号链接，不跟随。
- `truncated`：超过 20 万文件上限后截断（防止拖垮主机）。

### 8.3 约束

| 要求 | 实现 |
|---|---|
| 只读 | 没有删除入口；`dry_run:false` 直接 400 `read_only` |
| 鉴权 | `requireAuth` + `requireAdmin`（viewer 403） |
| 资源限制 | 20 万文件上限、2 分钟 ctx 超时 |
| 可取消 | 每个目录项检查 `ctx.Err()` |
| 不泄露 | 样本只给 basename 与行号，不给绝对路径 |
| 并发安全 | 扫描期间新产生的 `.tmp` 归入 `temp`，不会被误判为孤儿 |

### 8.4 测试

- `TestFaceFilesReconcileSeparatesOrphansFromMissing`（孤儿/缺失/临时各 1）
- `TestFaceFilesReconcileWithoutADirectory`（目录不存在 → 全部缺失，不报错）
- `TestFaceFilesReconcileHonoursCancel`
- `TestFaceFilesReconcileIsAdminOnlyAndReadOnly`（admin 200、viewer 403、`dry_run:false` 400）

---

## 9. A/B 真机对照

**状态：BLOCKED。** 未执行，原因是前置条件未满足：

1. 凭据事故未闭环（§2）——在轮换确认前不连接生产主机；
2. 未获得生产快照授权；
3. 环境中没有模型文件与摄像头。

因此本节**没有任何对比数据**，`docs/audits/round-03/compare.csv` 只有表头与 `N/A` 说明。不做任何推测性填写。

执行前置条件与步骤（供获得授权后直接照做）：

```bash
# 1) 一致性快照（在主机上，用 SQLite 自带机制，不 cp 正在写的库）
sqlite3 data/kanjia.db "VACUUM INTO '/tmp/r03-snapshot.db'"
sqlite3 /tmp/r03-snapshot.db "PRAGMA integrity_check"

# 2) 只读挂载录像 + 两个独立容器（各自可写 DB）
docker run -d --name r03-old -v /tmp/r03-snapshot.db:/data/kanjia.db:ro \
  -v /vol5/1000/kanjia/data/recordings:/data/recordings:ro kanjia:v0.35.1
docker run -d --name r03-new -v /tmp/r03-snapshot.db:/data/kanjia.db \
  -v /vol5/1000/kanjia/data/recordings:/data/recordings:ro kanjia:v0.36.0-rc1

# 3) 关闭取流、米家登录、通知、MQTT、归档、保留任务（配置里逐项置空）
```

对比口径与指标见 `docs/plans/ROUND-03-IMPLEMENTATION.md` §T2，本报告不重复。

---

## 10. 性能报告

### 10.1 配对场景

**状态：NOT RUN。** 没有摄像头、没有真实负载，四个配对场景（A0/A1、B0/B1、C0/C1、D0/D1）都无法构造。`benchmark.csv` 只登记「未执行」及原因。

因此：**首帧 P95 劣化 ≤10%、实时 AI 延迟 P95 劣化 ≤10%、不产生额外录像缺口**这三条指标本轮**未验证**，不能声称达标。

### 10.2 数据库队列性能（可测部分）

来自 `internal/store/face_scan_queue_scale_test.go`（Round 02 建立，本轮随全量测试重跑）：

| 事件数 | 入队 | 认领+完成（200 次） | 单次认领 | 状态查询 | 下次到期 |
|---|---|---|---|---|---|
| 1,000 | 4 ms | 56 ms | 0.28 ms | 1.0 ms | 42 µs |
| 10,000 | 34 ms | 56 ms | 0.28 ms | 8.2 ms | 38 µs |
| 100,000 | 130 ms | 69 ms | 0.34 ms | 35.2 ms | 48 µs |

索引为 `idx_face_scan_tasks_state_due(state, next_try_ms, event_id)`，查询计划确认是索引 seek，无 `TEMP B-TREE`。

**这只是数据库队列的吞吐，不是回扫吞吐。** 一次真实回扫的耗时由取帧（ffmpeg）+ 推理（ONNX）决定，与上面的数字无关。把两者混为一谈是最容易犯的错，所以单列一节。

### 10.3 空闲资源基线

见 §11.1（30 分钟 soak）。

---

## 11. 长跑与生产灰度

### 11.1 30 分钟空闲基线

| 项 | 值 |
|---|---|
| 镜像 | `kanjia:v0.36.0-rc1`（同源码） |
| 窗口 | 2026-12-09 12:27:38Z → 12:57:22Z，**1784 s**（计划 1800 s，判定 COMPLETE） |
| 样本 | 58 个，间隔中位数 31 s、最大 32 s，缺失 0 |
| 摄像头 / 模型 | 无（空闲基线，`/api/faces/status` 可用） |
| 重启 | 0 次（`uptime_s` 单调 23 → 1815） |
| 健康 | 58/58 `ok` |
| `worker.loop` | 58/58 `true`（无人打开页面） |
| 队列 | `pending` / `done` 全程 0（没有事件，符合预期） |
| CPU | 平均 0.14%，最大 3.97% |
| RSS | 平均 34.2 MiB，最小 17.6，最大 146.7，末次 22.4 |
| PID | 14 → 16（启动期一次性增长后稳定） |

RSS 峰值 146.7 MiB 出现在启动后的前几分钟（模型/路由/前端资源加载），随后回落到 22 MiB 并在剩余 25 分钟里稳定；末值低于均值说明是短时峰值而不是持续增长。**这不足以证明没有泄漏**——空闲 30 分钟无法区分「稳态」和「慢增长」，泄漏判断要靠带载 2 h/24 h，而那两项没有跑。

聚合值由 `scripts/soak_summary.py` 从原始 CSV 生成，不做手工填写：`docs/audits/round-03/soak-summary.csv`。

**2 小时并发与 24 小时稳定性：NOT RUN。** 没有摄像头与模型，跑再久也只是重复这个空闲基线；用空闲数据冒充带载长跑是不允许的。

### 11.2 生产灰度

**状态：BLOCKED。** 未提交部署方案，未执行。前置条件：凭据轮换确认 + 生产授权 + 维护窗口。

方案要素（获得授权后补齐）：当前镜像与版本、候选镜像与源码身份、一致性备份、磁盘余量、摄像头与录像任务影响、升级步骤、中止条件、回滚步骤、升级期间新增录像与事件的处理方式。

### 11.3 遗留容器与镜像

Round 02 只读审计记录：主机上约 230 个未打标签的 kanjia 层（统计体积约 135 GB）、一个遗留调试容器。本轮**未做任何清理**：135 GB 是统计值，不是确认可回收空间；共享层、构建缓存、仍被引用的镜像需要逐个判定。清理需要授权与范围限制，禁止无差别 `prune`。

---

## 12. CI 与全量测试

### 12.1 命令与结果

| # | 命令 | 退出码 | 结果 |
|---|---|---|---|
| 1 | `python3 scripts/check_encoding.py` | 0 | 693 files scanned, 0 with problems |
| 2 | `python3 scripts/check_secrets.py` | 0 | 721 files scanned, no findings |
| 3 | `python3 scripts/check_secrets.py --history` | 1 | 2 命中（已知泄露，符合预期） |
| 4 | `python3 scripts/check_secrets.py --strict` | 1 | 220 条建议项（私网地址/变量形式 sudo） |
| 5 | `CGO_ENABLED=1 go build ./...` | 0 | ok |
| 6 | `go vet ./...` | 0 | ok |
| 7 | `go test -count=1 ./...` | 0 | 全部包 ok |
| 8 | `go test -count=1 -v ./...` 计数 | 0 | **529 PASS / 0 FAIL / 4 SKIP** |
| 9 | `go test -race ./internal/{store,runtime,httpapi,hub}/` | 0 | store 115.5s、runtime 21.6s、httpapi 49.9s、hub 2.0s，无 DATA RACE |
| 10 | `govulncheck ./...` | 0 | No vulnerabilities found. |
| 11 | `go test -run TestFrameAt ./internal/runtime/`（装 ffmpeg 5.1.9） | 0 | 4/4 PASS |
| 12 | `python3 scripts/check_js_syntax.py`（宿主 node 24） | 0 | 20 files checked, 0 with problems |
| 13 | `python3 runs/r03/e2e_faces.py`（Playwright + chromium） | 0 | **17/17** |
| 14 | `docker build … -t kanjia:v0.36.0-rc1` + `-version` + 启动冒烟 | 0 | `kanjia v0.36.0-rc1 (f9911af)`，`running healthy`，服务端返回的 settings.js 含 `fScanPause` |
| 15 | 二进制构建 + sha256 | 0 | `v0.36.0-rc1`，20,667,344 B，`f51c42cb…` |
| 16 | `bash scripts/gate.sh` | 0 | fail=0，skip=3（node/ffmpeg/docker 分开跑） |

4 个 SKIP 全部是 `TestFrameAt*`（golang 镜像里没有 ffmpeg）；装 ffmpeg 后 4/4 通过——这一点单独列出来，是因为「跳过」和「通过」必须分开记。

### 12.2 浏览器 E2E 覆盖

| 检查 | 结果 |
|---|---|
| 表单登录 | PASS |
| 设置页人脸分区渲染 | PASS |
| 队列行文本 | PASS（`后台空闲 · 待处理 0`） |
| 状态接口与页面一致 | PASS（`worker.loop=true`） |
| 暂停按钮改变标签 | PASS（`暂停回扫 → 继续回扫`） |
| 服务端确认 paused | PASS |
| 刷新后状态保持 | PASS |
| 继续回扫清除 paused | PASS |
| 回扫按钮给出可读反馈 | PASS（`人脸识别在设置里是关闭的`） |
| CSP report-only 无违规 | PASS |
| 无未捕获 JS 错误 | PASS |
| 对账 dry-run | PASS（200，`dry_run:true`） |
| 对账拒绝删除 | PASS（400 `read_only`） |

E2E 第一次运行失败了两处，都是产品问题而不是测试问题：`后台未运行`（KJ-R03-006）与 `scan_failed`（KJ-R03-007）。已修复并复跑通过。

### 12.3 未执行

- 线上 GitHub Actions：无法触发，只有 `scripts/gate.sh` 本地等价执行。**不声称线上通过。**
- 真实模型推理、真实摄像头取流、Android/TV 客户端构建：未执行。

### 12.4 工具固化

| 脚本 | 用途 |
|---|---|
| `scripts/gate.sh` | 本地等价 CI，逐步骤记退出码，缺工具记 SKIP 不记 PASS |
| `scripts/check_secrets.py` | 凭据扫描（工作树/暂存/历史） |
| `scripts/check_encoding.py` | 编码门禁（既有） |
| `scripts/check_js_syntax.py` | 前端语法（既有，缺 node 时退出 2） |
| `scripts/source_snapshot.py` | 源码快照清单 |
| `runs/r03/e2e_faces.py` | 浏览器 E2E |
| `runs/r03/soak.py` | 长跑采样（写入原始 CSV） |
| `scripts/soak_summary.py` | 把采样 CSV 聚合成一行摘要，样本不足时判 INCOMPLETE |

`runs/` 不进仓库（`.gitignore`），所以这些脚本若要长期保留，应在 Round 04 迁到 `scripts/` 并加 CI 入口——本轮保持原样以免动到未提交的工作。

---

## 13. 发布门禁

### 13.1 门禁表

完整机器可读版本：`docs/audits/round-03/release-gates.json`。摘要：

| # | 门禁 | 判定 |
|---|---|---|
| 1 | 已确认 P0 全部修复 | **FAIL**（代码 P0 已修，凭据 P0 未闭环） |
| 2 | 任务生命周期专项 | PASS |
| 3 | 候选一致性专项 | PASS |
| 4 | 全量测试 | PASS（529/0/4） |
| 5 | race | PASS |
| 6 | 编码门禁 | PASS |
| 7 | govulncheck | PASS |
| 8 | 镜像来自明确源码快照 | **PARTIAL**（工作树非 commit） |
| 9 | 无摄像头最小启动 | PASS |
| 10 | 真实媒体端到端 | **PARTIAL**（合成 4/4，真机未跑） |
| 11 | 升级演练 | PASS（隔离） |
| 12 | 回滚演练 | PASS（隔离） |
| 13 | 标注与历史无丢失 | PASS |
| 14 | 实时链路资源保护 | **BLOCKED** |
| 15 | 长跑 30min/2h/24h | **PARTIAL**（30min 完成） |
| 16 | 发布说明一致 | PASS |
| 17 | 发布资产 | **PARTIAL**（本地候选已出，未打标签） |
| 18 | 线上 CI | **NOT RUN** |
| 19 | 仓库无有效凭据 | **FAIL** |
| 20 | 源码快照可唯一识别 | **FAIL** |
| 21 | 凭据事故闭环 | **BLOCKED** |
| 22 | 业务幂等性 | PASS |
| 23 | 模型身份与兼容 | **PARTIAL** |
| 24 | 浏览器 E2E | PASS |
| 25 | 客户端兼容 | **PARTIAL** |
| 26 | 真机 A/B | **BLOCKED** |
| 27 | 配对性能 | **NOT RUN** |
| 28 | 凭据扫描门禁 | PASS |

### 13.2 分阶段结论

| 问题 | 结论 |
|---|---|
| 1. 本地代码与测试是否通过 | **是**（529 PASS / 0 FAIL / 4 SKIP→装 ffmpeg 后通过；race 干净；govulncheck 干净） |
| 2. 是否允许进入隔离候选验证 | **是**（隔离验证不接触生产，风险可控） |
| 3. 是否具备生产灰度技术条件 | **否**（凭据未轮换；真机数据缺失） |
| 4. 是否具备正式公开发布技术条件 | **否**（门禁 1/8/19/20 FAIL，14/21/26 BLOCKED） |
| 5. 是否实际获得相关操作授权 | **否**（未获提交、推送、标签、部署授权） |

### 13.3 最终判定：**NO-GO**

阻塞项按优先级：

1. **生产口令轮换**（门禁 19/21）——只能由所有者执行。在此之前其余发布动作没有意义。
2. **源码提交**（门禁 8/20）——发布资产必须来自 commit。需要一次明确的「允许本地提交」授权。
3. **真机 A/B + 配对性能**（门禁 10/14/26/27）——需要生产授权与维护窗口。
4. **长跑 2h/24h**（门禁 15）——需要真实负载。
5. **线上 CI**（门禁 18）——需要推送权限；本地已等价执行。

即使五项补齐，也只代表「技术上具备发布资格」，不代表获得推送、打标签、正式发布或生产部署的授权。

---

## 14. 技术债务

| ID | 债务 | 风险 | 收益 | 复杂度 | 依赖 |
|---|---|---|---|---|---|
| D1 | 170+ 探针脚本硬编码内网地址 | 中（拓扑泄露） | 中 | 低 | 需要逐个确认是否仍在用 |
| D2 | 前端没有浏览器级自动化测试进 CI | 中（回归不可见） | 高 | 中 | 需要 CI 里有 Playwright 镜像 |
| D3 | 模型身份无真实模型演练 | 中 | 高 | 低 | 需要模型文件 |
| D4 | 队列没有资源配额（只有单实例 + 让路） | 低 | 中 | 高 | 需要带载数据支撑 |
| D5 | `FaceScanQueue` 状态查询在 4 万行时 35 ms | 低 | 低 | 中 | 无 |
| D6 | 生产主机 135 GB 未打标签镜像 | 低（占空间） | 中 | 低 | 需要授权 |
| D7 | 遗留调试容器未清理 | 低 | 低 | 低 | 需要授权 |
| D8 | Android/TV 客户端未验证新字段 | 低（字段只增不改） | 中 | 中 | 需要构建环境 |
| D9 | 模型替换后旧候选不批量清理 | 低 | 低 | 中 | 需要产品决策 |

---

## 15. 下一轮开发建议（Round 04）

前提：本轮已把「回扫可靠性」这条线收口。**不建议**继续在人脸回扫上加功能，除非出现新的实测缺陷。

| 优先级 | 任务 | 验收标准 |
|---|---|---|
| 1 | **米家 MISS/MIoT 会话与媒体管道可靠性** | 断线重连成功率、会话恢复时间、24 小时无人工干预的连续录制；有真实摄像头数据 |
| 2 | **录像与存储可靠性** | 挂载抖动/磁盘满/分段未关闭三类故障注入全通过；录像缺口统计可查；保留策略与归档不互相踩 |
| 3 | **FFmpeg 解码与流共享** | 同一摄像头多消费者只解一次；首帧 P95 有基线；子进程数随订阅数线性而非爆炸 |
| 4 | **带载性能与资源调度** | 完成 §10.1 四个配对场景，给出 P50/P95/P99 与失败率；据此再决定是否需要配额 |
| 5 | **发布工程收尾** | 凭据轮换确认 + 本地提交 + 线上 CI 跑通 + 真机 A/B 完成，然后重新评估 v0.36.0 是否 GO |

不建议在 Round 04 做的事：重写媒体引擎、引入消息队列、把队列改成分布式、给人脸加更多模型。

---

## 附录 A：本轮代码修改清单

新增：

```
internal/store/face_scan_commit.go        事务内令牌校验 + 幂等写入
internal/store/face_model_state.go        模型指纹状态与隔离查询
internal/store/face_file_refs.go          对账用的引用来源
internal/face/identity.go                 模型文件流式 SHA256
internal/runtime/storage_guard.go         录像根目录设备身份
internal/runtime/storage_dev_linux.go     st_dev（linux）
internal/runtime/storage_dev_other.go     st_dev（非 linux 退化为 SameFile）
internal/runtime/face_reconcile.go        只读对账
internal/runtime/face_worker_fairness_test.go  公平性 4 例
internal/httpapi/faces_scan_api_test.go   端点契约与权限 3 例
scripts/check_secrets.py                  凭据扫描
scripts/source_snapshot.py                源码快照
scripts/gate.sh                           本地等价 CI
scripts/_ssh.py                           stdin 传口令的 SSH 辅助
SECURITY.md                               安全策略
.githooks/pre-commit                      提交前扫描
docs/audits/round-03/*.json|csv           机器可读证据
```

修改（要点）：

```
internal/runtime/face_scan.go      scanEvent 改为「构建 → 一次提交」；commitScanPass/commitVerdict
internal/runtime/face_worker.go    loop/running 分离；Deferring/DeferredSinceMS
internal/runtime/face_scan_classify.go  scanEnv.Moved → mount_missing
internal/runtime/face.go           registerFaceModelIdentity；FaceStatus 新字段
internal/runtime/runtime.go        storage 字段；scanTestBusy 测试缝
internal/recorder/recorder.go      Options.RootCheck
internal/store/schema.sql          vec_hash / model_fp / face_model_state
internal/store/store.go            迁移：新列、新索引、旧索引清理
internal/store/persons.go          AddFace/UpdateFaceVec 写 model_fp；KnownFaces 按指纹过滤
internal/httpapi/handlers_face_scan.go  对账端点；错误体 error/code 语义修正
internal/httpapi/router.go         新路由（requireAuth+requireAdmin）
internal/web/dist/assets/js/views/settings.js  队列行文案；loop 判断
.github/workflows/ci.yml           credential scan 步骤
```

## 附录 B：复现命令

```bash
# 门禁（容器内）
docker run --rm -v "$PWD:/src" -w /src \
  -v kanjia-gomod:/go/pkg/mod -v kanjia-gocache:/root/.cache/go-build \
  -e CGO_ENABLED=1 -e GOFLAGS=-mod=mod golang:1.26-bookworm bash scripts/gate.sh

# 浏览器 E2E
docker network create kj-e2e
docker run -d --name kanjia-e2e --network kj-e2e -e KANJIA_INITIAL_PASSWORD=… kanjia:r03
docker run --rm --network kj-e2e -v "$PWD/runs/r03:/e2e" \
  -e PLAYWRIGHT_BROWSERS_PATH=/ms-playwright -e APP=http://kanjia-e2e:8600 -e PW=… \
  mcr.microsoft.com/playwright/python:v1.49.0-jammy \
  sh -c "pip install -q playwright==1.49.0 && python /e2e/e2e_faces.py"
```

## 附录 C：脱敏说明

本报告不含：真实口令、Token、内网地址、主机名、人物姓名、人脸图像或特征向量。容器名与镜像 id 已按 `sha256:…` 前缀给出；对账样本只保留 basename 与行号。
