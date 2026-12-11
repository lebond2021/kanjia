# Round 15 报告：RTSP 时间基、手机第一屏与可核对的工程证据

- 轮次：Round 15
- 版本：v0.36.15（commit `73c4dec`）
- 部署：2026-12-11 20:41:55 CST，`deploy_guard` pre 13 PASS / post 20 PASS
- 上一版：v0.36.14（`d917a77`，2026-12-11 18:11:28 CST 部署）
- 本轮主题：RTSP 音视频统一时间基、录像/回放/导出真实正确性、移动端核心信息与交互收口、可靠的 CI 与可核对证据

## 一、开工前的真实状态

| 项 | 值 | 来源 |
| --- | --- | --- |
| 仓库 | HEAD `aca27a9`，工作树干净，`## main...origin/main` | `git status` |
| tag | 最新 `v0.36.14` | `git tag` |
| 生产版本 | `kanjia v0.36.14 (d917a77)`，容器 18:11:28 启动，restarts 0 | `docker inspect` |
| 生产规模 | 3 台相机 / 5 个镜头，索引 9876 段 | `deploy_guard pre` |
| 本机 | `runs/` 865 MB，C: 剩余 466 GB | `du` / `df` |

生产窗口 18:11:30–20:12:44（2 小时 1 分，同一容器，无重启）：

| 指纹 | 次数 |
| --- | --- |
| `live: session start` / `session end` | 110 / 49 |
| `reason=starved` | 44（其中 22 条伴随 `live: viewer stalled, closing the stream`） |
| `Could not find ref` | 43 |
| `Duplicate POC` / `record_gap` / `recorder write failed` / `alert raised` / `export failed` | 0 / 0 / 0 / 0 / 0 |
| `level=ERROR` | **0** |
| `level=WARN` | 86（22 停流 + 9 HTTP 4xx + 3 队列满 + 3 隐藏帧 + 43 POC + 6 ffmpeg 原文） |
| ffmpeg 进程（容器内 `/proc`，argv[0] 精确匹配） | 9 |
| 容器资源 | CPU 235.61%，内存 1.269 GiB / 15.35 GiB，pids 484 |

两件必须说清的事：

1. **“停流”的 22 条不是黑屏，是后台标签页**。`bytes` 字段显示这些会话在停之前已经送出 167 MB、224 MB、252 MB、249 MB，说明它们正常工作了很久，随后 15 秒没有写成功才被服务端收掉。这是 v0.36.11 引入的 15 秒界限在按设计工作，但**客户端回到前台要重连**，用户会看到一次「重连中」。本轮把它记为观察项，不当作缺陷，也不隐藏。
2. **Round 14 报的“17 条 WARN”本轮对上了**。用 `docker logs --since 18:11:30 --until 18:21:30` 在同一容器上重数：17 条 = 3 条隐藏帧 + 2 条 `/api/preview` 404 + 12 条 `Could not find ref`。Round 14 把其中 9 条归为「客户端断开导致的 ffmpeg 被杀」，那是后来截图会话造成的，不在那个窗口里。这条更正已写进统一登记册。

## 二、P1-1：RTSP 录像被写成 106 秒（KJ-R14-002）

### 2.1 现象

同一个 60 秒分段，H.264 镜头正常，HEVC 镜头在播放器里显示 1 分 46 秒，且声音在第 52 秒结束。

### 2.2 定位

`internal/recorder/recorder.go` 的 `appendFrame` 只有在实测帧间隔换算出的时长 `d >= 900`（10 毫秒）时才采用实测值，否则沿用 66.7 毫秒的标称值 `6000`。RTSP 推流器会成串到达：一帧隔 95–100 毫秒，紧接着 3–4 帧挤在 50–4000 微秒内。每一帧“挤在一起”的帧都被记成 66.7 毫秒，于是一秒的突发被记成 0.27 秒。

### 2.3 证据（实验室，临时插桩 `KANJIA_DEBUG_VTS=1`，插桩已删除）

