# Round 05 审计报告：从代码到生产的一条链，哪里可信、哪里只到一半

审计对象：`main` @ `7ce53f2`，v0.36.2（已发布、已部署）
审计时间：2026-12-10
关联材料：`docs/audits/ROUND-05-REPORT.md`（工作记录）、`docs/audits/AUDIT-ROUND-04.md`、`docs/audits/MEDIA-PIPELINE-BASELINE.md`、`docs/production-runbook.md`

---

## 1. 范围与结论

这一轮审计的不是"有没有按计划做事"，而是**发布出去的那三个版本在生产上到底靠不靠得住**。因此证据分级按"能复现的代码/测试"与"只发生过一次的现场"分开写。

结论：**有条件通过**。

- 代码侧：7 个确认缺陷全部修复，均有失败-通过的测试（KJ-R05-001 除外，见 §2 的证据分级），门禁 8 项全绿，558 个测试通过。
- 交付侧：三个版本都发布了、都部署了，生产录像在跑，`restarts=0`。
- 唯一的 P1（38 分钟静默停录）根因清楚、修复有对照测试、部署后 0 次触发——但**只用一台摄像头的一次现场证明过它会发生**，无法证明它在所有会话形态下都不会再出现。
- 未验证项集中在"时长"与"负载"：2 小时、24 小时、带载配对、100 次重连口径，全部 NOT RUN。这不是遗漏，是这一轮明确把它们划成上线后观察项。

给下一个审计者的建议：不要重读结论，直接照 §5 的命令跑一遍，然后看 §4 的未验证清单——那里的每一条都可能变成下一条 P1。

---

## 2. 确认缺陷（KJ-R05-001 … 007）

| 编号 | 级别 | 一句话 | 证据等级 | 状态 |
|---|---|---|---|---|
| KJ-R05-001 | P1 | 一台双镜头摄像头静默停录 38 分钟，日志无错误 | **现场 + 单元测试**：现场是单次生产事件；根因由代码阅读确认；修复由对照测试证明（把上限改回 24h 即失败） | 已修（v0.36.2） |
| KJ-R05-002 | P1 | 无 IDR 的流会把单个文件写到磁盘满 | 单元测试 | 已修（v0.36.1） |
| KJ-R05-003 | P2 | `writeFrame` 内重复的断流判断在持锁状态下调用加锁的 `Close` | 代码审查；**实测不可达**（还原旧代码后测试仍通过） | 已删除 |
| KJ-R05-004 | P2 | 保留清理先删文件后删行，崩溃窗口留下孤儿索引行 | 代码审查 + 生产实测计数（3276 行指向缺失文件） | 已修（顺序反转）；历史行待 reconcile |
| KJ-R05-005 | P3 | 后台回扫启动无日志，无法区分"队列空"与"没起来" | 部署日志 | 已修 |
| KJ-R05-006 | P2 | 首个 v0.36.0 镜像起空库并创建新管理员 | 现场（已回滚）+ 配置优先级代码确认 | 已修 |
| KJ-R05-007 | P3 | `max_segment_mb` 为 0 时 `Validate` 拒绝 | 测试红→绿 | 已修 |

### KJ-R05-001 的完整链条（本轮唯一需要读懂的一条）

