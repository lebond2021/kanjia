# Kanjia NVR Round 03 审计报告

> 面向外部审计者。只写「查了什么、凭什么这么判、还有哪些没查」，不写工作流水。
> 本轮实施细节见 `docs/audits/ROUND-03-REPORT.md`；上一轮见 `docs/audits/AUDIT-ROUND-02.md`。

## 1. 审计范围与结论

| 项 | 内容 |
|---|---|
| 代码基线 | HEAD `f9911af`，工作树 `v0.35.1-dirty`（36 改 + 2068/−285，43 未跟踪） |
| 审计对象 | 人脸回扫任务链、录像写入路径、模型身份、文件对账、凭据与构建 |
| 方法 | 源码阅读 + 定向故障注入 + 真实进程（Docker/FFmpeg/Playwright）+ 门禁脚本 |
| 结论 | 代码层 2 个 P0 已确认并修复；1 个 P0（凭据）未闭环；发布判定 NO-GO |

**审计口径说明**：本轮所有「已修复」均指代码在工作树中已改并有失败前/通过后的测试，**不**代表已提交、已发布或已部署。

## 2. 发现清单

| ID | 级别 | 标题 | 状态 |
|---|---|---|---|
| KJ-R03-001 | P0 | 生产 SSH 口令曾在公开仓库历史中 | 未闭环（等轮换） |
| KJ-R03-002 | P0 | 租约过期的执行者仍可写业务数据 | 已修复 |
| KJ-R03-003 | P0 | 录像目录无挂载身份校验，卷卸载后写系统盘 | 已修复 |
| KJ-R03-004 | P1 | 重试换文件名使唯一索引失去幂等作用 | 已修复 |
| KJ-R03-005 | P1 | 模型身份只有名称，同名替换后特征静默混用 | 已修复 |
| KJ-R03-006 | P2 | 空闲状态显示为「后台未运行」 | 已修复 |
| KJ-R03-007 | P2 | 失败时用户看到英文错误码 | 已修复 |
| KJ-R03-008 | P2 | 无文件对账能力 | 已实现 |
| KJ-R03-009 | P2 | 维护脚本用 echo 传口令给 sudo | 已修复 |
| KJ-R03-010 | P3 | 探针脚本硬编码内网地址 | 未处理（记债） |

### KJ-R03-001 凭据泄露（P0，未闭环）

**事实**：`scripts/_sftp_speed.py` 硬编码主机、用户名与 SSH 口令，该文件自首个提交 `8bfe7bc` 起存在；仓库可匿名访问。

**证据**：`scripts/check_secrets.py --history` → 2 命中（`8bfe7bc`、`911524e`，规则 `assigned-secret`）；工作树扫描 0 命中。

**已做**：文件改为环境变量；5 个同类 `echo|sudo -S` 脚本改为 stdin 传口令；CI 与 pre-commit 接入扫描；`SECURITY.md` 写明处置顺序。

**未做**：轮换口令、历史重写。前者只能由所有者执行；后者会改变所有 commit id，需单独授权。

**判定依据**：`--history` 命中即为有效凭据暴露，与「内网」无关——口令本身可被用于任何可达路径。

### KJ-R03-002 过期执行者越权（P0，已修复）

**修复前**：`scanEvent` 先写文件、插候选、删旧候选、改 `face_status`，最后才校验令牌。租约过期的执行者可以留下完整且看起来正确的结果。

**修复后**：四步合并为 `Store.CommitFaceScan` 单事务，事务第一条语句校验 `state='running'` 且 `claim_token` 匹配，不匹配整体回滚；文件写在事务外，失败时由调用方删除。

**验证**：`TestStaleExecutorCannotCommitBusinessWrites`（A 挂起→B 完成→A 提交被拒，原有行保留、`face_status` 为空）、`TestStalePassLeavesNoFilesOrRows`（磁盘无残留）。

**残余**：租约不续期。当前单任务耗时远小于 10 分钟，超时会被当作中断重来（幂等保证不重复），语义安全。

### KJ-R03-003 挂载身份（P0，已修复）

**修复前**：`recorder.open()` 直接 `os.MkdirAll`；卷卸载后目录仍在（在父文件系统上），录像写进宿主机系统盘。分类器也只看 `os.Stat`，把「没挂上」判成「录像被删」并永久放弃。

