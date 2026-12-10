# Round 05 报告：从"改了很多没发布"到"发三次、部署三次、按真实日志修"

日期：2026-12-10
起点：`f9911af`（v0.35.1），工作树有 Round 01–04 的 44 个修改、55 个未跟踪文件
终点：`7ce53f2`（main），三个 tag：`v0.36.0`、`v0.36.1`、`v0.36.2`，全部已发布并已部署到生产

---

## 1. 执行摘要

这一轮的主线不是加功能，而是把已经做好的东西交付出去，然后用真实运行暴露出的问题继续修。

| 阶段 | 做了什么 | 结果 |
|---|---|---|
| 工程收口 | 审查 Round 01–04 的改动，补上缺失的部署镜像配方，提交、推送 | 9 个 commit，main 已同步 |
| 首次发布 | 从唯一 commit 构建二进制与镜像，打 tag，建 Release | v0.36.0 已发布 |
| 首次部署 | 备份 → 换镜像 → 验收 | 第一次因镜像里写死 `KANJIA_DATA_DIR` 起了空库，**立即回滚**；修正后 10:52 上线成功 |
| 生产观察 | 真实日志 + 录像文件 + DB 统计 | 发现一台双镜头摄像头 **38 分钟静默停录**，日志无任何错误 |
| 定位与修复 | 追到 Hub「订阅者落后等关键帧」没有上限 | 修复后发 v0.36.2 |
| 第二轮收口 | 分段字节上限、清理顺序、启动日志 | v0.36.1（先于 v0.36.2 发布，两者相隔几分钟，原因见 §2） |
| 当前状态 | 生产跑 v0.36.2 | 健康，三路摄像头在录，无重连告警 |

**结论**：项目从"长期本地修改、反复审计、不发布"转为"持续小步发布 + 真实运行反馈"。v0.36.0/1/2 均已上线，生产录像正常。但**长跑、带载、真机 A/B 仍未做**，见 §9、§11。

---

## 2. 版本与发布记录

### 2.1 提交（`f9911af..7ce53f2`，全部已推送 main）

| commit | 内容 |
|---|---|
| `59de2de` | RTSP 参数集、解码器按首帧选 codec、ResetLens 按镜头、recorder 加锁、`segments.error`、hub 生命周期跟随 ctx |
| `f0e6e1a` | 人脸回扫持久队列（认领令牌、4 次执行、2m/15m/1h + 30min 阻塞）、vec_hash 去重、存储身份、模型指纹与隔离、暂停/取消/对账接口、`/api/cameras/health`、`cmd/kjcover` |
| `bd18af1` | 凭据门禁（`check_secrets.py` 六种范围）、pre-commit、CI 增步骤、Dockerfile healthcheck、`scripts/gate.sh`、stdin 传口令 |
| `63ce05f` | Round 01–04 审计报告、v0.36.0 草稿、媒体基线 |
| `5e3d802` | `docker/Dockerfile` + `docker/entrypoint.sh`（生产 compose 引用但仓库里从未有过） |
| `78bec51` | AGENTS.md、开发流程、生产 runbook、路线图 |
| `4694ce0` | 分段字节上限、删除会死锁的死代码、清理先删索引、回扫启动日志 |
| `c2d75f1` | Hub 关键帧饥饿看门狗（本轮最重要的修复） |
| `7ce53f2` | v0.36.2 发布说明 |

### 2.2 发布

| tag | 时间 | 二进制（sha256） | Release |
|---|---|---|---|
| `v0.36.0` | 10:34 | 20,737,040 B · `2c4c98ae2adba587…` | https://github.com/lebond2021/kanjia/releases/tag/v0.36.0 |
| `v0.36.1` | 11:34 | 20,737,040 B · `d308088876effd3c…` | https://github.com/lebond2021/kanjia/releases/tag/v0.36.1 |
| `v0.36.2` | 11:56 | 20,741,136 B · `710e818839d944da…` | https://github.com/lebond2021/kanjia/releases/tag/v0.36.2 |

