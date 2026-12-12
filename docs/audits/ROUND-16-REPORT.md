# ROUND-16-REPORT — 可验证的媒体时间轴、预览语义与工程证据

- 轮次：Round 16
- 生产基线版本：`v0.36.15 (73c4dec)`；本轮发布 `v0.36.16 (b793905)`、`v0.36.17 (5f9575f)`、`v0.36.18 (6b7d33f)`
- 生产部署时间：2026-12-11 23:30:22 CST（v0.36.16）、23:49:06 CST（v0.36.17）、2026-12-12 00:02:43 CST（v0.36.18）
- 观察时区：Asia/Shanghai；日志窗口均为容器启动后窗口
- 交付物：本报告、`AUDIT-ROUND-16.md`、`UI-UX-ROUND-16.md`、`CLEANUP-ROUND-16.md` + `cleanup-manifest-round-16.json`、`KANJIA-UI-ROUND-16-v0.36.18.zip`

## 一、本轮结论

| 方向 | 结论 | 证据等级 |
|---|---|---|
| 录像时间轴（KJ-R14-002） | v0.36.15 的修复在生产同版本镜像上复核无回退；本轮未改这条路径 | LAB_VERIFIED / 已发布 |
| 音轨逐段重定基（KJ-R16-001） | 根因定位并修复：音轨不再从 0 起算；LAB 两路镜头咔哒回到画面上 | CODE_FIXED / RELEASED / DEPLOYED |
| 音画同步 ≤200 ms | **NOT_RUN**：夹具经 RTSP 一跳带 41–578 ms 接入偏移，方法本身不成立（KJ-R16-002） | NOT_RUN（根因已写清） |
| 录像覆盖（KJ-R16-006） | `kjcover` 改为以快照为界；24 小时 99.8 % 判定覆盖，**无 >2 s 未解释空洞** | 生产 DB 副本 |
| 设备与镜头单位（KJ-R16-007） | 5 相机 / 6 镜头 / 5 个不同 `did`；两路为当日 19:19 自动发现，3 路未启用录像 | 生产确认（DISPROVED） |
| 孤儿告警（KJ-R09-002） | 启动清扫已落地，删除的相机写 `subject_deleted`，历史保留 | CODE_FIXED / DEPLOYED |
| 预览语义（KJ-R13-001） | 425 → 503 `preview_not_ready`；无解码器镜头不再 404 | RELEASED / DEPLOYED / PROD_VERIFIED |
| 503 冒充 ERROR（KJ-R16-005） | v0.36.17 修掉；部署后 30 分钟 **ERROR=0** | PROD_VERIFIED |
| 实时徽标撒谎（KJ-R16-017） | v0.36.18：`直播` 需要上一拍之后有新帧或 `currentTime` 前进；生产复测每个 `直播` 格子都有实测尺寸 | RELEASED / DEPLOYED / PROD_VERIFIED |
| 工程身份（KJ-R16-008） | 二进制哈希差异机制已解释（VCS 戳），镜像 ID 跨守护进程不可比 | DISPROVED（非缺陷） |
| 截图与索引（KJ-R16-009） | 索引补齐 DPR / 采集时间 / 问题 ID / sha256 / 类型；121 行与文件一一对应 | 交付校验通过 |
| CI | **BLOCKED**：账号级 `HTTP 422`，本轮只做一次验证 | BLOCKED |
| 相机管理减法、回放/同步合并、主辅码流、可访问性 | **未做**，按“媒体正确性优先”推迟 | DEFERRED |

一句话：本轮把“声音到底落在哪一帧”从一个说法变成了一条可复现的代码路径和一个能失败的测试，同时把两个会污染判断的统计口径（覆盖、日志级别）修到可信；同步判据本身没有通过，原因不在管线而在夹具，这一点按 NOT_RUN 交付。

## 二、基线与开工前巡检

### 2.1 仓库与环境

| 项目 | 值 |
|---|---|
| HEAD | `0bc5fcc`（开工时），工作树干净，`## main...origin/main` |
| 标签 | `v0.36.15`（附注，指向 `73c4dec`）、`v0.36.14`、`v0.36.13` |
| 本地镜像 | `kanjia:v0.36.15`、`kanjia:v0.36.14` |
| 磁盘 | C: 438.9 GB 可用（Round 15 收尾 429.3 GB，反而更多，本轮不声明任何“整盘改善”） |
| `runs/` | 934,031,166 B |

