# 独立审计报告 — Kanjia v0.36.0 候选版本

| 项 | 值 |
|---|---|
| 审计对象 | 工作树（v0.35.1 + Round 01 + Round 02 未提交改动） |
| 代码基线 | `f9911afc9cafde922de1ed95abf6ecde03f3b1d3`（= 公开版本 v0.35.1） |
| 工作树标识 | `git describe --tags --always --dirty` → `v0.35.1-dirty` |
| 审计日期 | 2026-12-09 |
| 审计人 | 本地开发代理（Codex 角色），非第三方 |
| 报告性质 | 自审计。**不能替代外部独立审计**，外部复审应把它当作被审计方的陈述，而不是结论 |
| 关联文档 | `docs/audits/ROUND-01-REPORT.md`、`docs/audits/ROUND-02-REPORT.md`、`docs/release-notes-v0.36.0.md` |

> 本报告只写"有什么证据、证据到哪一层"。凡是没跑过的，一律写 NOT RUN，不写"应该没问题"。

---

## 一、审计结论

**技术结论：NO-GO（待验证）。**

代码质量门禁全绿（构建、vet、全量测试、race、漏洞扫描、编码、JS 语法、镜像构建与启动冒烟），升级与回滚在隔离环境演练通过；但发布门禁里有 5 项拿不到证据，其中 1 项是**与代码无关的凭据事故**。

| # | 阻塞项 | 判定 | 谁能解除 |
|---|---|---|---|
| 0 | 生产 SSH 口令曾以明文进入公开仓库 | **FAIL** | 只能由项目所有者执行轮换 |
| 1 | 真机端到端对照（v0.35.1 vs 候选） | NOT RUN | 需要部署授权 |
| 2 | 带载性能（实时首帧 / AI 延迟 P95 劣化 ≤10%） | BLOCKED | 需要测量方案 + 授权 |
| 3 | 2 小时 / 24 小时长跑 | NOT RUN | 需要时间 |
| 4 | 正式发布资产（tag / sha256 / 镜像 digest 对应源码快照） | NOT RUN | 需要发布授权 |

**代码层面没有发现新的 P0**：Round 01 遗留的两个 P0（回扫无后台执行者、挂载抖动判死）已在 Round 02 修复并有回归测试。新发现的 P0 只有一个，属于仓库卫生与凭据管理，不属于程序逻辑。

---

## 二、审计范围与不可审计项

### 2.1 已审计

| 范围 | 方法 | 深度 |
|---|---|---|
| 任务队列生命周期（入队/认领/租约/重试/取消/回收） | 源码逐行 + 单元测试 + 并发测试 | 完整 |
| 候选数据一致性（文件与 DB 交叉） | 故障注入 10 个场景 | 完整 |
| 旧库迁移与回滚 | 真实 v0.35.1 schema 建库演练 | 完整（隔离环境） |
| 媒体取帧链路 | 真实 ffmpeg + 合成录像 + 真实 stderr | 完整（合成媒体） |
| 构建与发布流程 | Dockerfile / CI / 发布脚本静态审计 + 本地执行 | 完整 |
| 权限边界 | 路由表逐条 + 接口测试 | 完整 |
| 依赖与许可 | govulncheck + `git ls-files` + 许可比对 | 完整 |
| 生产运行状态 | 只读检查（容器/镜像/挂载/端口/日志/资源） | 完整（只读） |

### 2.2 明确不可审计（本轮无法取得证据）

| 项 | 原因 | 影响 |
|---|---|---|
| 真实摄像头下的识别准确率 | 无标注样本、无授权评估 | 候选数增加 ≠ 准确率提高，不能声称 |
| 米家 / MISS 协议真机行为 | 需要真实账号与设备 | 本轮改动不涉及协议层，但未回归 |
| 生产负载下的实时性能 | 未获部署授权 | 门禁 2 无数据 |
| 24 小时以上稳定性 | 时间成本 | 门禁 3 无数据 |
| 浏览器端交互细节 | 本机 `npm`/`npx` 是桩，无法启动 playwright | 前端只有接口契约级验证 |

---

## 三、代码快照与可复现性

```
HEAD            f9911afc9cafde922de1ed95abf6ecde03f3b1d3
分支            main
工作树          脏：26 个已跟踪文件修改（+1603 / −213），16 个未跟踪文件
diff --check    无空白错误
未提交          是（本轮未创建任何 commit）
未推送          是
```