- 二进制均以 `-trimpath -ldflags "-s -w -X kanjia/internal/version.Version/Commit"` 构建，`-version` 输出与 tag 一致（如 `kanjia v0.36.2 (c2d75f1) linux/amd64 go1.26.12`）。
- 镜像**未推送 registry**：当前 token 缺 `write:packages`，记录为能力限制而非错误。部署方式为 `docker save` → gzip（约 214 MB）→ 上传 → `docker load`。
- v0.36.1 与 v0.36.2 相隔几分钟，因为 v0.36.1 部署后立刻在生产日志里发现了 38 分钟静默停录的现场证据；按"小步发布"原则单独出补丁，而不是回改已推送的 tag。

---

## 3. 生产部署记录

### 3.1 部署前的基线（v0.35.1）

- 容器 `kanjia`，镜像 `sha256:6b828f1ad0c3`，`network_mode: host`，`/opt/kanjia/kanjiad` = `kanjia v0.35.1 (f9911af)`，restarts 0。
- 数据目录 `/vol5/1000/kanjia`（含 `config.yaml`、`data/kanjia.db`、`data/recordings`、`models/`、`lib/`），录像 205 GB，磁盘 932 GB 用 236 GB。
- 一致性备份：`VACUUM INTO` → `backups/kanjia-20261210-before-v0360.db`，11,714,560 B，sha256 `8ef298894cf00c0d…`；配置副本 sha256 `e57535f5c248e80a…`。
- 业务计数：摄像头 3，镜头 4，事件 9604，分段 10092，人物 3，人脸 14，人工标注 3，候选 76，`integrity ok`。

### 3.2 v0.36.0 第一次升级失败与回滚（重要）

- 现象：容器起来后日志出现 `wrote default config` 与 `first administrator created username=admin`，`data_dir=/data`，并在容器层里新建了 `/data/data/kanjia.db`。
- 原因：镜像 `ENV KANJIA_DATA_DIR=/data` 覆盖了 `config.yaml` 里的 `data_dir`——配置优先级是 env 高于文件。
- 处置：**立即回滚**（`KANJIA_TAG=latest`，7 秒恢复健康）。真实数据库全程未被写入，录像未受影响。
- 修复：`docker/Dockerfile` 删除该 ENV，并写明原因；补齐 `docker/entrypoint.sh`（与生产一致的 `nice -n -5` / `ionice -c 2 -n 4`）。

### 3.3 三次部署

| 版本 | 部署时间 | 方式 | 中断 | 结果 |
|---|---|---|---|---|
| v0.36.0 | 10:52:23 | 上传 214 MB 镜像 → `docker load` → 改 `.env` → `compose up -d --no-build` | 约 2 分钟（两次重启） | 健康，三路摄像头连接，开始录像 |
| v0.36.1 | 11:43:42 | 同上 | 约 1 分钟 | 健康，**存储身份校验为 verified**（不是首次记录） |
| v0.36.2 | 11:58:03 | 同上 | 约 1 分钟 | 健康，restarts 0 |

- 每次升级前的备份：v0.36.1 之前再次 `VACUUM INTO` → 11,722,752 B，sha256 `887abfb278611de3…`；counts：camera 3 / lens 4 / event 9626 / segment 10037 / person 3 / face 14 / label 3，`integrity ok`。
- 回滚方式：`.env` 的 `KANJIA_TAG` 改回上一个 tag 后 `compose up -d --no-build`；compose 与 `.env` 都留了 `.bak-0361` 备份。无 schema 变更（v0.36.1/0.36.2），v0.36.0 的迁移只加表加列，旧二进制可读新库。

### 3.4 上线后验收（v0.36.2，11:58 之后）