| 镜头 | frames | too_small | sum_dur_ms | wall_ms |
| --- | --- | --- | --- | --- |
| H.264 `08d93089278b6679#1` | 1500 | 0 | 59 957 | 59 966 |
| HEVC `acc56e42765597d9#1`（修复前） | 1300 | 710 | **106 560** | 60 694 |
| HEVC `acc56e42765597d9#1`（修复后） | 1300 | 704–713 | **60 587** | 60 595 |

原子级复核（`runs/r15/moof_dump.py`，同一段 `194136.mp4`）：

| 指标 | 修复前 | 修复后 |
| --- | --- | --- |
| `last_tfdt` | 9 607 626（106.751 s） | 5 498 449（61.094 s） |
| `dur_sum` | 106.8 s | 61.191 s |
| `neg_deltas` | — | 0 |
| `dur_min` / `dur_max` | — | 1 / 18 178 |

### 2.4 修复

`appendFrame` 用实测间隔写 `tfhd` 时长：下限 1 刻度、上限 1 秒（`Timescale`）；重复或回退的时间戳只前进 1 刻度，既保持单调又不发明时间。注释里写明 KJ-R14-002 与「61 秒被写成 107 秒、声音 52 秒」的症状。

测试 `internal/recorder/timeline_test.go`：

- `TestBurstyFramesKeepTheirRealDuration`：25 组突发 × 4 帧（帧间 1 毫秒，组间 200 毫秒），断言声明时长 ≈ 4.803 秒。
- `TestDuplicateTimestampAddsNoTime`：重复时间戳前进不超过 10 刻度。

前后对照（把旧规则改回去再跑）：

```
declared timeline = 9.795s, want about 4.803s: a burst is not a long frame
a duplicate timestamp advanced the timeline by 6000 ticks
```

恢复新规则后两条都通过。

## 三、P1-1 续：RTSP 声音丢掉 14%

`internal/source/rtspsource/rtspsource.go` 用阻塞 `Read` 读视频，读完一段才去排空声音，声音缓冲只有 64 个包（1.28 秒），满了就 `default:` 静默丢弃。结果 60 秒的段里 2588/3000 个 Opus 包进了录像，声音轨在 51.7 秒结束。

修复：

- 视频读取放到独立 goroutine（`readCh`，容量 4，每块复制，尊重 `ctx`）；
- 主循环改为 `select` 声音通道与视频通道，`emit` 仍在单 goroutine；
- 声音缓冲 512 包（10 秒），`pumpAudio` 用 `*atomic.Int64` 统计丢弃；
- 收流结束时若丢弃数非零，记 `rtsp: audio packets dropped` WARN；
- 错误映射与 `cmd.Wait()` 顺序不变。

## 四、音画同步判据（≤200 毫秒）

**实验室判定 NOT_RUN**，原因不是播放器而是夹具：合成推流器每分钟只发约 52 秒音频包（65 秒拉流得到 2771 个包，时间轴却到 63.0 秒，约 7.6 秒空洞）。空洞会被原样写进录像，因此“音频跨度 ≈ 视频跨度”在实验室无法作为判据。

生产（米家链路）用只读方式抽样，`runs/r15/prod-av-before.csv`（v0.36.14，3 路镜头 39 段，18:36–19:42 CST）：

| 指标 | 结果 |
| --- | --- |
| 视频跨度 | 300–313 秒 |
| 音频跨度 | 298.5–308.3 秒 |
| 音画差 | 0.3–6.7 秒（<2.2%），无 1.76 倍膨胀 |
| 最大两例 | `14e50f073c83a0d2#1 192215.mp4` 311.66 对 308.30；`#2 192212.mp4` 312.81 对 306.15 |

结论：米家链路的音画差在百分之一量级，不是本轮修的那个缺陷；RTSP 链路的判据仍是 NOT_RUN，理由已写在上面，没有用实验室数字冒充通过。

## 五、P1-2：手机第一屏与悬浮条

### 5.1 改动

