# Round 01 审计与实施报告 — 人脸回扫可靠性、数据一致性与工程基线

> 审计基准：`f9911af`（tag `v0.35.1`）｜实施日期：2026-12-09｜报告语言：简体中文
> 本文所有结论都有出处：源码行号、测试名、或真机日志摘录。没有跑过的测试，在 §9.4 明确列为"未执行"。
> 涉及部署环境的敏感信息（主机地址、账号口令、人名、人脸图片、特征向量）一律脱敏，占位符见 §14.5。

---

## 一、执行摘要

### 1.1 本轮做了什么

对 `v0.35.1` 的人脸回扫（把历史事件重新读录像、补人脸候选）做了一次端到端审计，确认 **4 个 P0 级缺陷**，并全部修复；同时把回扫从"一次 HTTP 请求里跑一段循环"改造成**持久化任务队列**（新表 `face_scan_tasks`），补齐崩溃恢复、重试退避、永久失败分类、并发互斥与真实进度统计。

一句话概括修的是什么：**旧版回扫会把人脸补扫这件事"假装做完"** —— 它先把"扫过"写进事件表，再去取帧；取不到帧就跳过，而下次回扫看到"扫过"就再也不碰这个事件。于是录像里明明有脸，事件上却永远是空的，且**永远不会再试**。

### 1.2 修复前后对比（行为层面）

| 场景 | v0.35.1 行为 | 本轮之后 |
|---|---|---|
| 取帧失败（挂载点掉了、录像被覆盖） | 事件被标记"已扫"，永久跳过 | 进队列，按 2m / 15m / 1h 退避重试，最多 3 次；超过或判定为永久失败则明确记为 `failed` 并保留原因 |
| 历史事件多于一次列表页 | `ListEvents(limit*4)` 截断，老事件够不着 | 队列一次性覆盖整个窗口，按 `start_ms DESC` 从最近待办开始取，没有列表夹紧 |
| 进程在回扫中被杀 | 事件停在"已扫"，且没有候选 | `running` 带 10 分钟租约，下次启动 `RecoverFaceScanTasks` 收回重排 |
| 候选写入失败 | 先删旧候选，再写新候选；写失败 → 旧候选也没了 | 先写新候选（文件名带 generation 后缀避开唯一索引），写成功后再清理旧的低于门限的行 |
| 历史人脸入库 | 合并窗口只比下界，老事件的人脸会并进"今天"的候选行 | 合并窗口双向（±5 分钟）+ 候选 `created_at` 取事件时间 |
| 回扫结果 | 只报 `stored`，看不出挡下/失败/还剩多少 | 返回并展示：看过/新存/合并/挡下/待重试/录像不可读/被中断/队列剩余 |
| 并发点两次 | 两个请求同时跑，抢同一批事件 | `scanMu.TryLock()`，第二个请求直接 409 |
| 换模型 | 老候选还是老模型的特征，不会重算 | `RequeueFaceScanTasksForModel` 只把"有模型标记且模型不同"的行重排（升级前的空标记行不动） |

### 1.3 验证状态（诚实版）

- **已验证**：`go build` / `go vet` / `go test ./...`（481 个用例全通过）/ `-race`（4 个核心包）/ `govulncheck`（0 漏洞）/ 编码门禁（646 文件 0 问题）。详见 §9。
- **未验证**：**新版本没有部署到真机**（本轮不发布、不覆盖生产数据），因此"回扫命中率提升多少""长跑 24 小时稳不稳"这两件事**没有数据**，不做任何声称。真机只做了只读勘察，见 §9.5。
- **不能验证**：本地无摄像头、无录像样本、无 ffmpeg，回扫链路的端到端只能在部署机上跑，属下一轮任务（§13 T1）。

### 1.4 数字

- 代码变更：13 个文件修改 + 2 个文件新增，`+747 / -185`（不含本报告与文档）。
- 新增回归测试：14 个（store 10 + runtime 4）。
- 新增依赖：0（`gorilla/websocket` 只是版本上调，见 KJ-R01-011）。
- 新增数据库对象：1 表 + 2 索引，全部 `IF NOT EXISTS`，老库打开即自动建。

---

## 二、版本与基线信息

| 项 | 值 |
|---|---|
| 仓库 | `https://github.com/lebond2021/kanjia`（公开） |
| 审计基线 commit | `f9911afc9cafde922de1ed95abf6ecde03f3b1d3` |
| 审计基线 tag | `v0.35.1`（`git describe --tags --match 'v[0-9]*'` → `v0.35.1`） |
| 分支 | `main`，工作树在本轮开始前干净 |
| Go 版本 | `go.mod: go 1.26.0`；构建镜像 `golang:1.26-bookworm` |
| 模块名 | `kanjia` |
| 主要第三方依赖 | `AlexxIT/go2rtc v1.10.0`、`pion/webrtc/v4 v4.2.29`、`modernc.org/sqlite v1.34.5`、`yalue/onnxruntime_go v1.32.1`、`golang.org/x/crypto v0.59.0`、`eclipse/paho.mqtt.golang v1.5.2` |
| 版本号约定 | `v0.<minor>.<patch>`；`android-v*` 标签不参与服务端版本（`scripts/build.ps1` 用 `--match 'v[0-9]*'` 排除） |
| 本轮版本状态 | **未打标签、未发布**。工作树版本仍以 `v0.35.1` 为基线；建议下一轮以 `v0.36.0` 发布（含 schema 增量，见 §11） |
| 构建环境 | Windows 10 宿主 + Docker Desktop（WSL2），Go 编译全部在容器内完成；宿主无原生 Go/ffmpeg/sqlite3 |

---

## 三、架构与模块现状

### 3.1 进程与数据流

单进程 `kanjiad`（`cmd/kanjiad`），一条 SQLite（WAL）作为唯一状态源，FFmpeg 作为外挂取流/解码子进程，ONNX Runtime 进程内跑检测与人脸特征。

```
摄像头 ──┬─ RTSP/小米云 ─→ internal/source/{rtspsource,miotsource,miss source}
         │                        │
         │                        ├→ internal/decode  (ffmpeg 子进程, 单点 exec.CommandContext, decode.go:278)
         │                        ├→ internal/motion  (运动检测)
         │                        ├→ internal/ai      (ONNX 检测/跟踪)
         │                        └→ internal/recorder (切片写盘 + 索引)
         │
         └─ ONVIF ─→ internal/onvif（发现/能力/PTZ）

事件/人脸：internal/runtime ─→ internal/store(SQLite) ─→ internal/httpapi ─→ internal/web(dist 静态页)
回扫（本轮主角）：httpapi ─→ runtime.ScanNativeFaces ─→ store.face_scan_tasks ─→ decode(读录像帧) ─→ face(检测+特征) ─→ store.face_candidates
```

### 3.2 模块规模（`internal/` + `cmd/`，319 个 Go 文件 / 51,068 行）