| 项 | 结果 |
|---|---|
| 版本 | `starting version="kanjia v0.36.2 (c2d75f1)"` |
| 数据目录 | `data_dir=/vol5/1000/kanjia`（未被覆盖） |
| 存储身份 | `storage: recordings volume verified … (btrfs at /vol5/1000/kanjia)` |
| 摄像头 | 3 台 `camera started`，4 个 `miss: connected`（hd/sd，cs2 p2p/tcp） |
| 录像 | 三路均在写：`14e50…/1`、`14e50…/2`、`4f83…/1` 每 5 分钟一个文件，单段约 5–7 MB |
| 事件 | 恢复后 motion/person 事件继续产生 |
| 后台回扫 | `face scan: worker started batch=3 idle_wake=5m0s` |
| 看门狗 | 部署后 **0 次** `no keyframe since`、0 次 `forcing reconnect`、0 条 `record_gap` |
| 资源 | CPU 27.4%，内存 978 MiB，183 pids，3 个 ffmpeg，健康检查 healthy |
| 数据库 | `quick_check ok`；persons 3 / faces 14 / labels 3 未变 |

---

## 4. 生产运行日志分析

### 4.1 窗口

- v0.36.0 运行窗口：10:52:23–11:43:42（51 分钟）。
- v0.36.1：11:43:42–11:58:03（14 分钟）。
- v0.36.2：11:58:03 起。
- 2 小时窗口未满，24 小时未开始：**NOT RUN**（见 §9）。

### 4.2 v0.36.0 窗口内的错误分类（按原因聚合）

| 类别 | 次数 | 模块 | 性质 |
|---|---|---|---|
| `decode: dropped concealment frames count=1` | 4 | decode | 旧有，编码器丢帧后的隐藏帧，自愈 |
| `decode: queue full, waiting for a keyframe drops=1` | 1 | decode | **与本轮 KJ-R05-001 同源**，消费者跟不上 |
| 我方未认证探测新接口的 401 | 2 | httpapi | 自测产生，非缺陷 |
| `motion event … score=0.0277` 等 | 多条 | AI | 正常工作 |
| **`record_gap … 38 分 15 秒没有录像`** | 2 | runtime 告警 | **真实故障**，见 §6 KJ-R05-001 |

### 4.3 新旧问题区分

- 新版本引入：`KANJIA_DATA_DIR` 空库问题（部署配置，已修）；`max_segment_mb` 校验拒绝 0（被测试当场拦下，未上线）。
- 版本无关、一直存在：38 分钟静默停录（根因在 Hub，v0.35.1 同样存在）、保留清理顺序导致的孤儿索引行、分段无字节上限。
- 已知环境噪声：解码隐藏帧告警；摄像头 `452e…` 无 LAN 地址走云端（`via=cs2+p2p transport=wan`）。

---

## 5. 真实业务状态

- **米家会话**：3 台摄像头全部连接；4 个镜头里 3 个 `quality=hd via=cs2+p2p/tcp`，1 个 `quality=sd via=cs2+p2p transport=wan`（云端路径）。生产无 RTSP 摄像头，因此 RTSP 参数集修复在生产上**没有触发路径**，其验证来自合成实验室（Round 04）。
- **录像**：三路连续写盘，轮转正常；升级造成的中断每次约 1–2 分钟，可定位到具体文件（如 `10503.mp4` 与 `105223.mp4` 之间）。
- **实时播放**：未在本轮做浏览器端逐项验证（Round 04 有 17 项 E2E，本轮无前端改动）。
- **AI**：模型加载 `yolo11n.onnx 640 min_score=0.45 runtime=1.32.0 provider=cpu threads=2`；事件持续产生。
- **人脸**：首次按需加载 `scrfd` + `arcface 512`，指纹 `sha256=4c06341c33c2`（与主机侧 `sha256sum` 一致），`legacy vectors await confirmation … vectors=14`，`face_scan_tasks` 为空 → **升级未触发全库重扫**，旧特征未被静默认领。
- **存储**：身份校验通过；磁盘 693 GB 可用（26% 使用）。
- **索引与文件一致性**：见 §6 KJ-R05-004，生产实测 **3276 行索引指向已不存在的文件**（历史清理顺序造成），1 个正在写的文件暂无索引行。

> **Round 06 更正（2026-12-10）**：上面这个「3276」是统计口径错误——用多天窗口数索引行、用单天目录数文件，两个集合不同，相减没有意义。按镜头逐一复算为 10028 行 / 10031 文件 / **缺失 0**（多出 3 个是正在写的分段）。详见 `docs/audits/ROUND-06-REPORT.md` §4 与 `docs/audits/AUDIT-ROUND-06.md` KJ-R06-004。该结论作废；未删除或修改任何数据。