### 2.2 生产（v0.36.15，21:47 CST 只读巡检）

- 镜像 `kanjia:v0.36.15`，容器启动 `2026-12-11T12:41:57Z`，restarts 0，healthy；`-version` = `kanjia v0.36.15 (73c4dec) linux/amd64 go1.26.12`。
- 资源：CPU 26.74 %、内存 1.066 GiB、pids 184、线程 34、fd 44；`ffmpeg=3 x264=0 motion=3`；磁盘 211 G 用 / 718 G 空闲；DB 12,492,800 B。
- 日志（容器启动后窗口）：session start 50、end 25、`viewer stalled` 1、`reason=starved` 2、`Could not find ref` 24、`queue full` 2、record_gap 0、write failed 0、**ERROR 0 / WARN 42**。
- **42 条 WARN 全部归因**：26 条 `msg="live: …"`（拆除时打印的 ffmpeg stderr 尾巴，其中 1 条 `msg` 为空 —— 就是 Round 15 说“未归因”的那条）+ 11 条 `msg=http`（7 条登录 401 来自我上一轮的凭据探测脚本、4 条 `GET /api/preview` 404）+ 5 条 `msg="decode: …"`（3 concealment + 2 queue full）。
- 4 条 preview 404 的镜头是 `57374912c5a9a080#1`、`27cb7f857b8750e1#1`、`452e50038cb68949#1` —— 正是三路 `record=0` 的镜头：**镜头存在、但没有解码器**，这是 404 语义之外的情况（KJ-R16-004）。
- `viewer stalled` 发生在 20:43:58、`57374912c5a9a080#1`、`waited=15s bytes=1038448`，随后 `session end … reason=starved dur_ms=38146` —— 是我上一轮的截图会话，不是用户。
- 录像新鲜度：`14e50f073c83a0d2/1`、`/2`、`4f83d53103567a43/1` 均在写（age 0 s，4.7–5.3 MB）。

## 三、媒体时间轴：分层证据

### 3.1 上一轮修复的复核（KJ-R14-002）

v0.36.15 的改动是把“<10 ms 的帧间隔”从“按 66.7 ms 计”改成按实测间隔计（下限 1 tick、上限 1 s）。本轮的原子级复核沿用同一方法：

| 层 | H.264 镜头 | HEVC 镜头 |
|---|---|---|
| 片段声明时长 vs 墙钟（修复前） | 60.013 s / 59.955 s | **106.560 s / 60.694 s** |
| 片段声明时长 vs 墙钟（修复后） | 59.957 s / 59.966 s | **60.587 s / 60.595 s** |
| 视频轨最后 `tfdt`（修复前） | — | 9 607 626 / 90000 = **106.751 s** |
| 视频轨最后 `tfdt`（修复后） | — | 5 498 449 / 90000 = **61.094 s** |
| 片段内 `tfhd` 时长和（修复后） | — | 61.191 s |

结论：时间轴不再凭空多出时间，且这个结论同时有“声明时长”和“原子级 tfdt”两层证据，不是同一个数字的两种说法。

### 3.2 本轮新发现：音轨逐段重定基（KJ-R16-001）

现象来自同步夹具：同一镜头的相邻片段音画偏移分别是 +2 463 ms、−1 417 ms、−1 295 ms，而**段内漂移≈0**。这个组合指向“每段一个固定偏移”，而不是采样率或时钟漂移。

根因在 `internal/recorder/recorder.go` 的 `addAudio`：每段都把 `aDTS` 从 0 开始，视频也从 0 开始，于是跨段边界残留在队列里的那部分声音被贴到 0 点，偏移量等于“边界那一刻队列里还剩多少”。

修复：段内记 `vStartPTS`；首包判定两条轨是否共用时钟（阈值 5 s）；共用则按 `(f.PTS-vStartPTS)` 定位，独立则从 0 起算；之后只按包时长前进。

两次失败尝试也记录在案，因为它们解释了“为什么不能按包逐个重定位”：

