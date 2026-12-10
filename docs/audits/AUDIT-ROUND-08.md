# AUDIT-ROUND-08 — 统一问题登记册与审计结论

生成时间：2026-12-10 19:45 CST（Asia/Shanghai）
代码基线：`aa1b6eb`（tag `v0.36.6`），生产运行 v0.36.6
登记规则：继承历史 ID，同一问题不重复编号；字段固定；证据等级分 **生产确认 / 复现确认 / 源码推断 / 可疑现象 / 未验证**。

---

## 1. 本轮结论

| 项 | 判定 |
|---|---|
| 代码正确性（本轮改动） | **通过**：30 包全绿，race 干净，21 个新用例含 4 组修复前失败/修复后通过对照 |
| 可发布 | **通过**：v0.36.5 / v0.36.6 已发布，资产可追溯，pre 12 / post 20 项检查全 PASS |
| 初次生产验收 | **通过**：v0.36.6 启动无空库、3 路连接、关键帧 547–1602 ms、三镜头在录、0 ERROR |
| 长期稳定性 | **INCOMPLETE**：v0.36.6 只运行了约 7 分钟；不得以 v0.36.4 的 3 小时代替 |
| 录像可靠性（历史窗口） | **有条件通过**：kjcover 复算 95.1% / 95.1% / 99.8%，最长缺口 2292 s 属 v0.36.2 已修版本 |

**本轮最重要的一句话**：告警说“23 分 57 秒没有录像”时，录像其实 12 分钟前就已经在写了——问题不在录像，在判断录像的方法；同理，“媒体恢复了 71 秒”也不是“录像断了 221 秒”，中间隔着一个关键帧。

---

## 2. 本轮新登记

### KJ-R08-001 — 长 GOP 首次起播仍有 4 条 POC 告警

| 字段 | 内容 |
|---|---|
| 发现来源 | 实验室验证（开 GOP HEVC，10 s GOP） |
| 环境 | `kanjia:r08e`（v0.36.6 开发构建），2 路合成流 1280x720，MediaMTX 1.11.3 |
| 观察窗口 | 2026-12-10 18:50–19:10 CST |
| 频次 | 4 个会话中 1 个出现 4 条；后续 3 个会话 0 条 |
| 预期 | 起播后无解码错误 |
| 实际 | `live: ffmpeg output … err="[hevc] Could not find ref with POC -4/-6/-8/-10"` |
| 业务影响 | 该会话前约 0.4 s 画面异常；不影响录像与 AI |
| 严重度 | P3 |
| 证据等级 | 复现确认（不稳定复现） |
| 证据 | `runs/r08/live_boundary.py` 输出、容器日志（已脱敏） |
| 根因 | **未定论**。已确认 RASL 过滤生效（日志有 `live: open GOP start, dropping leading pictures`），怀疑首帧前后的缓存边界仍带入引用前 GOP 的帧 |
| 状态 | OPEN |
| 修复建议 | 在 hub 侧一次性诊断：记录订阅者收到的前 8 个访问单元的 NAL 类型序列与 POC，确认漏过的是 RASL 还是引用 RASL 的 TRAIL |
| 验收标准 | 10 s 开 GOP 连续 20 个会话，POC 告警 0 条 |

### KJ-R08-002 — 生产上有一个跑了 3 天的游离容器

| 字段 | 内容 |
|---|---|
| 发现来源 | 主动巡检 `docker ps -a` |
| 环境 | 生产主机，容器 `distracted_nobel`，镜像 `kanjia:latest`（`sha256:06e2171e40c7…`），创建于 2026-12-07T06:51:31Z |
| 观察窗口 | 发现于 2026-12-10 17:50 CST |
| 频次 | 1 个 |
| 预期 | 生产只运行 compose 管理的 `kanjia` 容器 |
| 实际 | 一个 `--rm` 容器以 v0.27.3-1-g1032e7e 运行 `/opt/kanjiad -config /vol5/1000/kanjia/config.yaml`，bridge 网络，挂载 `/dev`，日志显示 `wrote default config`、`first administrator created …`（容器内路径）、`MIoT library not found` |
| 业务影响 | **无**：容器内库仅 249 kB，未触碰主机数据库与录像，未建立摄像头会话；但它占用了 :8600/:8654（自身 netns）并持续写日志 |
| 严重度 | P2 |
| 证据等级 | 生产确认 |
| 证据 | `docker inspect` 输出、容器日志（已脱敏，口令为容器内一次性） |
| 根因 | Round 06 的入口脚本缺陷（KJ-R06-003：`entrypoint.sh` 不转发 `"$@"`）：一个挂起的诊断命令 `docker run … sh -c 'dd if=/dev/sda …'` 被入口脚本改写成“启动守护进程”，于是容器变成了第二个 NVR |
| 状态 | FIXED（`docker rm -f distracted_nobel`；入口脚本已在 `0a66e25` 修复并在 v0.36.6 中生效） |
| 修复建议 | 已完成；建议在 runbook 增加“升级后 `docker ps -a` 只应有 compose 管理的容器”一条 |
| 验收标准 | `docker ps -a` 中本项目容器只有 `kanjia` |