---

## 6. 本轮新增缺陷与修复

| 编号 | 严重度 | 现象 | 根因（文件:函数） | 修复 | 验证 |
|---|---|---|---|---|---|
| **KJ-R05-001** | **P1** | 一台双镜头摄像头 11:05:33 同时停录，38 分钟无分段、无事件，日志无错误，重启恢复 | `internal/hub/hub.go` `offer`：订阅者丢一帧即置 `behind`，只等下一个关键帧；米家只在会话建立时发 IDR，等待无上限；帧仍在到达，`StallAfter` 永不触发 | 新增 `Options.KeyframeAfter`（默认 30s）+ `Subscriber.behindSince`；`pump` 发现任何订阅者等待超时即重启上游会话（唯一能拿到新 IDR 的手段）；关键帧到达清零；继续丢帧不推后截止时间 | `TestStarvedConsumerForcesAReconnect`（把上限临时改成 24h 后 5s 处失败，恢复后通过）；`TestKeyframeEndsTheWait`；生产部署后 0 次触发、录像连续 |
| KJ-R05-002 | P1 | 永不发 IDR 的流会把一个文件写到磁盘满 | `internal/recorder/recorder.go` `writeFrame`：轮转只在关键帧判断 | `storage.max_segment_mb`（默认 1024，64–16384，`KANJIA_MAX_SEGMENT_MB`）；超限即关闭（原因 `cap`），下个关键帧开新文件 | `TestSegmentStopsAtTheByteCeiling`；`TestMaxSegmentDefaultsWhenMissing` / `IsClamped` / `Validation` |
| KJ-R05-003 | P2 | `writeFrame` 里的重复断流判断调用加锁的 `Close`，而 `Write` 已持锁——**不可达但会死锁** | 同上 | 删除该死代码并写明原因 | `TestGapClosesOnceWithoutBlocking`（一次断流只关一个文件、`Write` 不阻塞） |
| KJ-R05-004 | P2 | 长期运行后大量索引行指向不存在的文件（实测 3276），回放 404，覆盖分析虚高 | `internal/runtime/runtime.go` `removeSegment`：先删文件再删行 | 改为先删索引行、成功后再删文件；删行失败则不碰文件 | 代码审查 + 生产计数对比（§5） |
| KJ-R05-005 | P3 | 只看日志无法区分"队列空"与"消费者没起来" | `internal/runtime/face_worker.go` `startFaceWorker` | 启动时一行 `face scan: worker started batch=… idle_wake=… worker=host:pid` | 三次部署日志均可见 |
| KJ-R05-006 | P2 | 首次升级起了空库、创建了新管理员 | `docker/Dockerfile` 的 `ENV KANJIA_DATA_DIR=/data` 覆盖 `config.yaml` | 删除该 ENV 并注释原因；补 `docker/entrypoint.sh` | 回滚后重部署，`data_dir=/vol5/1000/kanjia`、无 `first administrator created` |
| KJ-R05-007 | P3 | 新配置项导致既有测试失败（`max_segment_mb` 为 0 被拒） | `internal/config/config.go` `Validate` | 0 视为"未设置"；`Default()` 与 `finalize` 补默认值 | 4 个 config 测试由红转绿 |

### 复现方式（关键两条）

- KJ-R05-001：`go test ./internal/hub/ -run TestStarvedConsumerForcesAReconnect`；把 `hub.go` 中 `wait > s.hub.opt.KeyframeAfter` 改成 `wait > 24*time.Hour` 即可复现失败（5s 超时）。
- KJ-R05-002：`go test ./internal/recorder/ -run TestSegmentStopsAtTheByteCeiling`。

---

## 7. 本地资源报告

### 7.1 主机与预算

| 项 | 数值 |
|---|---|
| 逻辑 CPU | 16 |
| 物理内存 | 28.7 GB（开工时可用 14.8 GB） |
| 系统盘可用 | 443 GB |
| 本轮预算 | 测试合计 ≤4 核 / ≤6 GiB / 同时 ≤6 容器 / 单次媒体实验 ≤30 分钟 / 新增磁盘 ≤10 GB |