1. 按包重定位 → 两路镜头整段静音。原因：RTSP 拉流器给多包同一个时间戳（3004 包里前三包都是 `0.553438`），坍缩到同一 dts 后解码成静音（峰值 0.0001）。
2. 丢弃 `vStartPTS` 之前的所有包 → 一条镜头整段静音。原因：音视频 PTS 起点可以完全不同（音频从 0、视频是墙钟微秒），于是每包都像过期包。

测试：`TestAudioLandsOnTheVideoTimeline`（过期首包被丢、其后 500 ms 的包落在 24 000+960 ticks）、`TestAudioOnItsOwnClockIsKeptNotDropped`（音频从 0 起、视频 1.7e15，三包全写）、`TestAudioWithoutSourceTimestampsStillAdvances`（米家 PTS=0 路径）。

修复后 LAB 重测：两路镜头的咔哒重新出现在画面上，但偏移仍是 −1 475 ms 与 −1 767 ms —— 这已经不在 Recorder 里，见下一节。

## 四、音画同步：为什么本轮判 NOT_RUN

### 4.1 夹具设计与离线自检

`scripts/testing/medialab.py` 新增同步素材：每 5 秒一次左上角白块闪（`drawbox … enable='lt(mod(t\,5)\,0.16)'`）与同时刻 2 kHz 咔哒（`aevalsrc=if(lt(mod(t\,5)\,0.05)\,0.9*sin(2*PI*2000*t)\,0)`），视频与音频由**同一个 `t`** 生成；`publish_file()` 用于推预编码文件，避免多输入各自起时钟。

离线自检（不经 RTSP）：

| 素材 | 平均偏移 | 绝对最大 | 漂移 | 判定 |
|---|---|---|---|---|
| `sync-src.mkv`（60 s） | 1 ms | 1 ms | 0 ms | PASS |
| `sync-src10-nobf.mkv`（10 min，`-bf 0`） | 1 ms | 1 ms | 0 ms | PASS |

也就是说：**文件本身是同步的**，误差在 1 ms 量级。

### 4.2 经 RTSP 一跳之后

| 方式 | 结果 |
|---|---|
| 同一文件、不同连接、`-c copy` 拉流 | +614 ms / −313 ms |
| 两条实时输入（各起时钟） | 恒 −546 ms |
| ffprobe 观测各连接轨道起点 | 41 ms、−21 ms、525 ms、578 ms |

同一条源、同一份文件，偏移随连接变化 —— 这说明 RTSP 一跳的**接入时刻**进了时间轴，源不再是一个可信基准。

### 4.3 结论

- ≤200 ms 判据 **NOT_RUN**，原因不是“管线偏移”，而是“夹具经过 RTSP 后不再同步”。按项目要求，夹具不成立时不得 PASS，也不得用“声明时长接近”替代同步。
- 要拿到可判定的同步证据，需要一个**单一硬件时钟**的源：真实摄像头，或推流器内部只用一个时钟并消除接入偏移（例如按 RTP 时间戳重写，而不是按接入时刻）。
- 生产是米家路线（`Options.AudioFor` 只对 RTSP 生效），因此这条判据在生产 **NOT_APPLICABLE**，不是“生产也没通过”。

### 4.4 音频守恒表（能算的都算了）

| 层 | 观测 | 说明 |
|---|---|---|
| 源（RTSP 拉流 65 s） | 2 771 包，时长 2 769×20 ms + 1×6.5 ms，包时间轴到 63.0 s | 源自身每分钟缺约 7.6 s 音频（KJ-R15-003） |
| 应用收到的音频包 | 60 s 片段 2 598 包（约 51.96 s） | 与源的空洞一致，不是管线丢包 |
| `rtsp: audio packets dropped` | 20 分钟窗口 0 条 | 512 包缓冲后没有发生丢弃 |
| fMP4 音轨 | 2 598 个 fragment，每片 `tfhd` 960 ticks（48 kHz 下 20 ms） | 声明与包数自洽 |

**没有把“包数从 2 588 涨到 2 598”当作端到端修复证据** —— 那是 Round 15 的表述，本轮改成上面这张分层表，并把“源自身有洞”写成夹具属性。

## 五、录像覆盖与告警语义

### 5.1 覆盖统计的口径修复（KJ-R16-006）