---

## 3. 历史问题状态变化

| ID | 标题 | Round 07 状态 | 本轮状态 | 说明 |
|---|---|---|---|---|
| KJ-R07-003 | 双镜头同时停录约 4 分钟，多次重连后恢复 | OPEN | **FIXED（计时）/ OBSERVING（现象）** | 计时缺陷已修（`outage_ms` 起点不再被重试覆盖）；停录现象本身属上游 MISS 会话问题，本轮未再发生（部署后 0 次） |
| KJ-R07-004 | PTZ 能力查询 6.2 s 后 HTTP 500（miotspec code -3） | OPEN | **FIXED** | 5 s 上限 + 502/504/400 分类 + 文案去属性 dump；4 个用例覆盖 |
| KJ-R07-005 | 每个观看者一个 x264，成本随人数线性增长 | OPEN | **DEFERRED** | 本轮只补会话生命周期可观测性；共享编码需要真实并发负载证据 |
| KJ-R07-006 | 入口脚本不转发参数 | FIXED | **FIXED（已验证进镜像）** | v0.36.6 镜像内 `-version` 正常输出且不启动守护进程 |
| KJ-R07-007 | 访问日志记录客户端 IP | OPEN | **DISPROVED（作为产品缺陷）** | 属正常运维日志；4xx/5xx 才记 query 且经 `queryForLog` 脱敏截断；风险在报告脱敏环节，已在报告中执行 |
| KJ-R07-008 | 重复的 camera status 日志 | OPEN | **DEFERRED** | 未确认纯噪声前不做去重，避免掩盖镜头级差异 |
| KJ-R07-009 | 录像恢复后 record_gap 仍引用旧时间戳并连续触发 | P1 | **FIXED** | 根因：只看已关闭分段 + 无写入进度判断；修复后 4 个用例通过，含修复前失败对照 |
| KJ-R07-010 | 无 CAP_SYS_NICE 时 nice 权限告警 | OPEN | **FIXED** | 入口脚本按 `nice`/`ionice` 的实际输出判断，不再假称已降优先级 |
| KJ-R07-011 | v0.36.0 tag 内没有 Docker 构建配方 | OPEN | **OPEN（历史资产不可重建）/ 已防复发** | 不移动历史 tag、不替换已发布资产；v0.36.1 起每个 tag 都含 `docker/` |

---

## 4. 被证伪或需降级的判断

| # | 原判断 | 结论 | 依据 |
|---|---|---|---|
| D1 | “record_gap 在这段时间完全没有触发” | **证伪** | `alerts` id 31/32/33 有 camera_offline count 74、record_gap count 11 |
| D2 | “16:19–16:27 的告警是迟到写入造成的” | **证伪** | 分段行 `created_at = end_ms + 1 s`，16:12:22 就已在库；是陈旧读 |
| D3 | “PTZ 与停录同一分钟，所以 PTZ 导致停录” | **证伪** | PTZ 是能力查询（`GET /api/ptz/{lens}`），不占取流会话；无竞争证据 |
| D4 | “覆盖率与缺口差 220 s 是数据缺失” | **证伪** | `cmd/kjcover` 满足 `indexed + gaps == window`；差异来自临时脚本分母混用 |
| D5 | “把 GOP 缓存倒灌给正在跑的解码器是安全的” | **证伪** | 实验室出现 `Duplicate POC in a sequence`，改 `noReseed` 后归零 |
| D6 | “生产二进制等于 Release 资产” | **证伪** | 生产匹配镜像内二进制 `f2e52025…`；Release 资产是 `dc7aaa45…`（VCS 信息差异） |

---

## 5. 未验证 / 需要下一轮证据