| 包 | 职责 | 本轮是否触及 |
|---|---|---|
| `internal/runtime` | 业务编排：录制、事件、人脸、保留策略、归档 | 是（`face.go`、`face_native.go`、`face_scan.go`、`face_store.go`、`runtime.go`） |
| `internal/store` | SQLite 访问层 + schema | 是（`schema.sql`、`face_candidates.go`、新增 `face_scan_tasks.go`） |
| `internal/httpapi` | REST + 鉴权中间件 + 审计 | 是（`handlers_face_scan.go`、`handlers_cameras.go`） |
| `internal/web` | 预构建前端（无打包器，`dist/` 即源码） | 是（`assets/js/views/settings.js`） |
| `internal/decode` | ffmpeg 拉流/取帧 | 否（只读审计） |
| `internal/face` | SCRFD 检测 + ArcFace 特征 + 匹配 | 否（只读审计） |
| `internal/ai` / `motion` / `track` | 检测、运动、跟踪 | 否 |
| `internal/auth` | argon2id 口令、TOTP、令牌、限流 | 否（只读审计） |
| `internal/recorder` | 分段写盘与索引 | 否（只读审计） |
| `internal/{notify,mqttbridge,rules,hub,rtspserver,whep,thumb,evsearch,restore,logs,miotlib,xiaomi,onvif,source,config,version}` | 通知、MQTT、规则、实时分发、RTSP/WHEP、缩略图、检索、恢复、日志、小米协议栈、ONVIF、配置 | 否 |

### 3.3 与本轮相关的既有设计（保留不动）

- 写入串行化：`store.exec` 持 `writeMu` 并对 `SQLITE_BUSY` 重试；`store.writeTx` 持锁重放事务。**约定：`writeTx` 内不得再调 `exec`（会自锁）**，本轮的队列写入全部遵守该约定。
- 事件表热路径不加列：本轮新增的是**独立队列表**，`events` 表零改动（理由见 §7.5）。
- 前端无构建链：`internal/web/dist` 直接是产物，改 JS 即改线上行为，必须过 `node --check` 与编码门禁。

---

## 四、功能矩阵（真机 / 模拟 / 未测 / 部分 / 未实现 / 已撤回）

证据等级定义：

- **A 真机验证**：部署机上跑过并有日志/产物（`runs/notes-*.md` 或容器日志）。
- **B 单元/集成测试**：仓库内有覆盖该路径的测试且本轮跑绿。
- **C 仅源码存在**：代码在，但没有测试也没有真机记录。
- **D 未实现 / 已撤回 / 文档与代码不一致**。

| 能力 | 代码位置 | 文档声明 | 证据等级 | 说明 |
|---|---|---|---|---|
| 实时预览（WebRTC/WHEP/HLS） | `internal/hub`、`internal/whep`、`internal/rtspserver` | README「WebRTC 低延迟」「HLS 的几档」 | A+B | 真机长期在用；`internal/hub` 有 race 覆盖 |
| 录像分段与回放 | `internal/recorder`、`internal/httpapi` | README「录像模式」 | A+B | 容器日志有 `clip backfill made=7 failed=0` |
| 运动/人形事件 | `internal/motion`、`internal/ai` | README「事件检索」 | A+B | 日志 `msg="ai event" kind=person objects=1 score=0.805…` |
| 人脸检测（SCRFD） | `internal/face`、`internal/runtime/face.go` | README「人脸识别」 | A+B | 真机日志 `face: no face found … native=true ms=1680` |
| 人脸特征（ArcFace）与匹配 | `internal/face`、`internal/runtime/face_store.go` | README「换模型：SCRFD + ArcFace」 | B | 单测覆盖，真机有 `face: enrolled from candidate` |
| **回扫历史（本轮）** | `internal/runtime/face_scan.go`、`internal/store/face_scan_tasks.go` | README「回扫历史：读录像，不读缩略图」 | **B（新）** | 14 个新回归测试；**真机未跑新版本**（§9.5） |
| 人脸库自动长大 / 候选合并 | `internal/runtime/face_store.go` | README「同一次到访只留一行」「人脸库会自己长大」 | B | 合并窗口缺陷已修（KJ-R01-004） |
| 人工标注与阈值建议 | `internal/store/face_labels`、`internal/runtime/face_*` | README「标注一次，阈值就有依据」 | C | 代码在，缺测试；本轮只保证清理不误删标注（KJ-R01-006） |
| 区域规则 / 排除区 | `internal/rules`、`internal/runtime` | README「区域规则」 | B | 有单测 |
| 事件推送（MQTT/Webhook） | `internal/notify`、`internal/mqttbridge` | README「事件推送与回看」 | C | 代码在；govulncheck 命中点之一（已升级） |
| 小米云接入 / 异地 transport | `internal/xiaomi`、`internal/source` | README「从小米账户添加摄像头」「异地相机」 | A | 真机在用（两台镜头持续出事件） |
| ONVIF 发现/PTZ | `internal/onvif` | README「接入摄像头（ONVIF）」 | C | 无真机记录 |
| 音频（录像/回放/实时/WebRTC） | `internal/recorder/audio_test.go`、`internal/hub` | roadmap「已补 v0.27.0–v0.27.3」 | B | 单测覆盖 |
| 运维页：审计日志 / 磁盘健康 | `internal/httpapi`、`internal/logs` | README「运维页」 | A | 真机容器 healthy，SMART 依赖 `/dev/sd*` 直通 |
| 两步验证 / 账号权限 | `internal/auth` | README「两步验证」「账号与权限」 | B | argon2id(64MiB/3/2) + TOTP + 限流，见 §8 |
| 远程归档 | `internal/runtime`（archive） | README「远程存储（归档）」 | C | 代码在，无测试 |
| 安卓 App | `android/`、`dist/kanjia-android-*.apk` | README「安卓 App」 | A（产物） | 有 1.0.0/1.1.0/1.2.0 三个产物 |
| SD 卡回放 | — | roadmap「v0.32.0 已撤回」 | D | 本轮不恢复（§七 禁区） |
| 摄像头参数页 | — | roadmap「v0.28.1 取消」 | D | 已取消 |
| 车牌/ReID/LLM 检索 | — | — | D | 未实现，列入下轮之外 |

> 矩阵里没有"已实现且真机验证且文档一致"以外的漂亮话：`C` 级的四项都是"代码在、没证据"，下一轮应优先补测试或降级文档声明。

---

## 五、问题清单

严重度：P0 数据/功能不可用，P1 可靠性缺陷，P2 工程质量，P3 观察项。
证据等级：**真机**（部署机日志）/ **单测**（本轮新增用例复现）/ **源码**（静态审计，含行号）。

### KJ-R01-001｜P0｜回扫把"尝试过"记成"成功"，失败即永久放弃

- 证据等级：源码 + 单测（`TestRecoverableFailureIsRetried`）
- 位置：`internal/runtime/face_scan.go:108`（`f9911af` 版）
- 复现：让某个 `person` 事件对应的录像段不可读（挂载点掉线 / 分段已被保留策略删掉），触发回扫。
- 期望：该事件保持"待扫"，录像恢复后还能补。
- 实际：`SetEventFaceScan(ctx, ev.ID, now)` 先落库，随后 `nativeCandidatesWindow` 取帧失败 → `res.Failed++; continue`。`face_scan_ms > 0` 且 `face_status` 为空的事件在下一次回扫时被 `if ev.FaceScanMS > 0 { res.Skipped++; continue }` 直接跳过。
- 根因：**状态写入早于工作完成**，且"尝试"与"完成"共用同一个字段，没有失败语义。
- 修复：状态改由队列表达（`pending/running/done/failed`），`face_scan_ms` 只在**确实拿到帧**之后写；失败走 `FinishFaceScanFailure` 带退避重试。见 `internal/store/face_scan_tasks.go:221`、`internal/runtime/face_scan.go:226`。