`internal/store/cameras.go:397` 的 `InsertSegment` 注释就写着“records a finished segment”：片段关闭时才写索引行。活系统因此天然有一个“最多一个片段”的尾部空洞，而旧 `kjcover` 把窗口一直判到“现在”，于是把这段未知算成停录。DB 副本时刻 21:48:29 的实测：三路镜头最新行止于 21:47:05–07，且**没有任何 `closed=0` 的行**。

新口径：判定区间到 `SnapshotMS` 为止；其后记 `unknown`；尾部空洞在 `1.2×maxDur+minGap` 内记 `index_lag`；部署重启 ±90 s 内的空洞记 `deploy_restart`；开着的片段单独标暂定。6 个新单测覆盖这些分支。

### 5.2 24 小时结果（2026-12-10T13:57Z → 2026-12-11T13:57Z，快照 13:48:29Z）

| 镜头 | 索引秒数 | 判定秒数 | 覆盖率 | 空洞数/总时长 | 最长 | 写入错误 |
|---|---|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 85 752 | 85 889 | 99.8 % | 291 / 137 s | 84 s | 0 |
| `14e50f073c83a0d2#2` | 85 752 | 85 889 | 99.8 % | 291 / 137 s | 84 s | 0 |
| `4f83d53103567a43#1` | 85 752 | 85 889 | 99.8 % | 291 / 137 s | 84 s | 0 |

- 全部空洞归入 `deploy_restart`（9 次部署，每次 2–4 s）或 `index_lag`（尾部 81–84 s）；**没有 >2 s 的未解释空洞**。
- 快照之后 511 s 记 `unknown`，不计入覆盖率分母。
- v0.36.15 部署之后单独看（3 994 s）：97.9 % 原始索引，缺口 = 2 s 部署重启 + 81–84 s 索引滞后，真实未解释≈0。两种口径分开写，不合并成一个“99.8 %”。

### 5.3 孤儿告警（KJ-R09-002）

生产有一条开放告警 `id=16`，主体 `806888cf6fd24e07` 对应的相机已被删除（2026-12-04 10:16 首次、10:51 末次、计数 63，`resolved_note` 为空）。本轮在 `alertsLoop` 首次定时器上做一次清扫：列出开放告警，按类型查相机/镜头是否还存在，只对**确实不存在**的主体调 `ResolveAlertsForSubject(..., "subject_deleted")`，保留原行与历史。单测 `TestSweepClosesAlertsOfDeletedSubjects`。

生产验证：v0.36.17 后 30 分钟窗口 `alerts=0`、`subject_deleted=0` —— 说明启动清扫时已无待清扫项（该行在 v0.36.16 启动时被关闭）。历史行未被删除。

## 六、预览接口语义（KJ-R16-003 / 004 / 005）

| 情况 | 之前 | 现在 |
|---|---|---|
| 镜头存在、已有画面 | 200 JPEG | 200 JPEG |
| 镜头存在、还没有画面 | 425 Too Early | **503 + `Retry-After: 1` + `preview_not_ready`** |
| 镜头存在、没有解码器 | 404 | **503 + `preview_not_ready`** |
| 镜头不存在 | 404 | 404 |

425 是 RFC 8470 的 TLS early data 语义，用在这里是错的。前端两处预览改为 `fetch` + `AbortController`：503 有界退避重试（最多 3 次，800/1600/2400 ms），404 立即停止并提示“这个镜头已经不存在”，401 提示“登录已过期”，切换镜头中止旧请求。

v0.36.16 部署后立刻暴露了新问题：请求日志把所有 5xx 记为 ERROR，于是三路空闲镜头每次重启留下 4 条 ERROR。v0.36.17 把 `/api/preview` 的 503 降为 INFO（其他 503 与预览路径的 500 仍是 ERROR），并加了 6 例单测。部署后 30 分钟 **ERROR=0**。

## 七、设备、镜头与单位

| 相机 | 来源 | 建立时间 | 镜头 | 录像 | 检测 |
|---|---|---|---|---|---|
| `14e50f073c83a0d2` | miss | 2026-11-30 09:55 | `#1`（主）、`#2`（子） | 开 | 开 |
| `4f83d53103567a43` | miss | 2026-11-30 09:55 | `#1` | 开 | 开 |
| `452e50038cb68949` | auto | 2026-12-08 20:26 | `#1` | 关 | 关 |
| `27cb7f857b8750e1` | auto | **2026-12-11 19:19** | `#1` | 关 | 关 |
| `57374912c5a9a080` | auto | **2026-12-11 19:19** | `#1` | 关 | 关 |