| # | 项 | 为什么没验 | 怎么验 |
|---|---|---|---|
| U1 | 24 小时连续运行 | v0.36.6 只跑了 7 分钟 | 用本轮部署自然积累，下一轮读 `outage_ms`/`last_write_ms`/告警 |
| U2 | 生产端真实观看者隔离 | 无管理员会话，不绕过认证 | 用隔离环境 + 真实 Chrome 复现（本轮实验室已做基础播放） |
| U3 | 逐次拨号耗时（`dial_ms`/`cleanup_ms`/`backoff_ms`） | SDK 层不返回分段计时 | 在 `misssource`/`cs2` 拨号返回处埋点 |
| U4 | 长 GOP 首播 4 条 POC 的根因 | 不稳定复现 | hub 侧记录前 8 个 AU 的 NAL 序列与 POC |
| U5 | 共享编码收益 | 缺真实并发观看数据 | 用 `live: session start/end` 统计重合度 |
| U6 | 主辅码流选择 | 未获授权变更真实录像质量 | 先做只读调查：`Role` 与 `Quality` 的实际生效路径 |
| U7 | 导出/归档路径的随机接入正确性 | 本轮未改相关代码 | 抽样导出 3 段（含开 GOP 段）用播放器验证 |
| U8 | govulncheck | 依赖未变，未到重扫周期 | 下一轮或依赖变更时执行 |

---

## 6. 复现与复核命令

```bash
# 全量测试与 race（容器内，串行限并发）
go build ./... && go vet ./...
go test -count=1 -p 4 ./...
go test -race ./internal/hub ./internal/recorder ./internal/runtime ./internal/httpapi

# 本轮四组"修复前失败"对照（临时把对应判断改回旧行为即可看到失败）
go test -run TestOpenSegmentWriteSuppressesTheGapAlert ./internal/runtime/
go test -run TestOutageCoversEveryAttemptThatDeliveredNothing ./internal/hub/
go test -run TestNoReseedViewerIsNotRewound ./internal/hub/
go test -run TestRASLFilter ./internal/runtime/
go test -run TestPTZ ./internal/httpapi/

# 覆盖率复算（只读库副本）
py -3 runs/r08/prod_db_copy.py            # VACUUM INTO 一份只读副本
go run ./cmd/kjcover -db runs/r08/kj-r08.db \
  -from 2026-12-09T16:00:00Z -to 2026-12-10T08:35:00Z

# 实验室：开 GOP 起播边界
py -3 scripts/testing/medialab.py up --streams 2 --image kanjia:v0.36.6 --port 18630 --open-gop --gop 250
py -3 runs/r08/live_boundary.py --port 18630 --cam <hevc cam> --sessions 3 --seconds 10
py -3 scripts/testing/medialab.py down

# 部署前后检查
py -3 scripts/deploy_guard.py pre  --baseline runs/r08/deploy-baseline.json --backup
py -3 scripts/deploy_guard.py post --expect-version v0.36.6 --baseline runs/r08/deploy-baseline.json
```

---

## 7. 数字 → 证据索引

| 数字 | 出处 |
|---|---|
| 221.6 s / 232.1 s 录像缺口 | `segments` id 10326 / 10332（`runs/r08/prod-lens.json`） |
| 74 s（`down_ms=71184`） | 容器日志 `media recovered gen=11`（Round 07 抓取 `runs/r07/reconnect-lines.json`） |
| 6 次 `forcing reconnect stall=10s` | 同一抓取文件 |
| 告警 6 轮 × 3 镜头、16:19:04–16:27:34 | `alerts` id 35–54 |
| 95.1% / 95.1% / 99.8% | `cmd/kjcover` 输出（`runs/r08/coverage-*.txt`） |
| 4 条 POC / 0 条 | `runs/r08/live_boundary.py`、`runs/r08/live-poc-*.json` |
| 30 包全绿、21 个新用例 | `go test` 输出（`runs/r08/gate.log`） |
| pre 12 / post 20 项 PASS | `runs/r08/deploy-guard-pre.json`、`-post.json` |

---

## 8. 下一轮审计者应重点看这五处

1. **`outage_ms` 是否真的覆盖整个事故**：只有一次真实事故才能验证；看它是否 ≥ 分段缺口。
2. **`last_write_ms` 的 90 s 宽限是否合理**：分段 300 s，若某镜头码率极低，90 s 内可能确实没有写盘，需按镜头码率复核。
3. **`noReseed` 是否让观看者体验变差**：掉队后要等下一个关键帧，长 GOP 摄像头（10 s）意味着最多等 10 s；需要真实观看者反馈。
4. **`settleSegmentEnd` 的记忆是否会掩盖真实的索引回退**：如果索引真的被修复/回滚，记忆值会挡住一次合法回退，日志有 `segment end went backwards` 可查。
5. **KJ-R08-002 的同类风险**：任何绕过入口脚本参数转发的 `docker run` 都可能再造一个游离实例；建议在 runbook 里固定检查 `docker ps -a`。