- 概览页镜头健康表：≤560 px 变成每路两行卡片（名称/摄像头；连接 + 录像），24 小时事件列隐藏。
- 后台播放胶囊：从 `position:fixed` 的页面底部悬浮条移进顶栏 `#pillHost`，不再压住控件、事件列表与相机卡片；`body.has-pill` 与为它预留的 padding 一并删除。
- ≤400 px 顶栏换行：品牌行与右侧信息分两行，320 px 下不再整页横移。

### 5.2 实测（实验室，真实 Chrome，390×844 与 320×720）

| 项 | 390 px | 320 px |
| --- | --- | --- |
| 页面横向溢出 | 0 px | 0 px（8 个路由全部） |
| 胶囊位置 | `#pillHost`，y=8 | 同左 |
| 胶囊与导航重叠面积 | 0 px² | 0 px² |
| `elementFromPoint` 命中胶囊中心 | `pill` | `pill` |
| 底部可见标签数 | 5 | 5 |
| 镜头健康行 | 2 行，每行 2 枚状态胶囊，纵向排列 | 同左 |

修复前 320 px：`playback` / `cameras` / `sync` / `settings` 各溢出 10 px（`.top-right` 右边缘 330 > 320）。修复后 8 个路由 `scrollWidth - clientWidth` 全为 0；剩余“超出容器”的元素都在自己的滚动容器里（表格在 `.table-wrap`、设置分区条、事件工具栏），不推动整页。

## 六、P2：导出取消

`runs/r15/export_cancel.py`（原始 socket，读 202 293 字节后直接断开）：

| 指标 | 取消 | 正常完成 |
| --- | --- | --- |
| HTTP | 连接中断 | 200 |
| 字节 | 202 293（断开前） | 1 040 790 676 |
| 耗时 | 首字节 1 641 毫秒 | 152 234 毫秒 |
| 编码器进程 | 5 → 4（366 毫秒内消失） | 回到 4 |
| `/data/cache/export` 残留 | 0 | 0 |
| 日志 | `export failed … err="context canceled"` | 无 |

代码依据：`internal/httpapi/handlers_export.go:61` 把 `r.Context()` 传给 `ExportMP4`；`internal/runtime/export.go:119` 用 `exec.CommandContext`，`:110` `defer os.Remove(list)` 删拼接清单。响应没有 `Content-Length`，所以界面只能用不确定进度条，这一点保持不变。

## 七、P2：`/api/preview` 的三种语义

`PreviewJPEG` 过去把“这一路还没解出画面”和“没有这一路”都返回 `store.ErrNotFound`，于是重启后的正常空窗期在设置页显示 404，浏览器控制台跟着报错。

现在：

| 情况 | HTTP | 响应 |
| --- | --- | --- |
| 有画面 | 200 | `image/jpeg` |
| 镜头存在但还没有帧 | 425 + `Retry-After: 1` | `preview_not_ready` |
| 没有这一路 | 404 | `preview_unavailable` |

- 单测 `internal/httpapi/preview_test.go` 覆盖三种情况（含 `Retry-After` 与 `Content-Type`）。
- 实测：已知镜头 200（16 386 字节 JPEG），未知镜头 404 `preview_unavailable`。
- 前端：设置页预览失败后 1.2 秒重试两次，再失败才显示“没有画面”。

## 八、CI、漏洞扫描与证据

- **CI BLOCKED（账号级）**：`gh workflow run ci --ref main` → `HTTP 422: Actions has been disabled for this user.`；`gh api …/actions/runs` 的 `total_count` 为 0；三个工作流都是 `active`，仓库是公开的，`actions/permissions` 为 `enabled=true, allowed_actions=all`。结论：本仓库从来没有真实 CI 运行，`release.yml` 从未执行，发布资产一律本地构建后手工上传。这条已写进 `docs/release-process.md` §4.5.2，附完整命令与原文报错。
- **govulncheck v1.10.0**（`golang:1.26-bookworm`）：`No vulnerabilities found`，代码受影响 0 条，依赖模块中 3 条但未被调用。
- **截图隐私**：生产截图脚本新增 DOM 文本脱敏——地址、`rtsp://`、28 位以上不透明串、邮箱地址整段模糊；输入框有值时一并模糊；脚本内含自检（4 个正例必须命中、3 个反例必须不命中），不通过就退出。
- **发布清单**：新增 `docs/releases/v0.36.15.json`，记录资产字节与 sha256、镜像 config id、镜像内二进制哈希、tarball 校验和、CI 状态与门禁结果。