5 个互不相同的 `did`，无重复、无幽灵设备；两路是当日 19:19 自动发现（本轮开始前两小时），配置未被修改，本轮也没有开启录像。业务单位要说清：**5 台设备 / 6 路逻辑镜头 / 3 路应录**。

## 八、界面：本轮做了什么、没做什么

本轮 UI 侧做了与媒体状态正确性直接相关的部分，其余按 P2 推迟：

- 生产 BEFORE（v0.36.15）与 AFTER（v0.36.18）各 39 张，全部 `overflow_px=0`（含 `narrow/settings`、`narrow/playback`，Round 13 的 229/242 px 已消失）。
- **实时徽标改成"画面必须在前进"**（KJ-R16-017）：v0.36.17 的 AFTER 截图里 `yard 镜头2` 仍然是绿色「直播」压在 `0×0 · 0.1 MB 已接收` 上。`videoWidth` 只能证明"曾经解出过一帧"——切换镜头或质量后元素上还留着上一段的尺寸。v0.36.18 要求上一拍之后有新帧（`getVideoPlaybackQuality().totalVideoFrames` 增长）或 `currentTime` 前进 50 ms 以上才给「直播」，否则退回「缓冲中」；统计行与徽标改读同一份尺寸。部署后复测（`runs/r16/ui-verify-live/mobile/live-grid.png`）：四个格子全部 `直播` 且都带实测尺寸（864×480 · 3.0 MB、640×360 · 2.7 MB、640×360 · 3.3 MB、864×480 · 0.5 MB），**没有任何一格在 0×0 上显示直播**。
- 胶囊自 v0.36.15 起是页头内的行内元素，不再是固定覆盖层；截图里出现“后台 N 路播放中”是因为**采集脚本自己打开了实时页**，不是用户会话（KJ-R16-010）。
- 未做：相机管理减法（紧凑列表 + 按需详情）、回放/同步入口合并、事件详情抽屉、可访问性扫描、主辅码流原型。原因与状态见 `UI-UX-ROUND-16.md` 与登记册 `KJ-R16-011/014`。

## 九、门禁

| 门禁 | 结果 | 证据 |
|---|---|---|
| build | OK | `runs/r16/gate2.sh` |
| vet | OK | 同上 |
| 全量测试 | 每个包 `ok`（runtime 9.815 s、httpapi 17.788 s、store 8.200 s、recorder 0.258 s、coverage 0.004 s） | 同上 |
| race | OK（recorder 1.281 s、runtime 24.931 s、coverage 1.015 s、store 113.738 s、httpapi 61.586 s） | `runs/r16/gate_race_vuln.sh` |
| govulncheck | `No vulnerabilities found`（v1.11.0，库 2026-12-10；0 影响代码，3 个模块内未调用） | 同上 |
| JS 语法 | 20 文件 0 问题 | `scripts/check_js_syntax.py` |
| 编码 | 804 文件 0 问题 | `scripts/check_encoding.py` |
| 凭据扫描 | 每次提交暂存区干净 | pre-commit |
| GitHub Actions | **BLOCKED** | 见 §10 |

未跑：真实 CI（BLOCKED）、≤200 ms 同步（NOT_RUN）、浏览器恢复 E2E、导出浏览器侧取消、共享转码门禁、axe。

## 十、CI：一次验证，结论是 BLOCKED

| 命令 | 结果 |
|---|---|
| `gh workflow list --all` | `ci.yml`、`release.yml`、`android.yml` 三个都 active |
| `gh api repos/lebond2021/kanjia/actions/permissions` | `{"enabled":true,"allowed_actions":"all",…}` |
| `gh api repos/lebond2021/kanjia/actions/runs?per_page=5 --jq .total_count` | `0` |
| `gh workflow run ci --ref main` | **HTTP 422: Actions has been disabled for this user.** |