### 7.2 实际使用

- 本轮主要负载是 Go 构建与测试（单容器 `golang:1.26-bookworm`，`go test -p 4`）、两次 `docker build`、两次 `docker save`+gzip。
- 同时运行的容器峰值 **3 个**（构建容器 + buildkit + 偶发的验证容器），未超预算。
- 未布置连续资源采样器，因此**峰值 CPU/内存没有秒级曲线**：这是一处记录缺失，按 PARTIAL 记，不补数字。可用的即时观测：生产容器 CPU 27.4% / 978 MiB / 183 pids；本机 `docker stats` 在测试期间未出现内存告警。
- 磁盘：Docker 镜像占用 12.35 GB → 10.85 GB（清理后）；`runs/r05` 下的镜像 tar 已删除，仅保留 gzip 与二进制。
- 测试录像：本轮未新建合成媒体实验室（Round 05 的媒体验证在生产真机上进行），本地测试录像写入 **0**。
- 脚本：新增 `runs/r05/{build-binary.sh,build-binary2.sh,backup-0361.py,gap_probe.py}`；前三个属一次性发布/取证脚本，`gap_probe.py` 为排查 38 分钟停录所用。均未提交仓库，保留在 `runs/`（受 `.gitignore` 约束）。
- worktree：0 个额外 worktree；未重复 clone。
- 测试耗时：全量 `go test ./...` 约 1 分钟；race（5 个包）约 3 分 15 秒。

### 7.3 收口

- 本轮创建的测试容器已全部删除；本地 `kanjia:*` 镜像只保留 `v0.36.2`。
- 未触碰其他项目的容器、卷与镜像（`fundana-*`、`mediadiscover`、`md-*`、`iso63-seed`），来源不明资源只登记不删除。
- 生产侧未清理历史镜像（约 135 GB 悬空层属历史遗留，清理需单独确认）。

---

## 8. 媒体专项报告

| 专项 | 状态 | 说明 |
|---|---|---|
| 关键帧饥饿 | **已修** | KJ-R05-001；30 秒上限 + 上游重启；生产验证 0 次误触发 |
| 分段字节上限 | **已修** | KJ-R05-002；默认 1 GB，对现有 5 分钟/7 MB 的分段无行为变化 |
| 保留与索引一致性 | **部分** | 删除顺序已改为"先索引后文件"；历史 3276 条孤儿行需跑一次 `ReconcileRecordings`（需管理员登录，见 §9） |
| 重连测量口径 | **未做** | Round 04 用字节计数器测量，45/100 次无法判定；本轮未改口径，列为下轮 |
| 主辅码流 | **未做** | 需要先梳理 Role/Quality/消费者关系，本轮不冒险 |
| 时间戳与播放 | **未改** | 无新证据；沿用 Round 04 结论（到达时间、dts 累加、断流 `Close("gap")`） |
| 录像优先队列 | **未做** | 需要先有带载数据；本轮生产负载下未出现丢帧（`dropped` 只在启动瞬间出现） |

---

## 9. 测试与质量门禁

### 9.1 真实命令与结果

| # | 命令 | 退出码 | 结果 |
|---|---|---|---|
| 1 | `scripts/check_encoding.py` | 0 | 724 文件，0 问题 |
| 2 | `scripts/check_secrets.py --all` | 0 | 6149 项（工作树+忽略文件+资产+敏感名+镜像+pre-commit），0 发现 |
| 3 | `scripts/check_js_syntax.py` | 0 | 20 文件，0 问题 |
| 4 | `go build ./...` | 0 | — |
| 5 | `go vet ./...` | 0 | — |
| 6 | `go test -count=1 -p 4 ./...` | 0 | 全包 ok |
| 7 | `go test -count=1 -v ./...` | 0 | **558 PASS / 0 FAIL / 6 SKIP** |
| 8 | `go test -race ./internal/{hub,recorder,runtime,store,httpapi}` | 0 | hub 3.06s / recorder 1.26s / runtime 22.3s / store 112.9s / httpapi 54.1s，无 DATA RACE |
| 9 | `govulncheck ./...`（Round 04 末次） | 0 | No vulnerabilities found（本轮未新增依赖） |