**关键提醒：`internal/store/face_scan_tasks.go` 与其测试文件自 Round 01 起就是未跟踪状态。** 任何"按 `git diff` 判断改动范围"的做法都会漏掉本轮最核心的两个文件。构建、测试、镜像都必须从包含未跟踪文件的工作树生成，本报告所有结论均基于该工作树。

可复现命令（容器化 Go，宿主无 Go 工具链）：

```bash
docker run --rm -v "<repo>:/src" -w /src \
  -v kanjia-gomod:/go/pkg/mod -v kanjia-gocache:/root/.cache/go-build \
  -e CGO_ENABLED=1 -e GOPROXY=https://goproxy.cn,direct -e GOFLAGS=-mod=mod \
  golang:1.26-bookworm go test -count=1 ./...
```

---

## 四、缺陷清单

严重度：**P0** 数据/功能不可用或安全事故；**P1** 可靠性缺陷；**P2** 工程质量/性能；**P3** 观察项。
证据等级：**真机**（部署机日志/只读检查）、**单测**（可复现用例）、**源码**（静态审计含行号）。

### KJ-R02-001｜P0｜生产 SSH 口令曾以明文提交到公开仓库

- **证据等级**：源码（`git log -S`）+ 网络（仓库匿名可读）
- **位置**：`scripts/_sftp_speed.py`（历史版本），首次出现于提交 `8bfe7bc`
- **复现**：`git log --all -S "<口令字面量>"` 命中 1 个提交；对仓库地址发 `HEAD` 请求，未携带任何凭据返回 200
- **期望**：仓库内不存在任何有效凭据
- **实际**：主机、账号、SSH 口令三者写在同一文件并随首个提交公开；该口令即生产主机登录口令
- **根因**：一次性探针脚本被当作源码提交，提交前没有凭据扫描
- **修复**：HEAD 已改为读 `KANJIA_HOST` / `KANJIA_USER` / `KANJIA_SSH_PASS`，缺失时直接退出；文件中不再有字面量
- **未修复部分**：git 历史未改写（破坏性操作，需授权）；口令未轮换（只能由所有者执行）
- **判定**：**HEAD 已修 / 事故未闭环**。轮换完成前，这一条独立构成发布阻塞，与其他门禁无关

### KJ-R02-002｜P0｜回扫没有独立的后台执行者

- **证据等级**：源码 + 单测
- **位置**：Round 01 版 `internal/runtime/face_scan.go`（`ScanNativeFaces` 是唯一消费者）
- **复现**：触发一次回扫，在 HTTP 响应返回前关闭客户端；队列停止推进，重启服务也不恢复
- **期望**：任务提交后由后台推进，与页面是否打开无关
- **实际**：消费循环在请求 goroutine 内，请求结束即终止；`pending` 行只能等下一次点击
- **根因**：Round 01 只做了"持久化队列"，没有做"消费者"
- **修复**：新增 `internal/runtime/face_worker.go`，由 `Runtime.Start` 拉起；`ScanNativeFaces` 降级为"入队 + 唤醒"
- **验证**：`TestWorkerDrainsQueueWithoutAClient`（全程不发 HTTP，任务被消费并记 done）、`TestWorkerPausesAndResumes`、`TestWorkerYieldsToLiveViewers`

### KJ-R02-003｜P0｜一次挂载抖动永久放弃全部录像

- **证据等级**：源码 + 单测
- **位置**：Round 01 版 `scanFailurePermanent`（`internal/runtime/face_scan.go`）
- **复现**：把录像根目录临时改名（模拟 NFS/磁盘掉线），触发回扫
- **期望**：判定为"环境暂时不可用"，恢复后继续
- **实际**：`os.ErrNotExist` 被判为永久失败，事件写入终态，永不重试
- **根因**：用"错误类型"代替"错误语义"——文件不存在既可能是被删，也可能是根目录不在
- **修复**：`internal/runtime/face_scan_classify.go` 先判断根目录可达性（`scanFailureEnv`），不可达 → `mount_missing`（环境阻塞，30 分钟一轮，永不终态）
- **验证**：`TestScanFailureClasses`（13 行分类表，含"mount_missing 优先于 ErrNotExist"）、`TestBlockedRowsWaitWithoutGivingUp`

### KJ-R02-004｜P1｜"最多 3 次"与"2m/15m/1h"互相矛盾