1. **现象**：11:05:33 起，`14e50f073c83a0d2` 的两个镜头同时停止产生分段与运动事件；另一台 `4f83d53103567a43` 正常；无 ERROR，无 WARN，无重启。
2. **排除**：不是摄像头掉线（`camera status=4`，Hub 仍在收帧）；不是磁盘（剩余 693 GB，其它摄像头在写）；不是录像器（`recorder write failed` 一次都没出现）；不是 AI（AI 与录像共享同一订阅者，两者同时停说明问题在上游投递）。
3. **定位**：`internal/hub/hub.go` `offer()` 在订阅者队列满时丢帧并把该订阅者标成 `behind`；`pump()` 对 `behind` 的订阅者只投关键帧。米家摄像头只在**会话建立时**发一次 IDR（`quality=hd` 的 P2P 通道尤其如此），此后不再自发关键帧。于是 `behind` 永远等不到关键帧。
4. **为什么之前没被发现**：`StallAfter`（10 秒无帧即重连）只在**帧停止到达**时触发；这里帧一直在到达，只是订阅者一直在被跳过。
5. **修复**：`KeyframeAfter`（默认 30 秒）。`pump` 的 ticker 里检查"最早一次落后距今多久"，超时则强制重连上游——这是唯一能让摄像头重新发 IDR 的手段。关键帧一到就清零；继续丢帧不会推迟截止时间（否则持续慢消费者会把看门狗饿死）。
6. **代价**：一次误触发 = 一次会话重启 ≈ 1–3 秒的录像缺口。因此门限取 30 秒，远大于正常的队列恢复时间（实测丢弃后 1 秒内即可恢复）。
7. **残余风险**：如果某个摄像头的关键帧间隔天然超过 30 秒（极低码率/静止画面），且期间恰好发生过一次丢弃，会被误判为重连。当前三台摄像头实测 GOP 2 秒，未出现。

---

## 3. 被证伪或降级的怀疑

| 怀疑 | 结论 | 依据 |
|---|---|---|
| `writeFrame` 的重复断流判断会导致死锁（P0） | **证伪**，降为"不可达的死代码" | 把旧行还原后 `TestGapClosesOnceWithoutBlocking` 仍通过；`Write` 在调用 `writeFrame` 之前已处理断流 |
| 分段字节上限会改变现有录像行为 | 不影响 | 生产分段约 5 分钟 / 5–7 MB，距 1 GB 上限两个数量级 |
| 升级会触发全库人脸重扫 | 不会 | 生产 `face_scan_tasks` 在升级后为空；`RequeueFaceScanTasksForModel` 跳过 `model=''` 的行 |
| 升级会静默认领旧特征 | 不会 | 生产日志 `legacy vectors await confirmation … vectors=14`；需要管理员显式 `POST /api/faces/model/adopt` |
| 存储身份会在重启后被重新记录 | 不会 | v0.36.1/2 日志为 `verified` 而非 `recorded` |
| 迁移会破坏旧库 | 未发生 | 迁移只加表/加列/加索引；升级后 `quick_check ok`，persons/faces/labels 计数不变 |
| 发布资产与源码对不上 | 不会 | 三个 tag 的二进制 `-version` 均指向对应 commit；镜像由同一 `--build-arg` 构建 |

---

## 4. 未验证清单（按风险排序）

1. **长时间不重启的行为**：v0.36.2 部署至今不足 2 小时；24 小时未开始。RSS/FD/goroutine 是否缓慢增长没有数据。
2. **带载下的录像优先**：生产当前 3 台摄像头、4 个镜头、偶发 1 个观看者。没有"多观看者 + AI 回扫 + 高 CPU"的对照数据，`dropped` 在生产只在启动瞬间出现过个位数。
3. **重连口径**：Round 04 用"录像字节计数器"判断断流，100 次里 45 次无法判定；本轮未改口径。
4. **主辅码流**：未实施，`Role` 仍是无消费者的字段。
5. **保留与索引的完整闭环**：删除顺序已反转，但历史 3276 条孤儿行仍在；`ReconcileRecordings` 未在生产跑过。
6. **模型指纹变更路径**：生产未换过模型文件，`changed`/隔离路径只有存储层测试。
7. **RTSP 路径**：生产无 RTSP 摄像头，参数集修复只在合成实验室验证过。
8. **浏览器端**：本轮无前端改动，未跑 E2E；Round 04 的 17 项不代表本轮。
9. **回滚演练**：只做了"故障即回滚"（KJ-R05-006），没有做过"升级后功能异常 → 回滚 → 数据是否一致"的完整演练。