**修复后**：启动记录录像根的 `st_dev`，开新分段前比对，不一致拒绝开段；分类器把 `Moved` 映射为 `mount_missing`（blocked，30 分钟后重试，非终态）；成功解码一帧即刷新记录（解码成功证明卷在位）。

**为什么用设备号**：overlayfs 会复用 inode，inode 不能证明「同一个文件系统」；`st_dev` 可以。

**验证**：`TestStorageMoveIsDetectedByDevice`、`TestRootCheckBlocksASegmentOnAnotherDisk`（断言根目录为空）、`TestMovedVolumeClassifiesAsMountMissing`。

### KJ-R03-004 幂等（P1，已修复）

**修复前**：唯一索引 `(event_id, thumb_path)`，重试生成新 generation 文件名 → 同一张脸两行。

**修复后**：`vec_hash`（128 位向量 SHA256 截断）+ `UNIQUE(event_id, vec_hash) WHERE vec_hash <> ''`；被忽略的插入把文件记为 orphan 并删除。

**验证**：`TestRetryWithANewGenerationIsIdempotent`（同向量新路径 → inserted 0、orphan 被删、库里 1 行）。

**边界**：模型更换后同一张脸的向量会变，旧候选不会被新扫描去重——这是模型身份问题的下游影响，见 KJ-R03-005。

### KJ-R03-005 模型身份（P1，已修复）

**修复前**：`ModelName()` 只返回 `arcface-r50` / `sface-128`（描述维度），同名同维文件替换后新旧向量混在一个空间比较。

**修复后**：加载时流式 SHA256（1 MB 缓冲，不整读内存），缓存在 `Engine`；`faces.model_fp` + `face_model_state` 记录状态；指纹变化时旧向量隔离（不删除），`KnownFaces` 只返回当前指纹向量；未知身份退回按名称匹配并显式标记 unknown。

**验证**：`TestIdentitySeparatesSameSizeDifferentTail`（同大小同前 1 MB 不同尾 → 哈希不同，直接否掉前缀哈希方案）、`TestChangedModelQuarantinesInsteadOfMixing`（`KnownFaces` 1 条、`FaceModelSplit` 2/1/1、`ListFaces` 仍 2 行）。

**未验证**：没有真实 `.onnx`，替换场景是字节流模拟。真实模型演练列入 Round 04。

### KJ-R03-006/007 前端语义（P2，已修复）

两者都是**浏览器 E2E 发现**的，不是静态审查发现的：

- `worker.running` 在空闲时为 false，页面渲染成「后台未运行」，与事实（worker 在跑、只是没活）相反。修复：状态增加 `loop` 字段，文案分四档。
- 失败时 toast 显示 `scan_failed`：处理器把机器码写进 `error`，前端把它当文本。修复：`{"error": 人类可读文本, "code": "scan_failed"}`。

**方法论意义**：语法检查与接口契约测试都发现不了这类问题，因为字段都在、类型都对，只是语义错。

### KJ-R03-008 文件对账（P2，已实现）

只读 dry-run，覆盖 `faces.thumb_path` 与 `face_candidates.thumb_path` 两个引用来源；`.tmp` 归入临时、越界符号链接归入 escaped、样本只给 basename 与行号；无删除入口（`dry_run:false` → 400）。

**验证**：3 个 runtime 用例 + 1 个 httpapi 用例（admin 200 / viewer 403 / 拒绝删除）。

### KJ-R03-009/010 脚本凭据与地址（P2/P3）

5 个脚本的 `echo … | sudo -S` 改为 SSH 通道 stdin（口令不出现在远端命令行，`ps` 看不到）。约 170 个探针脚本仍硬编码内网地址，属拓扑泄露，本轮只登记。

## 3. 被证伪的外部审计风险

| 外部提法 | 核查结果 | 依据 |
|---|---|---|
| 「worker 可能只是 HTTP 请求的副作用」 | 不成立 | `Start()` 常驻 goroutine；`TestWorkerDrainsQueueWithoutAClient` 全程无 HTTP；soak 中 `worker.loop` 恒为 true |
| 「一个用户常开实时页面会让回扫永久停摆」 | 不成立（有 10 分钟封顶） | `TestAPersistentViewerCannotStarveTheQueue` |
| 「重试会重复入库」 | 成立但仅限旧代码 | 已由 `vec_hash` 修复并有测试 |
| 「模型指纹用前缀哈希即可」 | 方案被证伪 | 同大小同前 1 MB 的两文件哈希相同 → 前缀哈希无法区分，故用完整流式 SHA256 |
| 「claim token 只要保护任务状态就够」 | 不成立 | 业务写入全部在令牌校验之前，已改为事务内校验 |
| 「目录存在即挂载正常」 | 不成立 | 卸载后目录仍在父文件系统，已改为设备号比对 |
| 「mtime 可以作为永久失败判据」 | 不成立 | 分段未关闭与文件损坏都会表现为 `moov atom not found`，只能用 mtime 辅助区分「还在写」 |