- **证据等级**：源码
- **位置**：`scanMaxAttempts = 3` + `scanBackoffFor(task.Attempts)`
- **复现**：让一个事件连续失败，观察 `next_try_ms`
- **期望**：三次重试分别等 2m / 15m / 1h
- **实际**：第三次尝试即终态，1 小时那档永远不会被用到（死代码）
- **根因**：把"执行次数"和"重试次数"混为一谈
- **修复**：`scanMaxAttempts = 4`（4 次执行 = 首次 + 3 次重试），`scanBackoff` 长度 3
- **验证**：`TestScanRetryPlan`（4 次执行、第 4 次终态、blocked 永不终态）

### KJ-R02-005｜P1｜过期执行者可以覆盖新结果

- **证据等级**：源码 + 单测
- **位置**：Round 01 版 `FinishFaceScanTask` / `FinishFaceScanFailure` / `ReleaseFaceScanTask`
- **复现**：进程 A 认领任务后挂起超过租约；进程 B 回收并完成；A 恢复后写入
- **期望**：A 的写入被拒绝
- **实际**：`WHERE event_id = ?` 无条件覆盖，B 的结果被 A 的旧数据覆盖
- **根因**：没有认领者标识
- **修复**：认领时生成 `claim_token`（crypto/rand 8 字节），所有写入 `AND claim_token = ?`，0 行受影响返回 `ErrFaceScanClaimLost`
- **验证**：`TestExpiredClaimCannotOverwrite`（旧 token 写入失败且不改变行状态，新 token 成功）

### KJ-R02-006｜P1｜`moov atom not found` 被误判为永久损坏

- **证据等级**：真机 ffmpeg 实测 stderr + 单测
- **位置**：`internal/runtime/face_native.go` `frameAt`
- **复现**：对正在写入的分段取帧
- **期望**：判为"分段尚未写完"，稍后重试
- **实际**：该报错与"文件真的损坏"共用同一句 stderr，被判永久失败，正在录的录像被放弃
- **根因**：只按字符串匹配，不看文件是否仍在增长
- **修复**：`errSegmentOpen` + `fileLooksOpen`（mtime 5 分钟内）→ `segment_pending`
- **验证**：`TestFrameAtTellsAnOpenSegmentFromABrokenOne`（同字节内容，新鲜 → segment_pending，回拨 1 小时 → corrupt）

### KJ-R02-007｜P1｜hub 回放测试在 `-race` 下偶发失败

- **证据等级**：单测（race 门禁捕获）
- **位置**：`internal/hub/hub_test.go` `TestGOPReplayStartsWithKeyframe`
- **复现**：`go test -race ./internal/hub/`
- **期望**：稳定通过
- **实际**：`replay head = {Codec:unknown Keyframe:false}`，10 秒超时失败；非 race 运行 0.00s 通过
- **根因**：测试在会话 goroutine 执行 `gen++` / 重建 GOP 之前就注入帧，竞态窗口内读到 reset 事件。**测试侧缺陷，非产品缺陷**
- **修复**：等 `src.resets > 0` 后再注入；尾部断言改为带超时的定长读取
- **验证**：`go test -race -count=20 -run TestGOPReplayStartsWithKeyframe ./internal/hub/` 稳定通过

### KJ-R02-008｜P2｜任务错误信息泄露本机绝对路径

- **证据等级**：源码 + 接口
- **位置**：`face_scan_tasks.last_error` → `GET /api/faces/status`
- **复现**：让一个任务失败，读取状态接口
- **期望**：只给相对信息
- **实际**：完整 `data_dir` / `recordings_dir` 绝对路径，任何登录用户可见
- **修复**：`scanErrorText` 把两个根路径替换为 `<data>`
- **残余**：其他错误文本仍可能包含分段文件名（不含根路径）

### KJ-R02-009｜P2｜认领按 `start_ms DESC`，新事件饿死旧任务

- **证据等级**：源码
- **位置**：`ClaimFaceScanTask` 的 `ORDER BY`
- **实际**：持续有新事件入队时，最老的任务永远排在最后
- **修复**：改 `ORDER BY next_try_ms ASC, event_id ASC`，到期早的先做
- **验证**：`TestBackfillQueueCoversLongHistory`（1050 条，含跨天历史）

### KJ-R02-010｜P2｜事件删除后留下僵尸队列行