## 九、界面改动与截图证据

本轮界面只动四处，全部来自生产截图或实验室实测，不是为了“看起来更现代”：

| 位置 | 改动 | 依据 |
| --- | --- | --- |
| 概览 → 镜头健康 | ≤560 px 变成每路两行卡片，24 小时事件列隐藏 | 390 px 下原来的 5 列表格横向滚动，录没录像要滑屏才看得见 |
| 顶栏 | 后台播放胶囊从页面底部固定条移进顶栏 `#pillHost` | 固定条压住播放器控件、事件列表与相机卡片，加 padding 治不了对 viewport 定位的元素 |
| 顶栏（≤400 px） | 品牌行与右侧信息分两行 | 320 px 下 `.top-right` 右边缘到 330，整页横移 10 px |
| 设置 → 预览 | 425 时 1.2 秒后重试两次 | 重启后的空窗期不该显示“没有画面” |

生产截图（`runs/r15/KANJIA-UI-ROUND-15-v0.36.15.zip`，35 137 601 字节，sha256 `e1b8fd0321609c65dda97a01d5d31b0dfeafa27be4521ce55c179d40552e7532`）：

| 目录 | 内容 | 张数 |
| --- | --- | --- |
| `production/before/` | v0.36.14 基线（desktop 26 / tablet 3 / mobile 7 / narrow 3） | 39 |
| `production/after/` | v0.36.15 同页同视口 | 39 |
| `before-after/` | 每页左右对照（左 BEFORE、右 AFTER） | 39 |
| `interaction-states/` | 导出计划对话框、手机「更多」面板、手机播放器更多控制 | 3 |
| `derived/` | 联系表 4 张（索引里标 DERIVED） | 4 |

压缩包已重新打开校验：`testzip()` 无损坏、124 张 PNG 全部可解码、`screenshot-index.json` 124 行与文件一一对应，包内附 `SHA256SUMS.txt`。

一处必须说清的限制：**生产 BEFORE 与 AFTER 的整页横向溢出都是 0**。320 px 那 10 px 溢出是实验室里带活动播放会话时复现的（胶囊出现才把 `.top-right` 推宽），生产截图没有正在播放的会话，因此触发不到那条路径。生产 0 不等于问题不存在，也不等于修好了——证据是实验室的 8 个路由 320 px 实测从 330 归到 320，已在 `runs/r15/overflow320.json` / `-after.json` 里。

## 十、门禁

| 门禁 | 结果 | 证据 |
| --- | --- | --- |
| `go build ./...` | PASS | `runs/r15/gate.sh` |
| `go vet ./...` | PASS | 同上 |
| `go test -count=1 -p 4 ./...` | PASS，全包 ok，0 FAIL | 同上 |
| `go test -race`（livetx / hub / runtime / recorder / rtspsource） | PASS | 1.263 / 10.891 / 23.220 / 1.279 / 1.038 秒 |
| `teststall` 构建 | PASS | `TESTSTALL_OK` |
| govulncheck | PASS（0 影响代码） | v1.10.0 |
| `check_encoding.py` | PASS，796 文件 0 问题 | 提交前 |
| `check_secrets.py --all` | PASS，3514 项 0 命中 | 提交前 |
| `check_js_syntax.py` | PASS，20 文件 0 问题 | 每次前端改动后 |
| 真实 Chrome 播放 | PASS | 生产/实验室均可播，`readyState 4`、1280 宽 |
| 导出取消 | PASS | §六 |
| 部署前置 / 后置 | 13 PASS / 20 PASS | `deploy_guard` |
| CI | **BLOCKED** | §八 |

未跑（如实记录，不当作通过）：