## 4. 未验证清单（14 项）

| # | 未验证项 | 原因 |
|---|---|---|
| 1 | 真实摄像头取流 | 环境无摄像头 |
| 2 | 真实 ONNX 模型推理 | 仓库不含 `.onnx` |
| 3 | 真机回扫命中率 | 依赖 1、2 |
| 4 | A/B 对照 | 需要生产快照授权 |
| 5 | 首帧 P95 劣化 | 需要真实播放链路 |
| 6 | AI 端到端延迟 P95 | 需要模型与摄像头 |
| 7 | 录像缺口统计 | 需要真实录像 |
| 8 | 2 小时长跑 | 没有带载条件 |
| 9 | 24 小时长跑 | 同上 |
| 10 | 生产灰度与回滚 | 未授权 |
| 11 | 线上 CI | 无推送权限 |
| 12 | Android/TV 客户端 | 无构建环境 |
| 13 | 模型替换真实演练 | 无模型文件 |
| 14 | 135 GB 镜像可回收量 | 未授权清理 |

**这些项一律记 NOT RUN / BLOCKED，不用「应该没问题」代替。**

## 5. 复验清单（给下一位审计者）

按顺序执行，每步都能独立复现结论：

```bash
# 1) 工作树凭据（应 0 命中）
python3 scripts/check_secrets.py

# 2) 历史（应仍 2 命中，直到历史被重写）
python3 scripts/check_secrets.py --history

# 3) 全量门禁（容器内；缺 node/ffmpeg/docker 记 SKIP 不记 PASS）
docker run --rm -v "$PWD:/src" -w /src -e CGO_ENABLED=1 -e GOFLAGS=-mod=mod \
  golang:1.26-bookworm bash scripts/gate.sh

# 4) 幂等与过期执行者（最关键的两个 P0/P1 回归）
go test -run 'TestStaleExecutor|TestRetryWithANewGeneration|TestStalePassLeavesNoFilesOrRows' ./internal/store/ ./internal/runtime/

# 5) 挂载身份
go test -run 'TestStorage|TestRootCheck' ./internal/runtime/ ./internal/recorder/

# 6) 模型身份
go test -run 'TestIdentity|TestChangedModel|TestLegacyVectors' ./internal/face/ ./internal/store/

# 7) 浏览器 E2E（需要 kanjia 镜像与 playwright 镜像）
python3 runs/r03/e2e_faces.py   # 期望 17/17

# 8) 队列规模（打印 EXPLAIN QUERY PLAN）
go test -run TestQueueScale -v ./internal/store/
```

复验时的**判定陷阱**：

- 看到 `ok` 不等于全部通过——`-v` 计数里要确认 `SKIP` 是哪些；`TestFrameAt*` 在没有 ffmpeg 的环境必然 SKIP。
- `check_secrets.py` 退出码 2 表示「扫描没跑成」，不是「干净」。
- `go test ./...` 的缓存会让改动后的结果失真，加 `-count=1`。
- 队列吞吐数字不是回扫吞吐：认领 0.3 ms/行 与「一次回扫要 1.6 s」不矛盾，因为后者是 ffmpeg + 推理。

## 6. 对下一轮的审计建议

1. **不要**再把人脸回扫当成无限重构对象。本轮已把「过期写入、幂等、挂载身份、模型身份、对账」五件事收口，再有改动应当由实测缺陷驱动。
2. 下一轮审计重点应转向**米家 MISS/MIoT 会话与录像可靠性**——那是目前唯一没有经过系统性故障注入的 P0 级链路（断流、重连、分段关闭、保留策略互相踩）。
3. 对「凭据已轮换」的核实应当是**独立证据**（如轮换后的一次成功密钥登录记录），而不是口头确认。
4. 发布判定请沿用分阶段口径：本地通过 ≠ 可灰度 ≠ 可发布 ≠ 已授权。