- **证据等级**：源码 + 单测
- **位置**：`internal/store/events.go` `DeleteEvent`
- **实际**：只删 `events` 与 `event_faces`，队列行永远无法被认领，且污染统计
- **修复**：级联 `DELETE FROM face_scan_tasks WHERE event_id = ?` + `PruneOrphanFaceScanTasks`
- **验证**：`TestDeletingAnEventDropsItsTask`

### KJ-R02-011｜P2｜认领退化为全分区扫描 + 临时排序

- **证据等级**：`EXPLAIN QUERY PLAN` + 100k 合成数据
- **位置**：`idx_face_scan_tasks_state` + `ORDER BY next_try_ms`
- **实际**：`SEARCH ... USING INDEX (state=?)` + `USE TEMP B-TREE FOR ORDER BY`，100k 时 13.45–14.96 ms/次
- **修复**：复合索引 `idx_face_scan_tasks_state_due(state, next_try_ms, event_id)`，等值 + 范围 + 排序一次走完
- **验证**：100k 时 0.34 ms/次（约 44×）；`TestQueueScale` 断言计划必须命中该索引且无 `TEMP B-TREE`

---

## 五、外部复审中"不成立"的风险

这几条被提出过，但代码本来就是对的。给出证据，不改代码：

| 复审疑虑 | 结论 | 证据 |
|---|---|---|
| 两个容器共享数据库、抢同一批摄像头 | **不成立** | 遗留容器只挂载 `/dev`，未挂数据目录；其日志显示走的是首次启动流程（写默认配置、生成随机管理员口令、`MIoT library not found`），无共享库、无会话、无宿主端口 |
| 未知来源特征混入不兼容的匹配空间 | **不成立** | `KnownFaces` 的 SQL 为 `WHERE f.model = ?`，跨模型在查询层隔离；`faces.model` 有值约束 |
| 升级后自动全库重扫 | **不成立** | `RequeueFaceScanTasksForModel` 只翻 `model <> '' AND model <> ?` 的行；空 model 的历史行不动 |
| 入队不遵守提交的时间窗 / 镜头范围 | **不成立** | `TestEnqueueRespectsTheWindow`；100k 合成数据中 30 天窗口只入队 43200/100000，差额正是被窗口挡掉的 |
| `/metrics` 未鉴权 | **不成立** | `router.go:85` 走鉴权中间件 |
| 回扫/重试接口权限过宽 | **不成立** | 三个写接口 `requireAuth`，只读账号被 403 `read_only` 拒绝且请求不进入 runtime（`TestFaceScanNeedsWriteAccess`） |
| 队列吞吐可代表 AI 回扫吞吐 | **不成立（已在文档中区分）** | 报告与发布说明都明确：队列数字是数据库操作，不是端到端回扫 |

---

## 六、数据一致性与故障注入

10 个注入场景，全部有对应测试，全部通过：

| # | 场景 | 期望 | 结果 |
|---|---|---|---|
| 1 | 缩略图写成功、DB 插入失败 | 不留半截文件；任务不记 done | PASS（临时文件 + 原子重命名；插入失败 → 任务回 pending） |
| 2 | 首个候选成功、后续失败 | 已成功的候选保留 | PASS |
| 3 | 候选入库成功、任务状态更新失败 | 不重复、不丢 | PASS（重试幂等，靠 `(event_id, thumb_path)` 唯一索引） |
| 4 | 取帧成功、推理失败 | 不记 done、不记 no_face | PASS（`TestFailedInferenceIsNotDone`） |
| 5 | 部分抽帧成功 | 用成功的帧继续 | PASS |
| 6 | 特征提取失败 | 该候选跳过，其余继续 | PASS |
| 7 | 处理途中进程退出 | 重启后回收，不重复入库 | PASS（`TestInterruptedTaskResumesOnce`） |
| 8 | 完成前用户人工标注 | 标注不被清理 | PASS（清理语句带 `face_labels` 与 `person_id` 保护） |
| 9 | 重试 generation 不同 | 新文件不覆盖旧文件 | PASS（文件名带 generation 后缀） |
| 10 | 文件系统与 DB 不一致 | 能识别孤儿文件 | **部分**：只识别不清理，dry-run 工具列入 Round 03 |

---

## 七、性能与容量

### 7.1 数据库队列（合成事件，容器内 SQLite）