### KJ-R01-002｜P0｜回扫只够得着最近一页事件

- 证据等级：源码 + 单测（`TestBackfillQueueCoversLongHistory`，1050 个事件）
- 位置：`internal/runtime/face_scan.go:71-75`（`f9911af` 版）+ `internal/store/events.go:155,158`
- 复现：库里 `person` 事件数 > `limit*4`（默认 160），且最近 160 条都已扫过。
- 期望：继续往更老的事件走。
- 实际：`ListEvents(..., Limit: limit*4)` 按 `start_ms DESC` 取最新一页，`limit` 在 store 层被夹到 500；循环里已扫过的直接 `Skipped`，整页全是已扫 → 本轮 0 产出，更老的事件永远排不上。
- 根因：用"列表分页"当"任务队列"，且队列状态存在被扫描行上，无法反查。
- 修复：`EnqueueFaceScanTasks` 用一条 `INSERT OR IGNORE … SELECT … FROM events` 把整个时间窗一次性入队（`internal/store/face_scan_tasks.go:83`），消费端按 `start_ms DESC` 从最近的待办开始认领，不受任何列表 limit 影响。

### KJ-R01-003｜P0｜先删候选再写候选，写失败就丢数据

- 证据等级：源码 + 单测（`TestFailedCandidateWriteKeepsExistingRows`）
- 位置：`internal/runtime/face_scan.go:169-192`、`internal/runtime/face.go:967-989`（`f9911af` 版）
- 复现：事件已有 2 条好候选，再次回扫时缩略图写盘失败（磁盘满 / 目录权限）。
- 期望：旧候选原样保留。
- 实际：`DeleteFaceCandidatesForEvent(ev.ID, 0.5)` 先执行，随后 `saveFaceThumb` 失败 → 事件既没有新候选也没有旧候选。
- 根因：为了绕开 `UNIQUE(event_id, thumb_path)`，用"先删后写"；删与写不在同一事务，且删除发生在写入之前。
- 修复：候选文件名带 generation 后缀（`e%d-%d-%s.jpg`，`internal/runtime/face.go` 的 `saveFaceThumbGen`），写入成功后再调 `DeleteFaceCandidatesForEventExcept(eventID, 0.5, newPaths)` 清理旧行（`internal/store/face_candidates.go:190`）。顺序反了就不可能再丢数据。

### KJ-R01-004｜P0｜历史人脸被并进"今天"的候选行

- 证据等级：源码 + 单测（`TestBackfillIsIdempotent` 断言 `created_at` 与事件时间一致）
- 位置：`internal/runtime/face_store.go:68-110`、`internal/store/face_candidates.go`（`RecentFaceCandidates`）
- 复现：回扫 3 天前的事件，该镜头今天已有候选。
- 期望：历史人脸落成自己的一行，事件归属正确。
- 实际：合并查询是 `created_at >= at-5min` 的**单边界**，而 `at` 传的是事件开始时间（3 天前），插入行的时间戳却是 `now` → 查不到自己刚写的行，却能查到今天的行；更糟的是 `BumpFaceCandidate` 会把 `event_id` 保持为今天那条，导致"3 天前的脸记在今天的事件上"，且 `stored` 计数不增长（用户看到"存了 0 张"）。
- 根因：合并窗口用"插入时间"比较"事件时间"，两个时间域混用。
- 修复：`RecentFaceCandidates(ctx, lensID, fromMS, toMS, limit)` 加下界以上界（`created_at BETWEEN at-5min AND at+5min`），并且候选入库前显式 `cand.CreatedAt = ev.StartMS`（`internal/runtime/face.go`、`face_scan.go` 的 `scanEvent`），让两个时间域统一到事件时间。

### KJ-R01-005｜P1｜`stored` 计数虚高（插入被忽略也 +1）

- 证据等级：源码
- 位置：`internal/store/face_candidates.go:40`（`InsertFaceCandidate`）
- 复现：同一 `(event_id, thumb_path)` 重复插入。
- 实际：`INSERT OR IGNORE` 被忽略时 `LastInsertId()` 返回**上一行**的 id，调用方按 `err == nil` 记一次成功 → 统计说"存了 N 张"，库里 0 张新增。
- 修复：`if n, _ := res.RowsAffected(); n == 0 { return 0, nil }`，调用方以 `id == 0` 判定"未插入"。

### KJ-R01-006｜P1｜候选清理会删掉人工标注，并留下孤儿标签

- 证据等级：源码 + 单测（`TestDeleteFaceCandidatesForEventKeepsNamedRows`，既有用例扩展）
- 位置：`internal/store/face_candidates.go:253-264`（`f9911af` 版 `PruneFaceCandidates`）、`DeleteFaceCandidatesForEvent`
- 复现：候选被人工标注为某个人（`person_id != 0` 或 `face_labels` 有行），随后触发"只保留最近 500 条"的清理。
- 实际：`DELETE … WHERE id NOT IN (SELECT id … ORDER BY id DESC LIMIT ?)` 无条件执行 → 标注行被删，`face_labels` 里对应行成为孤儿（外键未级联）。
- 修复：`PruneFaceCandidates` 改在 `writeTx` 内执行，并加 `AND person_id = 0 AND id NOT IN (SELECT candidate_id FROM face_labels)`；`DeleteFaceCandidatesForEvent{,Except}` 同样加标签保护；`DeleteFaceCandidate` 连带删标签行；另加一次孤儿标签清理。

### KJ-R01-007｜P1｜回扫无并发保护、无崩溃恢复、无重试

- 证据等级：源码 + 单测（`TestSecondPassIsRejected`、`TestInterruptedClaimIsRecovered`、`TestClaimIsExclusiveUnderConcurrency`）
- 位置：`internal/runtime/face_scan.go`（`f9911af` 版无锁）
- 复现：连点两次「回扫」；或回扫中途 `docker restart`。
- 实际：两个请求并行跑同一批事件，写同一批文件名；进程被杀后事件停在"已扫"，无候选，无重试。
- 修复：`scanMu.TryLock()`（409 + `ErrFaceScanBusy`）；`running` 行带 `claimed_ms` + `claim_by`，10 分钟租约（`RecoverFaceScanTasks`，`internal/store/face_scan_tasks.go:245`）；失败按 `2m/15m/1h` 退避，3 次后转 `failed`（`scanBackoff`，`internal/runtime/face_scan.go:72`）。

### KJ-R01-008｜P1｜取帧函数吞错误，调用方无法区分"录像没了"和"临时故障"

- 证据等级：源码 + 单测（`TestScanFailurePermanent`）
- 位置：`internal/runtime/face_native.go`（`sampleFrames`、`nativeCandidatesWindow`，`f9911af` 版无 error 返回）
- 实际：逐帧 `log + continue`，全部失败也只返回"0 帧"，上层只能猜。
- 修复：两者改为返回 `error`；上层用 `scanFailurePermanent` 分类：`os.ErrNotExist`/`ErrPermission`、`"no segment covers"`、`"no such file"`、`"invalid data found"`、`"moov atom not found"`、`"could not find codec parameters"`、`"no picture at"`、`"permission denied"` → 永久失败；超时/取消/`i/o timeout` → 可重试（`internal/runtime/face_scan.go:437`）。