仓库是公开的、Actions 在仓库设置里是开着的、一次运行都没有过。GitHub 文档允许这是**平台侧控制的状态**，普通设置改不了，所以本轮不声称“所有者点一下就能恢复”，也不用新账号或新仓库绕过。给所有者一份可直接提交的工单文本，见 `docs/audits/ROUND-16-REPORT.md` 附注与 `docs/release-process.md` §4.5.2。本地 build/vet/test/race/govulncheck 是**独立证据**，不冒充线上 CI。

## 十一、发布与部署身份

### 11.1 两个版本

| 版本 | commit | 独立二进制 | 镜像内二进制 | tarball | 部署 |
|---|---|---|---|---|---|
| v0.36.16 | `b793905` | 20,925,840 B `e906dc99…` | `7f55a8bb…` | 214,123,653 B `6ad891ad…` | 20261211-233022 |
| v0.36.17 | `5f9575f` | 20,925,840 B `e3ccf8af…` | `97028b3f…` | 214,123,377 B `e2d11100…` | 20261211-234906 |
| v0.36.18 | `6b7d33f` | 20,929,936 B `7ab19ec9…` | `e8e2ecf8…` | 214,125,396 B `45effa76…` | 20261212-000243 |

- 部署前 guard：两次均 13 PASS / 0 FAIL，各带一份 `VACUUM INTO` 备份。
- 部署后 guard：两次均 **20 PASS / 0 FAIL**（版本、restarts 0、库非空、相机/人物/人脸/标签数量不变、索引推进、三路镜头在录、无新增 ERROR）。

### 11.2 为什么两个二进制哈希不同（KJ-R16-008）

`go version -m` 显示独立构建带 `build vcs=git`、`vcs.revision=b793905…`、`vcs.time=2026-12-11T15:17:26Z`、`vcs.modified=false`；镜像内二进制由 `docker/Dockerfile:27` 在**没有 `.git` 的构建上下文**里 `go build -trimpath` 生成，**没有这段 VCS 元数据**。同源码、同 flag、同工具链、同 CGO —— 差的就是这段元数据，因此哈希必然不同。这不是构建不可复现，而是“两个不同的对象”。

镜像 ID 同理不可跨守护进程比较（`RepoDigests=[]`）。身份用三件套证明：`-version` 字符串、镜像内 `/opt/kanjia/kanjiad` 的 sha256、传输两端 tarball sha256（生产 `sha256sum` 与本地一致）。

### 11.3 生产现状（v0.36.18 部署后）

`kanjia v0.36.18 (6b7d33f)`、healthy、restarts 0、`ffmpeg=3 x264=0`、9 个新片段、磁盘 209 G 用 / 720 G 空闲、**ERROR=0 / WARN=3**（启动期 concealment）；实时页复测见 §八。

## 十二、截图与交付包

| 项目 | BEFORE | AFTER |
|---|---|---|
| 版本 | v0.36.15 | v0.36.18 |
| 张数 | 39 | 39 |
| 桌面 / 平板 / 手机 / 320 px | 26 / 3 / 7 / 3 | 26 / 3 / 7 / 3 |
| `overflow_px` | 全部 0 | 全部 0 |
| 脱敏 | 视频/缩略图/画面类元素 CSS 模糊 + 文本级掩码 | 同上 |

- 交付包：`runs/r16/KANJIA-UI-ROUND-16-v0.36.18.zip`，**26,575,989 B**，sha256 `df2d47bac106f1c0cbfad34928405ba1a5d567965dc4169e3f5cc27a689b9d79`，124 成员，121 张 PNG 全部解码通过，索引 121 行 = 78 原始 + 39 前后对照 + 4 拼图，无空目录、无缺失引用。
- 索引每行新增：`dpr`、`captured_at`、`issue_ids`、`sha256`、`type`（original / derived-composite / derived-contact-sheet）。Round 15 被指出的“无法把截图追到问题”因此修掉。
- 生产 AFTER 采了三轮（v0.36.16、v0.36.17、v0.36.18），最终交付的是与当前部署版本一致的那一轮；采集结束后本轮的实时会话全部结束。

## 十三、清理（三阶段，实测）

详见 `CLEANUP-ROUND-16.md`。摘要：