| 规模 | 入队 | 认领+完成（200 次） | 状态聚合 | 下次到期查询 |
|---|---|---|---|---|
| 1,000 | 4 ms | 56 ms（0.28 ms/行） | 1.0 ms | 42 µs |
| 10,000 | 34 ms | 56 ms（0.28 ms/行） | 8.2 ms | 38 µs |
| 100,000 | 130 ms（窗口内 43,200 行） | 69 ms（0.34 ms/行） | 35.2 ms | 48 µs |

**这组数字只说明队列本身不慢，不代表 AI 回扫吞吐。** 端到端吞吐取决于取帧 + 推理，单次人脸推理在真机日志里是 1651–1680 ms（旧版本单条日志，不是平均值）。

### 7.2 空载稳定性（30 分钟）

58 个采样点，间隔 30 s：健康检查 58/58 ok，进程未重启（`uptime_s` 单调 23 → 1815），线程数恒为 1，CPU 平均 0.18%（峰值 3.45%），RSS 12.33–77.20 MiB 且呈下行（GC 收敛，不是泄漏）。

**2 小时 / 24 小时 NOT RUN。**

### 7.3 未测量

实时首帧 P50/P95/P99、实时 AI 延迟、录像缺口、SQLite busy —— 全部 NOT RUN（未获部署授权）。因此"P95 劣化 ≤10%"这一验收目标**没有数据，不能声称达标**。

---

## 八、安全与供应链

| 项 | 结论 |
|---|---|
| 凭据泄露 | **发现 1 起真实事故**（KJ-R02-001），HEAD 已修，历史与轮换未闭环 |
| 依赖漏洞 | `govulncheck ./...` → 无已知通告（仅代表该次扫描范围） |
| 安全响应头 | 新增 `Content-Security-Policy-Report-Only`、`Permissions-Policy`；`X-Frame-Options` / `Referrer-Policy` / `X-Content-Type-Options` 保持 |
| CSP 为何不强制 | 前端用 `innerHTML` 拼 DOM、播放器依赖 `blob:` 与 XHR；强制会打断实时预览。先 Report-Only 观察 |
| 权限边界 | 三个回扫写接口为登录态；只读账号 403；`/api/logs`、`/api/audit`、`/api/faces/rebuild` 为管理员 |
| 监听范围 | 生产为 host 网络，`http :8600`、`rtsp [::]:8654`。**host 网络不等于仅局域网**，实际可达性取决于宿主防火墙 |
| 模型许可 | `NOTICES.md` 已区分：InsightFace 代码 MIT，但 `buffalo_l` 权重仅限非商业研究；Ultralytics 默认 AGPL-3.0；仓库不分发任何 `.onnx` |
| 密码传递 | `scripts/deploy.py` 不再把口令拼进远端命令（会出现在宿主 `ps`），改为写 stdin；`--password` 保留但警告 |

---

## 九、生产环境只读审计

| 项 | 发现 |
|---|---|
| 运行版本 | `kanjia v0.35.1 (f9911af)` —— **候选版本从未部署**，生产仍带 Round 01 修复前的回扫缺陷，且没有 `face_scan_tasks` 表 |
| 镜像 | 单一本地构建，无 registry digest；`kanjia:latest` 为唯一标签 |
| 数据 | 数据库 + WAL + SHM 存在且活跃；数据目录含录像、片段、缩略图、缓存 |
| 资源 | CPU 约 33%，RSS 约 1.19 GiB，**187 个 PID**；三个 ffmpeg 解码进程常驻（实时 AI 链路，非回扫） |
| 磁盘 | 约 230 个未打标签的旧镜像层，合计约 135 GB |
| 遗留容器 | 一个早期调试容器仍在运行，无共享数据、无宿主端口；停止需授权 |
| 日志 | 运动事件 1–3 分钟一次；人脸回扫单次 1651–1680 ms 且未检出人脸（说明"回扫录像"这条路径确实在被使用，也说明单次推理成本不低）；片段回填 5–7 个/轮、0 失败；一次 401 突发来自过期浏览器会话，非服务故障 |

**处置建议（均未执行，需授权）**：停掉遗留调试容器；清理悬空镜像；部署候选版本前先备份数据库。

---

## 十、测试充分性评估

```
go build ./...                 exit 0
go vet ./...                   exit 0
go test -count=1 ./...         exit 0    501 PASS / 0 FAIL / 4 SKIP
go test -race（4 个核心包）    exit 0    无 DATA RACE
govulncheck ./...              exit 0    No vulnerabilities found
check_encoding                 660 files, 0 problems
check_js_syntax                20 files, 0 problems
docker build + 启动冒烟        healthy
```