### KJ-R01-009｜P2｜队列统计口径错，`pending` 数字会骗人

- 证据等级：源码 + 单测（`TestQueueCountsMatchTheDatabase`）
- 位置：`internal/store/face_scan_tasks.go`（本轮初稿）
- 实际：初稿用 `created_at = atMS` 统计，只数到"本轮新建的行"，历史遗留的 pending 与 failed 不计入；且 `NativeScanResult.Pending` 取的是**入队前**的快照。
- 修复：统计改按 `start_ms >= fromMS` 的窗口 `SUM(state = …)`；`ScanNativeFaces` 在循环结束后用 `FaceScanTaskStats` **覆盖** `Pending/Done/QueueFailed`，报的是"这一轮跑完之后队列的真实样子"。

### KJ-R01-010｜P2｜界面只显示"存了 N 张"，用户不知道发生了什么

- 证据等级：源码
- 位置：`internal/web/dist/assets/js/views/settings.js:2248`（`f9911af` 版）
- 实际：`toast` 只显示 stored；挡下多少、要不要重试、录像是否已不可读，全都看不到。
- 修复：新增 `scanSummary(r)` 汇总八项；新增「重试失败项」按钮（`#fRetryScan`，POST `{retry_failed:true}`，读取顶层 `requeued`）。

### KJ-R01-011｜P1｜依赖漏洞：`gorilla/websocket v1.5.3` 命中 GO-2026-6278

- 证据等级：真机（`govulncheck` 输出）
- 位置：`go.mod:19`（indirect）；调用点 `internal/mqttbridge/mqttbridge.go:82`、`internal/xiaomi/proto/miss/cs2/conn.go:679`、`cmd/cloudprobe/main.go:89`
- 描述：WebSocket 掩码密钥使用密码学弱 PRNG，可能被预测。
- 修复：`go get github.com/gorilla/websocket@v1.5.4-0.20240701034025-d67f41855da4`（上游修复 commit），`go.sum` 同步；重跑 build/vet/test 全绿，`govulncheck` → `No vulnerabilities found.`

### KJ-R01-012｜P2｜无 CSP，令牌存 localStorage 且 30 天不过期

- 证据等级：源码
- 位置：`internal/httpapi/middleware.go:136`（只设 `X-Frame-Options` / `Referrer-Policy` / `X-Content-Type-Options`）；`internal/web/dist/assets/js/api.js:15`（`localStorage.getItem("kanjia_token")`）；`internal/auth/service.go:39`（`SessionTTL = 30 * 24 * time.Hour`）
- 影响：任何一处同源 XSS 都能取走 30 天有效的 bearer 令牌；缺 CSP 等于没有第二道闸。局域网部署降低但不消除风险。
- 状态：**未修**（超出本轮范围，列入 §13 T3）。令牌本身是 32 字节随机值、库里只存 SHA-256（`internal/auth/service.go:186`），口令是 argon2id，这部分没有问题。

### KJ-R01-013｜P2｜CI 缺编码门禁、缺 govulncheck、缺 race

- 证据等级：源码
- 位置：`.github/workflows/ci.yml:20-27`
- 现状：`go vet` → `go test` → `CGO_ENABLED=1 go build`，仅此三步。
- 影响：本项目历史上多次被编码问题咬过（`scripts/check_encoding.py` 的文件头注释自述："Every check here corresponds to a bug this project has actually shipped"），但该检查只在 `scripts/build.ps1`（Windows 本地构建）里跑，CI 不跑；漏洞扫描与竞态检测同样缺席。
- 状态：**未修**（列 §13 T2）。
- 附注：CI 的线上状态本轮**无法核实**（本机网络对 `api.github.com` 不可达），只做了静态审计。

### KJ-R01-014｜P3｜部署机上还有一个同 entrypoint 的旧实例容器

- 证据等级：真机（`docker ps`）
- 现象：`kanjia`（`kanjia:latest`，Up 4h，healthy）之外，另有 `<遗留调试容器>`（image `sha256:06e2…`，Up 2 days，healthy，暴露 8600/8654），entrypoint 同为 `/opt/kanjia/entrypo…`；镜像列表里还有 6 个 603MB 的 `<none>` 构建残留。
- 影响：两个实例若指向同一 `data_dir`，会出现双写 SQLite 的灾难；若指向不同目录，则只是磁盘与端口占用。
- 状态：**仅记录，未处置**（动生产容器不属于本轮授权范围）。下一轮第一件事应是确认二者 `data_dir` 与端口归属。

---

## 六、本轮代码变更

### 6.1 文件清单

| 文件 | 类型 | 变更要点 |
|---|---|---|
| `internal/store/face_scan_tasks.go` | **新增**（约 350 行） | 队列表全部操作：入队、抢占、释放、完成、失败、恢复、换模型重排、重试失败、统计 |
| `internal/store/face_scan_tasks_test.go` | **新增** | 10 个回归用例 + 两个 fixture 助手 |
| `internal/store/schema.sql` | 修改（+30 行） | `face_scan_tasks` 表 + 2 个索引（`IF NOT EXISTS`） |
| `internal/store/face_candidates.go` | 修改（+92/-…） | 插入被忽略返回 0；`DeleteFaceCandidatesForEventExcept`；`RecentFaceCandidates` 加下界；`PruneFaceCandidates` 迁入事务并加标签保护；删除连带标签 |
| `internal/runtime/face_scan.go` | 重写（+527/-…） | 从"一次循环"改为"队列消费者"，含租约、退避、永久失败分类、统计覆盖 |
| `internal/runtime/face_scan_test.go` | 修改（+76） | 退避表、永久失败分类、并发互斥、未启用引擎 |
| `internal/runtime/face_store.go` | 修改（+22） | `storeCandidateID` 返回 id；合并窗口双向 |
| `internal/runtime/face_native.go` | 修改（+37） | `sampleFrames` / `nativeCandidatesWindow` 返回 `error`，随 ctx 取消 |
| `internal/runtime/face.go` | 修改（+55） | `saveFaceThumbGen`；`ScanEventFaces` 改"先写后清"并统一 `CreatedAt` |
| `internal/runtime/runtime.go` | 修改（+4） | `scanMu sync.Mutex` |
| `internal/httpapi/handlers_face_scan.go` | 修改（+43） | `retry_failed`、409、扩展审计字段、新增返回字段 |
| `internal/httpapi/handlers_cameras.go` | 修改（+1） | `Live` 接口加 `RetryFaceScanFailures` |
| `internal/web/dist/assets/js/views/settings.js` | 修改（+41） | `scanSummary`、重试按钮 |
| `go.mod` / `go.sum` | 修改 | `gorilla/websocket` 升到修复版 |

### 6.2 数据库迁移