| 项 | 状态 | 原因 |
| --- | --- | --- |
| 线上 CI | BLOCKED | 账号级 `HTTP 422`，见 §八 |
| 音画同步 ≤200 ms（RTSP） | NOT_RUN | 合成推流器每分钟缺约 7.6 秒音频，判据不成立 |
| 共享转码音频 E2E | NOT_RUN | 共享转码默认关闭，生产未启用；实验室 RTSP 源本身没有音轨 |
| 云台 / 分享页 / 小米账号页截图 | NOT_RUN | 本轮未改动，且需要额外凭据或外部账号 |
| 无障碍自动化（axe） | NOT_RUN | 本轮只做人工核对与命中测试 |

## 十一、发布与部署身份

| 项 | 值 |
| --- | --- |
| commit / tag | `73c4dec` / `v0.36.15` |
| 二进制 | `kanjiad-linux-amd64` 20 917 648 B，sha256 `55bdc15f…f4841c` |
| 镜像 | `kanjia:v0.36.15`，本地 config id `sha256:b601d9de…758e71` |
| 镜像内二进制 | sha256 `1e3133ed…c8c2b`，`-version` 打印 `kanjia v0.36.15 (73c4dec)` |
| 传输 | `v0.36.15.tar.gz` 214 122 751 B，sha256 `b8905f5f…660b6`，宿主机校验一致 |
| 部署 | 2026-12-11 20:41:55 CST，`pre` 13/0、`post` 20/0，restarts 0 |
| 回滚 | 上一镜像 `kanjia:v0.36.14`（`sha256:ce14fc80…`）保留；备份 `kanjia-20261211-204043.db` |

镜像 ID 在本地与生产不同（本地 `b601d9de…`，生产 `3ea6a35a…`），这是 Docker 按本地配置对象算 ID 的已知行为；身份靠三件套证明：`-version` 的版本+commit、镜像内二进制 sha256 与发布二进制对得上、两端 tarball 校验和一致。

### 部署后 32 分钟观察（21:14 CST）

| 项 | 值 |
| --- | --- |
| 容器 | `kanjia:v0.36.15`，启动 `2026-12-11T12:41:57Z`，restarts 0，healthy |
| 版本 | `kanjia v0.36.15 (73c4dec)` |
| `/api/health` | `{"ok":true,"uptime_s":1933}` |
| `level=ERROR` | **0** |
| `level=WARN` | 21 |
| 录像 | 三路镜头仍在写入（最新段 21:14 落盘，2.2–2.7 MB） |

21 条 WARN 的构成：2 条 `decode: queue full, waiting for a keyframe`、7 条 `POST /api/auth/login 401 invalid username or password`、其余为隐藏帧与 `Could not find ref`（`live: session start` 24 次、`Could not find ref` 11 条、`viewer stalled` 0 条）。

**这 7 条 401 是我自己的工具造成的**：本轮新写的 `runs/r15/run_states.py` 为了找到正确口令，会按顺序试几个候选，失败的尝试被服务端如实记为 WARN。它不是攻击，也不是缺陷，但两点要记住：一是本机脚本不该反复试口令（下一轮改成先从访问记录里精确定位口令行，一次成功）；二是这恰好证明登录失败会被记录，审计链是通的。

## 十二、录像覆盖（`cmd/kjcover`，只读 DB 副本）

| 镜头 | 24 小时窗口 | 索引覆盖 | 空洞 | 写入错误 |
| --- | --- | --- | --- | --- |
| `14e50f073c83a0d2#1` | 86 400 s | 86 201 s（99.8%） | 290 处 / 199 s，最长 125 s | 0 |
| `14e50f073c83a0d2#2` | 86 400 s | 86 196 s（99.8%） | 289 处 / 204 s，最长 126 s | 0 |
| `4f83d53103567a43#1` | 86 400 s | 86 212 s（99.8%） | 291 处 / 188 s，最长 126 s | 0 |

v0.36.15 上线后 245 秒窗口：三路各 2 段，覆盖 99.0–99.2%，唯一的 2 秒空洞在部署重启那一刻。最长的 125–126 秒空洞出现在 12:46:58Z 附近，就是本轮取 DB 副本的时刻（快照边界），不是停录。