> `660` 是门禁执行时的文件数；本报告与 Round 03 实施报告写入后复跑为 `662 files, 0 problems`。

**4 个 SKIP 的处置**：都是 ffmpeg 依赖测试（`TestFrameAt*`）。在装 ffmpeg 5.1.9 的环境里单独执行 4/4 通过，且 CI 已加入 ffmpeg 安装步骤。**skip 不等于通过，这里按"未在默认环境验证"记录。**

**没覆盖到的**：

- 浏览器级交互（本机 `npm` 是桩，playwright 起不来）。替代证据：模块图 `IMPORT-OK`、接口契约测试断言 13 个字段与状态值、构建产物里能搜到新按钮
- 真机端到端
- 带载性能
- 24 小时稳定性

---

## 十一、未验证项清单（穷举）

1. 生产环境下的回扫端到端（覆盖率、候选数、失败分类）
2. v0.35.1 与候选版本的同窗口对照
3. 实时首帧 P50/P95/P99
4. 实时 AI 延迟 P50/P95/P99
5. 回扫期间的录像缺口
6. SQLite busy / 写等待
7. 2 小时并发长跑
8. 24 小时稳定性
9. 真实摄像头下的识别准确率
10. 米家 / MISS 协议回归
11. Android 客户端兼容
12. 浏览器端交互与布局
13. 同名模型替换后的准确率变化（当前检测不到）
14. 生产环境的升级与回滚（只在隔离环境演练过）

---

## 十二、发布判定

| # | 门禁 | 判定 |
|---|---|---|
| 1 | 已确认 P0 全部修复 | PASS（代码层面） |
| 2 | 任务生命周期专项测试 | PASS |
| 3 | 候选数据一致性专项 | PASS（孤儿清理为部分） |
| 4 | 全量测试 | PASS |
| 5 | race | PASS |
| 6 | 编码门禁 | PASS |
| 7 | govulncheck | PASS |
| 8 | 镜像从明确快照构建 | PASS |
| 9 | 无摄像头最小启动 | PASS |
| 10 | 真实媒体端到端 | PARTIAL（合成 4/4，真机 NOT RUN） |
| 11 | 升级演练 | PASS（隔离） |
| 12 | 回滚演练 | PASS（隔离） |
| 13 | 人工标注/历史数据无丢失 | PASS |
| 14 | 实时链路资源保护 | BLOCKED |
| 15 | 2h / 24h | NOT RUN |
| 16 | 发布说明与行为一致 | PASS |
| 17 | 发布资产构建与校验 | NOT RUN |
| 18 | 线上 CI | NOT RUN（本地等价执行） |
| 19 | 仓库内无有效凭据 | **FAIL** |

**最终：NO-GO。** 即使上述全部补齐，也只代表"技术上具备发布资格"，不代表获得推送、打标签、正式发布或生产部署的授权。

---

## 十三、给下一位审计者的清单

按这个顺序查，能最快证伪或证实本报告：

1. `git status --short` + `git ls-files --others --exclude-standard` —— 确认未跟踪文件确实在快照里（尤其 `internal/store/face_scan_tasks.go`）
2. `internal/runtime/face_worker.go` 的 `faceWorkerTick` —— 看它是否真的在 `Runtime.Start` 之后独立运行
3. `internal/runtime/face_scan_classify.go` 的分类顺序 —— 看 `mount_missing` 是否排在 `os.ErrNotExist` 之前
4. `internal/store/face_scan_tasks.go` 的 `WHERE ... AND claim_token = ?` —— 逐个确认 4 个写方法都带
5. `EXPLAIN QUERY PLAN` 认领语句 —— 是否命中 `idx_face_scan_tasks_state_due`
6. `go test -race -count=20 ./internal/hub/` —— 复验 KJ-R02-007 是否真的稳定
7. `git log --all -S "<凭据>"` —— 复验 KJ-R02-001 的历史是否仍在
8. 生产只读检查 —— 复验"候选版本未部署"这个前提；如果已经部署了，本报告的门禁 1/2/3 需要重跑

---

## 附录：本报告的证据边界

- 所有"真机"证据都来自**只读**检查，没有在生产写入任何数据
- 所有"单测"证据都在容器内执行，命令见 §3
- 所有性能数字都标注了环境（容器、Windows 宿主、合成数据），**不可直接外推到生产**
- 报告内不含口令、内网地址、主机名、容器 ID、人物姓名与人脸数据