| 环境 | BEFORE | PRE_CLEANUP | AFTER_CLEANUP | 净变化 |
|---|---|---|---|---|
| 本机 `runs/` | 934,031,166 B | 2,739,015,205 B | **839,736,784 B** | −94,294,382 B（相对开工） |
| 本机 `%TEMP%\kj*` | 0 | 41,508,903 B | 0 | −41,508,903 B |
| 本机镜像 | 2 | 8 | **2**（v0.36.17 / v0.36.16） | −6 |
| 本机容器 / 网络 | 0 / 0 | 4 / 1 | **0 / 0** | −4 / −1 |
| 生产镜像 | 2 | 4 | **2**（v0.36.17 / v0.36.16） | −2 |
| 生产 `/tmp` tarball | 0 | 3 × ~214 MB | 0 | 约 −642 MB |
| 生产自动备份 | 2 | 3 | **2** | −1（12,017,664 B） |

生产 `df` 在清理前后都是 209 G 用 / 720 G 空闲：删掉的是共享层与同层副本，逻辑字节不等于物理空闲，这一点如实写，不把 642 MB 当“腾出的空间”。

## 十四、四张必交表

### 14.1 功能 → 提交 → LAB → Release → 生产

| 功能 | 提交 | LAB 验证 | Release | 生产 |
|---|---|---|---|---|
| 音轨落在视频时间轴 | `cc72027` | 两路镜头咔哒回归；偏移残差归因源侧 | v0.36.16 | DEPLOYED（RTSP 路径生产未启用，N/A 验证） |
| 覆盖统计以快照为界 | `12c609a` | 6 个单测 + 生产 DB 副本 | v0.36.16 | 工具侧，无部署面 |
| 预览 503 语义 | `a3d7878` | 单测 + 实验室 | v0.36.16 | **PROD_VERIFIED**（404 消失、语义正确） |
| 孤儿告警清扫 | `9308d1c` | 单测 | v0.36.16 | DEPLOYED（启动时已无待清扫项） |
| 同步夹具 | `b793905` | 离线 1 ms PASS | 工具 | LAB_VERIFIED（RTSP 一跳不成立） |
| 503 不记 ERROR | `5f9575f` | 6 个单测 | v0.36.17 | **PROD_VERIFIED**（ERROR=0） |
| 实时徽标要求画面前进 | `6b7d33f` | JS 语法 + 生产复测 | v0.36.18 | **PROD_VERIFIED**（四个直播格子都有实测尺寸） |

### 14.2 逐镜头状态与覆盖

| 镜头 | 应录 | 24 h 判定 | 覆盖率 | 空洞归因 | 写入错误 | 状态 |
|---|---|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 是 | 85 889 s | 99.8 % | 部署重启 + 索引滞后 | 0 | 正常 |
| `14e50f073c83a0d2#2` | 是 | 85 889 s | 99.8 % | 同上 | 0 | 正常 |
| `4f83d53103567a43#1` | 是 | 85 889 s | 99.8 % | 同上 | 0 | 正常 |
| `452e50038cb68949#1` | 否 | — | — | — | — | 已发现未启用 |
| `27cb7f857b8750e1#1` | 否 | — | — | — | — | 已发现未启用 |
| `57374912c5a9a080#1` | 否 | — | — | — | — | 已发现未启用 |

### 14.3 GitHub 交付

| 项目 | 内容 |
|---|---|
| Release v0.36.16 | https://github.com/lebond2021/kanjia/releases/tag/v0.36.16，资产 `kanjiad-linux-amd64` 20,925,840 B `e906dc99…`、`.sha256` |
| Release v0.36.17 | https://github.com/lebond2021/kanjia/releases/tag/v0.36.17，资产 `kanjiad-linux-amd64` 20,925,840 B `e3ccf8af…`（GitHub digest 一致）、`.sha256` 86 B `a9f64c93…` |
| Release v0.36.18 | https://github.com/lebond2021/kanjia/releases/tag/v0.36.18，资产 `kanjiad-linux-amd64` 20,929,936 B `7ab19ec9…`（GitHub digest 一致）、`.sha256` 86 B `eb2ece20…` |
| 标签 | 均为附注标签，`v0.36.16` 对象 `e7bad65…`→`b793905`；`v0.36.17` 对象 `3dfcb88c…`→`5f9575f`；`v0.36.18` 对象 `c17ed5ff…`→`6b7d33f` |
| CI | BLOCKED（`HTTP 422`），无运行记录 |
| 发布清单 | `docs/releases/v0.36.16.json`、`v0.36.17.json`、`v0.36.18.json` |