6 个 SKIP 全部是 `TestExtractorDecodesH264/HEVC` 与 4 个 `TestFrameAt*`：容器内无 ffmpeg。装有 ffmpeg 5.1.9 时这 6 个均通过（Round 04 记录，本轮未重跑）。

### 9.2 门禁分级

- **PRE_DEPLOY（本轮实际执行）**：编码、凭据、JS 语法、build、vet、全量测试、关键包 race。
- **PRE_DEPLOY（未执行，按风险评估放行）**：ffmpeg 相关 6 项（无相关代码改动）、govulncheck（无依赖变化）、浏览器 E2E（无前端改动）。
- **POST_DEPLOY（已执行）**：版本、数据目录、存储身份、三路摄像头、录像文件生成与 ffprobe、健康检查、资源占用、看门狗与告警计数。
- **NOT RUN**：2 小时长跑、24 小时长跑、带载性能（A0–D1）、100 次重连口径复测、真机 A/B。
- **ACCEPTED_RISK**：历史 SSH 凭据（所有者已知悉并接受，记为 `OWNER_ACCEPTED_RISK`）。

---

## 10. 安全与风险登记

- 历史凭据问题：按所有者决定，**不轮换、不重写历史、不改变仓库可见性**，风险状态记为 `OWNER_ACCEPTED_RISK`。本轮新增的扫描能力（`--ignored/--assets/--docker/--sensitive/--hook/--all`）保留并接入 CI 与 pre-commit。
- 本轮新提交与发布资产：`check_secrets.py --all` 0 发现；三个 Release 资产只有二进制与 `.sha256`，不含配置或凭据。
- 生产部署未在命令行传递口令：SSH 走 `askpass`/环境变量，`sudo` 走 stdin。
- 报告与仓库中不含真实口令、内网地址、主机名、人名与人脸数据；本轮新写的文档均用占位符。
- 新增风险：看门狗会在消费者持续落后 30 秒后重启上游会话，理论上可被"故意极慢的观看者"触发重连。缓解：只在**订阅者队列已满且落后超过 30 秒**时触发，重连走退避（上限 2 分钟），且录像本身也在同一订阅者路径上——真出问题时录像已经停了，重启是净收益。

---

## 11. 下一轮建议（按价值排序）

1. **重连与恢复的可观测口径**（T1）：把 Round 04 的字节计数器换成"会话代次 + 最后有效帧 + 首帧 + 关键帧 + 录像恢复"五个时间戳，本地 10–20 次受控重连验证口径，生产用自然重连积累样本。
2. **录像优先的订阅者策略**（T2）：给录像订阅者独立的有界队列与优先级，验证"观看者增加时录像不额外丢帧"；不做无条件大缓冲。
3. **主辅码流按消费者选择**（T3）：先梳理 `Role`/`Quality`/镜头/消费者的真实关系，只在 RTSP 上实施；米家路径在设备能力确认前不动。
4. **保留与索引一致性的闭环**（T4）：给删除加"墓碑/状态"记录，使 `unexplained` 缺口不再由正常清理产生；`cmd/kjcover` 增加"索引有、文件无"的统计口径。
5. **长跑与带载补齐**（T5）：2 小时、24 小时各跑一次，配合 A0–D1 配对负载；这些是"上线后观察项"，不再无条件阻塞发布，但必须有真实数字。

---

## 附：本轮未做的事（明确记录，避免下次误以为做过）

- 没有重写媒体引擎、没有引入 Redis/Kafka/额外数据库、没有改前端架构。
- 没有清理生产历史镜像（135 GB 悬空层）、没有动遗留调试容器。
- 没有修改生产摄像头配置、录像质量、保留策略。
- 没有执行 `ReconcileRecordings` 的生产实跑（需要管理员登录；命令与影响已写入 `docs/production-runbook.md`）。
- 没有做真机 A/B、带载、2h/24h 长跑。