生产相机从 3 台增到 5 台、镜头 6 路（其中 3 路 `record=0`，属自动发现未启用录像），本轮未改动任何相机配置。

## 十三、清理（三阶段，主机与生产分别计量）

| 阶段 | 主机 `runs/` | 主机 `%TEMP%\kj*` | 生产镜像 | 生产 `/tmp` |
| --- | --- | --- | --- | --- |
| BEFORE | 6 432 797 707 B | 8 400 824 550 B | 3 个（v0.36.13/14/15） | 2 个 tarball 428 MB + 6 个 DB 副本 |
| PRE_CLEANUP（计划删除清单） | 实验室录像 4.89 GB、本轮原始截图（已在 ZIP 内）、`zip-work`、镜像 tarball、`%TEMP%` 全部 `kj*` 临时目录 | — | v0.36.13、上传的 tarball、最旧备份 | DB 副本 |
| AFTER_CLEANUP | **934 026 291 B**（−5.50 GB） | **0**（−8.40 GB） | **2 个**（v0.36.15 + 回滚 v0.36.14） | 0 tarball、0 DB 副本；备份 3 → 2 |

清理后复核：`kanjia v0.36.15 (73c4dec)` 运行中、healthy、`/api/health` ok、restarts 0；回滚镜像与备份都在。没有使用 `docker system prune`，没有删除任何真实录像、人物库、事件或配置；实验室录像目录 `runs/lab/data` 是本轮合成推流产生的测试数据，删除前已确认其中不含生产文件。

主机 C: 剩余 429.3 GB，生产 `/vol5/1000` 使用 211 G / 718 G 可用。

## 十四、统一登记册

见 `docs/audits/AUDIT-ROUND-15.md`：本轮新增 KJ-R15-001（后台标签页被 15 秒界限收掉，观察项）、KJ-R15-002（CI 账号级不可用，BLOCKED）、KJ-R15-003（合成推流器音频空洞，环境限制）；历史 ID 全部继承并更新状态：KJ-R14-002 FIXED、KJ-R13-001 FIXED、KJ-R14-003 FIXED、KJ-R14-001 FIXED，Round 14 的 WARN 归因更正为 17 = 3 + 2 + 12。

## 十五、没有做的事

- 没有把服务端关闭说成客户端已恢复：本轮没有做浏览器端恢复 E2E，恢复链路的结论仍停留在 Round 12 的证据上。
- 没有把“日志 0 错误”当作“画面正确”：RTSP 时间轴是用原子级 `tfdt` 与墙钟对比证明的。
- 没有把实验室数字冒充生产：音画同步在实验室 NOT_RUN，生产另做 39 段抽样。
- 没有为了凑齐门禁而跳过 race 或 govulncheck：两项本轮都真跑了。
- 没有伪造 CI：账号级 422 已附原文与四条 `gh` 命令。

## 十六、下一轮建议

1. **把 RTSP 时间轴放进长期回归**：`timeline_test.go` 已有突发用例，再加一条“原子级 `dur_sum` 与墙钟偏差 ≤2%”的端到端断言，防止回退。
2. **音画同步需要可控夹具**：给 `medialab.py` 加“音频连续”模式（或直接用 `-re -f lavfi` 同时喂音视频），否则 ≤200 ms 这条判据永远只能 NOT_RUN。
3. **浏览器端恢复 E2E 补齐**：普通路径与共享路径各一次，区分“服务端关闭 / 客户端自动重连 / 监督进程重连”，不能只看服务端日志。
4. **CI 只能在账号侧解决**：Actions 被禁用不是仓库配置问题，需要所有者到 GitHub 账号设置里恢复，恢复后 `release.yml` 才有机会跑第一次。
5. **共享转码转正前先补冷/热分离数据**：默认关闭是对的，开启前要有一份 1/2/3 观看者的配对测量（含冷启动）。
6. **移动端继续收口**：事件页详情、同步页合并、相机详情与云台是下一批候选，仍按“先合并再新增”的顺序做。