```sql
-- internal/store/schema.sql（追加，全部幂等）
CREATE TABLE IF NOT EXISTS face_scan_tasks (
  event_id    INTEGER PRIMARY KEY,
  lens_id     TEXT    NOT NULL DEFAULT '',
  start_ms    INTEGER NOT NULL DEFAULT 0,
  state       TEXT    NOT NULL DEFAULT 'pending',  -- pending|running|done|failed
  attempts    INTEGER NOT NULL DEFAULT 0,
  next_try_ms INTEGER NOT NULL DEFAULT 0,
  claimed_ms  INTEGER NOT NULL DEFAULT 0,
  claim_by    TEXT    NOT NULL DEFAULT '',
  model       TEXT    NOT NULL DEFAULT '',
  last_error  TEXT    NOT NULL DEFAULT '',
  frames      INTEGER NOT NULL DEFAULT 0,
  faces       INTEGER NOT NULL DEFAULT 0,
  stored      INTEGER NOT NULL DEFAULT 0,
  finished_ms INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_face_scan_tasks_ready
  ON face_scan_tasks(next_try_ms, start_ms DESC) WHERE state = 'pending';
CREATE INDEX IF NOT EXISTS idx_face_scan_tasks_state ON face_scan_tasks(state);
```

- **无 ALTER、无数据搬迁、无破坏性操作**：老库打开时 `CREATE TABLE IF NOT EXISTS` 直接建表（`TestOldDatabaseGainsTheQueueOnOpen` 覆盖"先 DROP 再打开"的场景）。
- **历史数据兼容**：不做全量回填。第一次回扫时 `EnqueueFaceScanTasks` 用 `INSERT OR IGNORE` 把窗口内的 `person` 事件一次性入队，并用 `CASE` 给"已有高质量候选"或"已扫过且已有结论"的事件直接种成 `done`，避免升级后把几万条已完成事件重扫一遍：

```sql
CASE
  WHEN EXISTS (SELECT 1 FROM face_candidates fc
                WHERE fc.event_id = e.id AND fc.quality >= 0.5) THEN 'done'
  WHEN e.face_scan_ms > 0 AND e.face_status <> ''                THEN 'done'
  ELSE 'pending'
END
```

  同时 `attempts = CASE WHEN e.face_scan_ms > 0 THEN 1 ELSE 0 END` —— 老代码"标记过但没结论"的事件（KJ-R01-001 的受害者）会被**再试一次**，而不是被当成完成。

### 6.3 兼容性

- HTTP：`POST /api/faces/scan` 请求体新增可选 `retry_failed`，响应新增 `queued/merged/permanent/cancelled/done/pending/queue_failed/requeued`；旧前端只读 `stored`，不受影响。
- `Live` 接口新增一个方法：唯一的测试假实现（`internal/httpapi/thumbs_strip_test.go` 的 `stripLive`）内嵌了 `Live`，因此无需改动即可编译；其他实现（真实 runtime）已补齐。
- 事件表零改动，`face_status` 取值集合不变（仍是 `no_face/named/unknown/rejected:<why>`），前端旧逻辑不会遇到未知值。

---

## 七、人脸回扫专项（B1–B4 对照）

### 7.1 B1 任务状态与恢复 → 已实现

- 状态机：`pending → running → done | failed`，`running` 超 10 分钟租约视为中断，`RecoverFaceScanTasks` 收回为 `pending`（`internal/store/face_scan_tasks.go:245`）。
- "完成"的判定：`FinishFaceScanTask` 只在拿到帧并走完判定后调用；`face_scan_ms` 由 `scanEvent` 在取帧成功后写（旧版在取帧前写，是本轮 P0 的根因）。
- 重试：`attempts < 3` 且非永久失败 → `next_try_ms = now + backoff[attempts]`；否则 `state='failed'` 并保留 `last_error`（截断 300 字，`clipNote`）。
- 崩溃一致性：`ClaimFaceScanTask` 的 SELECT + UPDATE 在同一个 `writeTx` 内完成，不存在"选中了但没标记"的窗口（`TestClaimIsExclusiveUnderConcurrency`：8 goroutine × 60 事件，无重复认领）。

### 7.2 B2 分页与覆盖 → 已实现

- 入队是一次 `INSERT OR IGNORE … SELECT`，覆盖整个时间窗，不受列表分页影响。
- 消费顺序 `ORDER BY start_ms DESC, event_id DESC`：**先补最近的**（用户最可能去看的），而不是按 id。
- 实测：1050 个事件的库，入队 + 全量消费 0.90s（容器内 overlayfs，含 SQLite 落盘），重复入队 0.05s（幂等）。

### 7.3 B3 候选数据一致性 → 已实现

- 写入顺序：`saveFaceThumbGen` → `storeCandidateID` → `DeleteFaceCandidatesForEventExcept`。任一写入失败，旧候选与旧文件都还在。
- 唯一索引：`(event_id, thumb_path)` 不再靠"先删"来满足，generation 后缀保证同一次回扫的文件名互不相同。
- 时间域统一：候选 `created_at` = 事件 `start_ms`；合并窗口 `[at-5min, at+5min]`。
- 人工数据保护：`person_id <> 0` 与 `face_labels` 有引用的行不参与任何自动清理（`TestDeleteFaceCandidatesForEventKeepsNamedRows`）。
- 计数真实：`InsertFaceCandidate` 返回 0 表示"未插入"，`stored` 只统计真正新增的行。

### 7.4 B4 后台资源隔离 → 部分实现

- 已做：`scanMu` 保证同一时刻只有一次回扫；每次回扫受 `scanBounds` 限制（默认 24h / 40 事件，上限 336h / 200 事件），单事件最多 3 个候选；取帧受调用方 ctx 与单帧超时约束。
- **未做**（诚实记录）：回扫与实时预览/录制之间没有 CPU/IO 配额隔离，仍靠 `Nice=-5`（录制进程优先级）与 ffmpeg 自身限速。真机上单帧人脸推理实测 **1680 ms**（960×960），一次回扫 40 个事件即 40 次解码+推理，最坏情况会占用约一分钟的推理线程。是否需要令牌桶/低优先级队列，需要真机压测数据才能定，本轮不猜。

### 7.5 为什么新建表而不是给 `events` 加列

`events` 是热表（`idx_events_lens_start`、`idx_events_type_handled`、`idx_events_person_start`），加列意味着每行加宽 + 迁移 + 老库 ALTER 风险；而队列只需要"每个事件一行、可索引、可删除"。独立表的写入量与事件数同阶，读路径只有回扫自己，代价最小。代价是多一次 JOIN 语义上的心智负担 —— 用注释与测试补上（`TestQueueCountsMatchTheDatabase` 保证两表口径一致）。

---

## 八、安全与供应链

### 8.1 认证与口令（审计结论：达标）

| 项 | 实现 | 位置 |
|---|---|---|
| 口令散列 | argon2id，64 MiB / 3 轮 / 2 线程 / 32 字节，PHC 格式，16 字节随机盐 | `internal/auth/password.go:18-23`（参数）、`:29`（`HashPassword`） |
| 校验 | 常量时间比较 | `internal/auth/password.go:46`（`VerifyPassword`） |
| 令牌 | 32 字节随机 secret，库里只存 SHA-256 | `internal/auth/service.go:386`（`Hash: hashSecret(secret)`）、`:189`（`FindToken(hashSecret(secret))`） |
| 会话 | 30 天，`last_used_ms` 节流写入 | `internal/auth/service.go:39,45` |
| 二次验证 | TOTP | `internal/auth/totp.go` |
| 登录限流 | 有（`ratelimit.go`，带过期清理） | `internal/auth/ratelimit.go:49` |