---

## 5. 复验命令（可直接粘贴）

```bash
# 代码门禁
python3 scripts/check_encoding.py
python3 scripts/check_secrets.py --all
python3 scripts/check_js_syntax.py
go build ./... && go vet ./... && go test -count=1 -p 4 ./...
go test -count=1 -v ./... | tail -20            # 期望 558 PASS / 0 FAIL / 6 SKIP
go test -race ./internal/hub ./internal/recorder ./internal/runtime ./internal/store ./internal/httpapi

# KJ-R05-001：把看门狗门限改回 24h 应当失败
go test ./internal/hub/ -run TestStarvedConsumerForcesAReconnect -v
# KJ-R05-002
go test ./internal/recorder/ -run 'TestSegmentStopsAtTheByteCeiling|TestGapClosesOnceWithoutBlocking' -v

# 生产（只读）
prod.py "sudo:docker exec kanjia /opt/kanjia/kanjiad -version"
prod.py "sudo:docker ps --filter name=kanjia --format '{{.Status}} {{.Image}}'"
prod.py "sudo:docker logs --since 30m kanjia 2>&1 | grep -c 'no keyframe since'"   # 期望 0
prod.py "sudo:docker logs --since 30m kanjia 2>&1 | grep -E 'record_gap|recorder write failed' | tail"
```

`prod.py` 与凭据均在仓库之外（`%USERPROFILE%\.kanjia\`），仓库内不应出现任何口令。

---

## 6. 数字与证据索引

| 数字 | 出处 |
|---|---|
| 558 PASS / 0 FAIL / 6 SKIP | `go test -count=1 -v ./...` 末次运行 |
| 724 文件 / 0 编码问题 | `scripts/check_encoding.py` |
| 6149 项 / 0 凭据发现 | `scripts/check_secrets.py --all` |
| 3276 孤儿索引行 / 3412 行 / 137 文件 | 生产 DB 只读查询，lens `4f83d53103567a43#1` |
| 38 分 15 秒 | 生产 `record_gap` 告警文本 |
| 备份 11,714,560 B / 11,722,752 B | `VACUUM INTO` 产物与 sha256 |
| 三次部署 10:52:23 / 11:43:42 / 11:58:03 | 容器启动时间 |
| `sha256=4c06341c33c2` | 生产日志与主机侧 `sha256sum` 双向核对 |

---

## 7. 下一个审计者该盯的五件事

1. **看门狗误触发率**：30 秒门限在真实米家会话上的代价。若某天日志里 `no keyframe since` 频繁出现，说明门限太紧或上游行为变了。
2. **`record_gap` 与新告警的因果关系**：本轮把"静默停录"变成了"可见的重连"，要确认它没有变成"频繁可见的重连"。
3. **孤儿索引行的清理**：`ReconcileRecordings` 只删索引不动文件，但需要在生产上跑一次并核对"文件数 = 索引行数"。
4. **保留策略与缺口归因**：正常清理不应产生 `unexplained` 缺口；`cmd/kjcover` 的归因是否与删除顺序改动一致。
5. **发布资产的可追溯性**：镜像未入 registry，靠 `docker save` 分发。下次部署前必须核对 tar 的 sha256 与 Release 记录，否则"部署的是哪份代码"会失真。

---

## 8. 对 Round 06 的输入

不需要新的架构判断，需要的是**时间与负载**：

- 让 v0.36.2 连续跑 24 小时并采集 RSS/goroutine/FD/FFmpeg 数量曲线；
- 在同机、同摄像头、同负载下做一次 A/B（v0.36.0 与 v0.36.2），确认看门狗没有引入额外重连；
- 补 10–20 次受控重连，用会话代次而不是字节计数器计时；
- 在生产跑一次 `ReconcileRecordings`（只删索引），核对文件数与行数。

这四条做完，v0.36.x 才算真正"跑稳"，也才有资格谈主辅码流这种优化。