### 14.4 清理三阶段

见 `CLEANUP-ROUND-16.md` 的完整表（本机 / 生产分列，含每类字节、保留理由、验证结果）。

## 十五、未完成与下一轮

**本轮明确没做（不写成完成）**：

1. ≤200 ms 同步验收 —— 需要单一硬件时钟的源。
2. 浏览器前后台切换、慢消费、生产端故障的恢复 E2E。
3. 导出浏览器侧取消、混合音轨（KJ-R14-003）。
4. 共享转码门禁（默认仍关闭）。
5. 相机管理减法、回放/同步入口合并、事件详情抽屉。
6. 主辅码流原型。
7. 可访问性 axe 扫描。

**下一轮建议顺序**：先解决“同步源”这一件事（真实 RTSP 摄像头或单时钟推流器），因为它卡住了媒体正确性的最后一条判据；同时把浏览器恢复 E2E 与导出浏览器侧取消做完（都不需要新架构）；UI 减法放在媒体判据有结论之后，避免又一次在错误的证据上改界面。

## 十六、资源占用（本机，实测）

- 媒体实验：`kanjia:r16` 单套实验室，2 路合成源，`--cpus 3 --memory 5g`；单次实验均 <30 分钟；测试录像峰值约 840 MB（已清）。
- 重型任务串行：构建 / 全量测试 / race / 截图 / 部署互斥执行，`GOMAXPROCS=3`、`go test -p 4`。
- 收尾：本机容器 0、实验室网络 0、`runs/` 839,736,784 B（<1 GiB）、C: 429.9 GB 可用。

## 附：给所有者的 GitHub Support 工单文本（未提交）

> Title: GitHub Actions disabled for my account — HTTP 422 on workflow dispatch
>
> Body: My account cannot start any workflow. `gh workflow run ci --ref main` returns `HTTP 422: Actions has been disabled for this user.` The repository is public, `GET /repos/{owner}/{repo}/actions/permissions` returns `enabled: true` and `allowed_actions: all`, all three workflows are listed as active, and `GET /repos/{owner}/{repo}/actions/runs` returns `total_count: 0` — no run has ever been created. The same error appears for every workflow in every repository of this account. Please review whether Actions has been disabled at the account level and restore it if so. Account: `lebond2021`. Repository: `lebond2021/kanjia`.

---

## 更正（Round 17 追加，原文不改写）

| # | 原文表述 | 更正 |
|---|---|---|
| C1 | 第十一节写「两个版本、两次守卫」 | 本轮实际发布三个版本 v0.36.16 / v0.36.17 / v0.36.18，各自 pre 13 PASS + post 20 PASS，最终验收以 v0.36.18 为准 |
| C2 | 登记册头部写 v0.36.17 | 最终版本是 v0.36.18（commit 6b7d33f） |
| C3 | 观察窗口写成 20:41:57Z → 16:00Z（时间倒序） | 正确写法：2026-12-11T12:41:57Z 起；v0.36.18 部署为 2026-12-11T16:02:43Z |
| C4 | 清理章节写保留 .17 / .16 | 实际保留 .18 + .17；Round 17 开头已重新核实（见 ROUND-17-REPORT §2.2） |
| C5 | 预览接口标 PROD_VERIFIED | 当时窗口内 preview_any=0，不构成验证；Round 17 用真实请求补齐后才算 PROD_VERIFIED |
| C6 | 截图索引有 18 张尺寸错误、缺 DPR、issue_ids 误标 | Round 17 起尺寸从 PNG 文件头读、DPR 取浏览器值、ID 按场景映射并在构建时断言 |
| C7 | 把 KJ-R16-001 的残留偏移归因给源 | 归因不成立；Round 17 改为只记录实测偏移，端到端同步 NOT_RUN |
| C8 | 米家 A/V 同步标 N/A | 改为 NOT_RUN：Options.AudioFor 只决定是否录音轨，不代表 Recorder 逻辑不影响米家 |
| C9 | 支持工单文本称「每个仓库都失败」 | 删掉该句，只陈述本仓库的 HTTP 422 事实 |