**唯一实质风险**是 §5 KJ-R01-012：令牌存 `localStorage` + 无 CSP + 30 天有效期。不是本轮引入，也不是本轮修复项。

### 8.2 传输与响应头

- 每响应设置 `X-Frame-Options: SAMEORIGIN`、`Referrer-Policy: same-origin`、`X-Content-Type-Options: nosniff`（`internal/httpapi/middleware.go:133-139`）。
- 缺 `Content-Security-Policy`（同 KJ-R01-012）。
- 服务默认不对外暴露：README 与 compose 都写明 `network_mode: host` 仅用于局域网发现与直连；本轮未改动任何网络暴露面。

### 8.3 日志脱敏

- 审计日志对 4xx/5xx 才记录 query，且经 `queryForLog` 过滤（`internal/httpapi/middleware.go:120-125`）。
- 本轮新增日志只写计数与事件 id，不写路径、不写特征向量、不写人名（`scanEvent` 的 log 行仅含 `event/lens/note`）。
- 报告本身：部署机地址、账号、人名、镜头 id 全部脱敏（§14.5）。

### 8.4 供应链

| 项 | 结论 |
|---|---|
| `govulncheck ./...` | 修复前 1 条（GO-2026-6278，见 KJ-R01-011），修复后 **0 条** |
| 直接依赖数量 | 9 个（`go.mod`），无新增 |
| 依赖许可 | `NOTICES.md` 已列第三方来源；本轮未引入新依赖，无需新增条目 |
| 模型许可 | **InsightFace 代码（MIT）与 `buffalo_l` 权重（非商用）许可不同**，README 的 BYOB 章节已提示用户自备模型；本轮不改变该边界，列为 §12 债务 D5 |
| 小米 SDK / 协议实现 | 走 BYOB（用户自己的账号与设备），本轮未触碰 `internal/xiaomi` |
| go2rtc 代码来源 | `github.com/AlexxIT/go2rtc v1.10.0`，MIT，直接依赖，非 vendored 魔改 |
| 构建链 | 容器内 `golang:1.26-bookworm`，`-trimpath`，版本与 commit 由 `-ldflags` 注入；`deploy/docker/Dockerfile` 以 root 运行（见 §12 D6） |

---

## 九、测试报告

### 9.1 执行的命令与结果

所有命令在 `golang:1.26-bookworm` 容器内、仓库根目录执行：

```bash
docker run --rm -v "<repo>:/src" -w /src \
  -v kanjia-gomod:/go/pkg/mod -v kanjia-gocache:/root/.cache/go-build \
  -e CGO_ENABLED=1 -e GOPROXY=https://goproxy.cn,direct -e GOFLAGS=-mod=mod \
  golang:1.26-bookworm <cmd>
```

| # | 命令 | 结果 |
|---|---|---|
| 1 | `go build ./...` | exit 0 |
| 2 | `go vet ./...` | exit 0，无输出 |
| 3 | `go test ./... -count=1 -v` | **481 PASS / 0 FAIL / 0 SKIP**，全部包 ok（httpapi 12.2s、store 4.3s、runtime 2.2s、web 0.004s） |
| 4 | `go test -race ./internal/store/ ./internal/runtime/ ./internal/httpapi/ ./internal/hub/ -count=1` | ok（store 49.3s、httpapi 41.4s、runtime 10.4s、hub 2.0s），无 DATA RACE |
| 5 | `go run golang.org/x/vuln/cmd/govulncheck@latest ./...` | 修复前：1 条 GO-2026-6278；升级后：`No vulnerabilities found.` |
| 6 | `py -3 scripts/check_encoding.py` | `646 files scanned, 0 with problems`（改 JS 前后各一次） |
| 7 | `node --check settings.js`（复制为 `.mjs`） | exit 0 |

> 说明：`scripts/go.ps1` 在本机跑不起来（PowerShell 执行策略禁止脚本），因此上述命令直接用 `docker run` 复现 `go.ps1` 的等价参数。这是环境限制，不是项目缺陷。

### 9.2 新增回归测试（14 个，全部针对本轮修复的具体故障）

| # | 测试 | 覆盖的故障 |
|---|---|---|
| 1 | `TestBackfillIsIdempotent` | 同一窗口重复回扫不产生重复行，`created_at` 等于事件时间（KJ-R01-004） |
| 2 | `TestRecoverableFailureIsRetried` | 可重试失败回到 pending 并带退避（KJ-R01-001/007） |
| 3 | `TestPermanentFailureStopsRetrying` | 永久失败立刻 `failed`，不再重排（KJ-R01-008） |
| 4 | `TestInterruptedClaimIsRecovered` | 进程被杀留下的 `running` 行被租约收回（KJ-R01-007） |
| 5 | `TestBackfillQueueCoversLongHistory` | 1050 个事件全部入队并被消费，不受列表 limit 影响（KJ-R01-002） |
| 6 | `TestClaimIsExclusiveUnderConcurrency` | 8 goroutine × 60 事件，无重复认领（KJ-R01-007） |
| 7 | `TestFailedCandidateWriteKeepsExistingRows` | 新候选写失败时旧候选仍在（KJ-R01-003） |
| 8 | `TestModelChangeRequeuesOnlyItsOwnRows` | 换模型只重排有模型标记的行，空标记的历史行不动 |
| 9 | `TestQueueCountsMatchTheDatabase` | 队列统计与库里实际行数一致（KJ-R01-009） |
| 10 | `TestOldDatabaseGainsTheQueueOnOpen` | 老库（DROP 队列表后）打开即自动建表 |
| 11 | `TestScanBackoff` | 退避表 0→2m、1→2m、2→15m、3→1h、9→1h |
| 12 | `TestScanFailurePermanent` | 10 种错误串的永久/可重试分类 |
| 13 | `TestSecondPassIsRejected` | 持锁时第二次回扫返回 `ErrFaceScanBusy` |
| 14 | `TestScanDisabledSaysSo` | 未配置人脸引擎时给明确错误而非空跑 |

（`TestScanBoundsClamps` 为既有用例，本轮保留未改。）

### 9.3 测试期间发现并修掉的两个自身缺陷

1. `FaceScanEnqueue` 统计口径错（KJ-R01-009）—— 由 `TestQueueCountsMatchTheDatabase` 暴露。
2. `DeleteFaceCandidatesForEvent` 会删标注行 —— 由既有的 `TestDeleteFaceCandidatesForEventKeepsNamedRows` 暴露，说明这个老用例一直在保护这条红线。

### 9.4 未执行的测试（明确列出，不冒充）

| 项 | 原因 |
|---|---|
| 真机端到端回扫（新版本） | 本轮不部署到生产机（§八 约束：不发布、不覆盖用户数据） |
| 24 小时稳定性 / 长跑内存 | 无本地录像源；真机长跑需先完成部署确认 |
| 回扫命中率对比（修复前后各扫 N 个事件，比较候选数） | 同上，需真机与真实录像 |
| Docker 镜像构建验证 | 本轮未构建镜像（`deploy/docker/Dockerfile` 未改动）；构建需拉取 ffmpeg/onnx 运行时，属发布流程 |
| `android/` 构建与 App 回归 | 本轮未触碰安卓代码 |
| CI 实际状态 | 本机网络无法访问 `api.github.com`，只做静态审计 |

### 9.5 真机只读勘察（不构成新版本的验证）

在一台部署了 `kanjia:latest` 的 fnOS 主机上做了**只读**检查（不写入、不重启、不改配置）：

- 容器 `kanjia`：`Up 4 hours (healthy)`；镜像 `kanjia:latest`（603 MB）。
- 日志（2026-12-09 12:37–14:57，摘录）：

```
msg="ai event" lens=<LENS-B>#1 id=8710 kind=person objects=1 score=0.8053…
msg="face: no face found" event=8710 lens=<LENS-B>#1 frame=960x960 persons=1 native=true ms=1680
msg="clip backfill" made=7 failed=0 skipped=1 bytes=1764978 ms=0
msg="face: enrolled from candidate" candidate=189 person=<NAME>
WARN msg=http method=GET path=/api/events status=401 ip=<LAN-CLIENT> err="invalid or expired token"
```

- 可读出的结论（**只作为前提证据，不是新版本的验收数据**）：
  1. 单帧人脸推理耗时 **1680 ms**，且在一个"有人形、有 1 个人体框"的 960×960 帧上**没检出人脸** —— 这正是"必须回扫录像、多取几帧"的现实依据；
  2. 一次回扫 40 个事件意味着约 40 次解码 + 推理，B4 的资源隔离不是理论问题；
  3. 那批 401 来自一个过期的浏览器会话（令牌失效），不是服务端故障。
- 同一台机上还发现一个旧实例容器与 6 个 `<none>` 构建残留（KJ-R01-014），未处置。

---

## 十、性能基线

### 10.1 本轮可测的（有数字）

| 项 | 数值 | 测量方式 |
|---|---|---|
| 1050 个事件的入队 + 全量消费 | **0.90 s** | `TestBackfillQueueCoversLongHistory`（容器内 overlayfs + SQLite WAL） |
| 重复入队（幂等路径） | **0.05 s** | `TestBackfillIsIdempotent` |
| 8 并发认领 60 事件 | **0.06 s** | `TestClaimIsExclusiveUnderConcurrency` |
| `go test ./...` 总时长 | 约 19 s | 见 §9.1 #3 |
| 单帧人脸推理（真机，旧版本） | **1680 ms** / 960×960 | 部署机日志 `ms=1680` |

### 10.2 不能测的（N/A，附原因）

| 项 | 状态 |
|---|---|
| 回扫吞吐（事件/分钟）修复前后对比 | **N/A**：本地无录像与摄像头；真机需部署新版本，本轮不做 |
| 回扫对实时预览的 CPU 影响 | **N/A**：同上 |
| SQLite 队列在 10 万事件库上的查询延迟 | **N/A**：只有 1050 事件的量级实测；`idx_face_scan_tasks_ready` 是部分索引，理论上与表大小无关，但**没有实测就不写结论** |
| 内存占用 | **N/A**：未做长跑采样 |

> 一句话：本轮把"能测的都测了"，测不了的部分写在上面，不用估计值冒充测量值。

---

## 十一、数据兼容与回滚

### 11.1 升级路径（从 v0.35.1）

1. 停容器 → 备份 `data_dir`（至少 `kanjia.db` + `kanjia.db-wal` + `faces/`）。
2. 起新版本：打开库时 `schema.sql` 自动执行 `CREATE TABLE/INDEX IF NOT EXISTS`，`events` 表不动。
3. 第一次点「回扫历史」：`EnqueueFaceScanTasks` 按窗口入队，已完成事件直接种 `done`，只有"标记过但没结论"与"从没扫过"的事件会真正跑。
4. 老候选全部保留；新候选文件名带 generation 后缀，与老文件并存，清理由 `DeleteFaceCandidatesForEventExcept` 在写入成功后执行。

### 11.2 回滚路径（回到 v0.35.1）

- **代码回滚**：直接切回旧二进制即可。旧代码完全不认识 `face_scan_tasks`，多出来的表与索引不参与任何查询，**不会影响启动与运行**。
- **数据回滚**：如需彻底干净，`DROP TABLE face_scan_tasks;` 即可（无外键引用、无触发器）。
- **候选数据**：本轮不删除任何老候选文件；回滚后 `faces/` 里会留下带 generation 后缀的新文件（`e<id>-<idx>-<gen>.jpg`），旧代码按 `e<id>-<idx>.jpg` 取名，不会误用；如需清理，按后缀模式删除即可。
- **不会发生的事**：没有列重命名、没有数据搬迁、没有 `ALTER TABLE`、没有默认值改写。

### 11.3 数据安全红线（本轮遵守情况）

| 红线 | 状态 |
|---|---|
| 不删真实录像 | 遵守（未触碰录制/保留逻辑） |
| 不删人脸库、不删人工标注 | 遵守，并**加固**：所有自动清理都排除 `person_id<>0` 与 `face_labels` 引用行（KJ-R01-006） |
| 不改用户配置 | 遵守（未改 `config.yaml` 结构与默认值） |
| 不覆盖未提交代码 | 遵守（工作树为本轮改动，未 force 任何 git 操作） |

---

## 十二、技术债清单

| ID | 债务 | 优先级 | 收益 | 复杂度 | 依赖 | 风险 |
|---|---|---|---|---|---|---|
| D1 | 回扫与实时链路的资源隔离（令牌桶/低优先级队列） | 高 | 避免回扫拖慢预览与录制 | 中 | 需要真机压测数据（§10.2） | 调参不当会让回扫几乎不推进 |
| D2 | 回扫命中率的真机度量（同一批事件，新旧版本对比候选数/人脸数） | 高 | 证明这次修复"真的补上了脸"，而不只是"不再假装成功" | 低 | 需要部署新版本 + 一批历史事件 | 若命中率仍低，说明问题在取帧策略而非队列 |
| D3 | CI 补编码门禁 / govulncheck / `-race` | 中 | 把本轮手工做的事固化成门 | 低 | 无 | 增加 CI 时长（race 约 +100s） |
| D4 | CSP + 令牌不再存 `localStorage`（改 HttpOnly Cookie 或短期令牌 + 刷新） | 中 | 消除 XSS→令牌窃取的路径 | 中 | 前端 `api.js` 全面改造 | 改 Cookie 涉及 CSRF 防护，别只改一半 |
| D5 | 模型许可边界写清楚（InsightFace 代码 MIT vs `buffalo_l` 权重非商用） | 中 | 避免用户误以为可商用 | 低 | 无 | 无（纯文档） |
| D6 | 镜像以 root 运行、`go mod download || true` 吞错 | 低 | 最小权限、构建可失败 | 低 | 需要 `data_dir` 属主调整 | 改 UID 会影响已有数据目录权限 |
| D7 | 部署机上双实例与 6 个悬空镜像 | 中 | 排除双写 SQLite 的隐患，回收约 3.6 GB | 低 | 需要操作生产机授权 | 停错容器会中断录像 |
| D8 | `internal/httpapi` 的 `Live` 接口继续膨胀（现 30+ 方法） | 低 | 可测试性 | 高 | 需要拆分设计 | 大改接口会波及全部 handler 测试 |

---

## 十三、下一轮任务建议（含验收标准）

**T1（最高优先）真机部署与回扫命中率验证**
部署本轮构建到那台 fnOS 主机（保留旧容器与数据快照，可一键回滚），对同一批历史事件跑新旧两版回扫，记录：候选数、人脸数、`stored/merged/rejected` 分布、单次耗时、失败原因分布。
*验收*：有新旧对比表；`failed` 行都有 `last_error`；回滚演练成功一次。

**T2 CI 门禁补齐**
`ci.yml` 增加 `py -3 scripts/check_encoding.py`（或 Go 版等价物）、`govulncheck`、`go test -race ./internal/{store,runtime,httpapi,hub}/`。
*验收*：故意提交一个 GBK 文件与一个已知漏洞依赖，CI 必须红；正常提交必须绿。

**T3 会话与前端令牌安全**
加 CSP（至少 `default-src 'self'`），令牌改为短期 + 刷新或 HttpOnly Cookie（含 CSRF 令牌），会话 TTL 从 30 天收敛。
*验收*：`document.cookie` 取不到令牌；跨站 POST 被拒；正常使用无感。

**T4 回扫资源隔离**
在 T1 的数据基础上加令牌桶/并发上限，让回扫在预览/录制繁忙时自动降速。
*验收*：回扫进行中，实时预览首帧时间与录制丢帧率不劣化超过 5%；回扫总时长增幅可接受。

**T5 清理部署面**
确认两个容器的 `data_dir` 与端口归属，合并为一个实例，清掉 `<none>` 镜像。
*验收*：`docker ps` 只有一个 kanjia 实例；磁盘回收 ≥3 GB；录像与事件无缺口。

---

## 十四、附录

### 14.1 变更统计

```
 go.mod                                        |   2 +-
 go.sum                                        |   2 +
 internal/httpapi/handlers_cameras.go          |   1 +
 internal/httpapi/handlers_face_scan.go        |  43 ++-
 internal/runtime/face.go                      |  55 ++-
 internal/runtime/face_native.go               |  37 +-
 internal/runtime/face_scan.go                 | 527 +++++++++++++++++++-------
 internal/runtime/face_scan_test.go            |  76 +++-
 internal/runtime/face_store.go                |  22 +-
 internal/runtime/runtime.go                   |   4 +
 internal/store/face_candidates.go             |  92 ++++-
 internal/store/schema.sql                     |  30 ++
 internal/web/dist/assets/js/views/settings.js |  41 +-
 13 files changed, 747 insertions(+), 185 deletions(-)
（另有新增未跟踪文件：internal/store/face_scan_tasks.go、internal/store/face_scan_tasks_test.go）
```

### 14.2 新增表结构摘要

见 §6.2。字段语义：

| 字段 | 语义 |
|---|---|
| `state` | `pending` 待办 / `running` 已认领 / `done` 完成 / `failed` 放弃 |
| `attempts` | 已尝试次数，含租约回收后的重试 |
| `next_try_ms` | 下次可被认领的时间（退避） |
| `claimed_ms` / `claim_by` | 租约起点与持有者（`host:pid`），用于回收 |
| `model` | 产出结论时的模型名，换模型据此重排 |
| `last_error` | 失败原因（≤300 字），永久失败与重试耗尽都写这里 |
| `frames/faces/stored` | 该事件的产出统计 |

### 14.3 关键代码位置（本轮之后）

| 逻辑 | 位置 |
|---|---|
| 入队（幂等） | `internal/store/face_scan_tasks.go:83` |
| 认领（事务内 SELECT+UPDATE） | `internal/store/face_scan_tasks.go:130` |
| 租约回收 | `internal/store/face_scan_tasks.go:245` |
| 换模型重排 | `internal/store/face_scan_tasks.go:268` |
| 重试失败项 | `internal/store/face_scan_tasks.go:290` |
| 队列统计 | `internal/store/face_scan_tasks.go:308` |
| 回扫主流程 | `internal/runtime/face_scan.go:124` |
| 单任务执行与结论写入 | `internal/runtime/face_scan.go:226` |
| 单事件扫描 | `internal/runtime/face_scan.go:283` |
| 永久失败分类 | `internal/runtime/face_scan.go:437` |
| 重试入口 | `internal/runtime/face_scan.go:466` |
| 候选写入（先写后清） | `internal/store/face_candidates.go:40,190` |
| 清理保护（标注/归属） | `internal/store/face_candidates.go:307` |
| 带 generation 的缩略图 | `internal/runtime/face.go`（`saveFaceThumbGen`） |
| HTTP 入口 | `internal/httpapi/handlers_face_scan.go` |

### 14.4 脱敏日志摘录

```
# 部署机容器日志（只读摘录，2026-12-09）
msg="ai event" lens=<LENS-B>#1 id=8710 kind=person objects=1 score=0.8053…
msg="face: no face found" event=8710 lens=<LENS-B>#1 frame=960x960 persons=1 native=true ms=1680
msg="clip backfill" made=7 failed=0 skipped=1 bytes=1764978 ms=0
msg="clip backfill" made=6 failed=0 skipped=2 bytes=1926303 ms=0
msg="face: enrolled from candidate" candidate=189 person=<NAME>
WARN msg=http method=GET path=/api/persons status=401 ip=<LAN-CLIENT> err="invalid or expired token"
```

```
# 本轮测试（容器内）
ok  kanjia/internal/store     4.293s
ok  kanjia/internal/runtime   2.168s
ok  kanjia/internal/httpapi  12.207s
ok  kanjia/internal/web       0.004s
--- PASS: TestBackfillQueueCoversLongHistory (0.90s)
```

### 14.5 脱敏占位符

| 占位符 | 含义 |
|---|---|
| `<DEPLOY_HOST>` | 部署机地址（局域网/异地组网内网地址，本文不写） |
| `<LAN-CLIENT>` | 访问部署机的浏览器所在地址 |
| `<LENS-A>` / `<LENS-B>` | 摄像头镜头标识 |
| `<NAME>` | 人脸库里的人名 |
| `<PASSWORD>` | 任何口令（本文一律不出现） |

### 14.6 证据等级说明

- **真机**：部署机上的日志/命令输出，可在同一台机上复现。
- **单测**：仓库内测试用例，`go test ./...` 可复现。
- **源码**：静态阅读，给出文件与行号，读者可自行核对。
- 三者不混用：凡是只有源码证据的结论，本文不写"已验证"。

---

## 附：本轮未做、且明确不做的事

- 不重写媒体引擎、不动 FFmpeg 调用链（`internal/decode` 仅审计）。
- 不做大 UI 改版（前端只加了一个按钮与一段摘要文案）。
- 不引入 Redis/Kafka/K8s 等外部中间件（队列就在 SQLite 里）。
- 不恢复 SD 卡回放（`v0.32.0` 已撤回）。
- 不做车牌/ReID/LLM 检索、不做完整 iOS 客户端、不做分布式集群。
- 不发布版本、不打标签、不推送远端、不部署到生产机。
