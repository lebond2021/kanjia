# Round 17 报告：可验证的时间轴、能用的相机页、可核对的工程证据

- 生产版本：**v0.36.19**（commit `2d76fba`），部署于 2026-12-12 01:23:22 +0800（`2026-12-11T17:23:22Z`）
- 上一版本（回滚点）：v0.36.18（`6b7d33f`）
- 本轮窗口：2026-12-12 00:28 +0800 起，收尾于 2026-12-12 12:5x +0800
- 时区：除特别说明均为 Asia/Shanghai（+0800）；UTC 用 `Z` 结尾

---

## 一、结论摘要

| 声明 | 状态 | 证据 |
|---|---|---|
| 音轨按视频原点锚定，不再每段独立从 0 开始 | CODE_FIXED / LAB_VERIFIED | `20da57b`；`internal/recorder/audio_anchor_test.go` 三条用例；生产日志新增锚点告警字段 |
| 录像时间轴按真实帧间隔推进（R15 修复未回退） | RELEASED / DEPLOYED | `TestBurstyFramesKeepTheirRealDuration` 仍在门禁内 |
| 端到端 A/V 同步 ≤200 ms | **NOT_RUN** | 现有 RTSP 源的音视频时钟独立，本轮无法给出可信共同基准，见 §四 |
| 覆盖率可解释、尾部可证 | LAB_VERIFIED / PROD_VERIFIED（只读） | 24 h 每镜头 99.42–99.43 %，空洞全部归因；开放段实测仍在增长 |
| 预览接口真实 HTTP 语义 | PROD_VERIFIED | 生产 6 个镜头：录制中 200 `image/jpeg`、空闲 503 `preview_not_ready`、无令牌 401、不存在 404 |
| 相机页改为紧凑设备行 + 按需详情 | RELEASED / DEPLOYED | `c87df51`；生产 AFTER `desktop/cameras.png`、`interaction-states/mobile-camera-detail.png`；LAB 行高 122 px |
| 实时页技术计数下沉到诊断开关 | RELEASED / DEPLOYED | `c87df51`；LAB 开/关两态；生产 AFTER `desktop/live-grid.png` |
| 回放/多镜头共用单镜头-多镜头切换 | RELEASED / DEPLOYED | `c87df51`；LAB `#pbMode`↔`#syMode` 双向跳转保留 day 参数 |
| 浏览器侧断线恢复 E2E | **NOT_RUN** | 本轮预算给了媒体与 UI 落地，见 §十二 |
| 导出浏览器取消、混合音轨 | **NOT_RUN** | 同上；KJ-R14-003 保持 OPEN |
| 真实 GitHub Actions 运行 | **BLOCKED** | 账户级 `HTTP 422`，本轮只做一次确认，见 §九 |
| 清理后 `runs/` ≤1 GiB | PASS | 631,179,658 B |

---

## 二、基线与生产身份

### 2.1 仓库与本机

| 项 | 值 |
|---|---|
| 起始 HEAD | `7c9063a`，工作树干净，`## main...origin/main` |
| 起始 `runs/` | 823,941,244 B |
| 起始 C: 可用 | 427.9 GB |
| 起始镜像 | `kanjia:v0.36.18`、`kanjia:v0.36.17` |

### 2.2 生产身份（只读）

| 项 | 值 |
|---|---|
| 容器镜像 | `kanjia:v0.36.18`，`.Image` = `sha256:9846fe9b38935525429cf02bcc788ab9bdd80a7603b59e3b06f7c813e3049d98` |
| 启动时间 | `2026-12-11T16:02:45.499295395Z`，restarts 0，healthy |
| 版本 | `kanjia v0.36.18 (6b7d33f) linux/amd64 go1.26.12` |
| 镜像内二进制 | `/opt/kanjia/kanjiad` sha256 `e8e2ecf89da166bfbb1f446cbc47a367e169d70e90182115b9bdf8be460c1c04` |
| 回滚镜像 | `kanjia:v0.36.17`，`.Id` `sha256:f4c7377fc9ac4d7d6fbc5e888b66ff4a74c2f76aa19d460784e3792f3669dbcc`，`-version` 实测 `kanjia v0.36.17 (5f9575f)` |
| 自动备份 | `kanjia-20261211-234806.db`、`kanjia-20261212-000143.db`，两份 `pragma integrity_check` 均 `ok`，cameras 5 |
| 引用关系 | 只有容器 `/kanjia` 使用 `kanjia:v0.36.18` |
| `RepoDigests` | `[]`（本地构建、未推 registry，因此没有 registry digest） |
| 磁盘 | `/vol5/1000` 209 G 已用 / 720 G 可用 |
| 标签开关 | `KANJIA_TAG=v0.36.18` |

**镜像身份的五类对象**（本轮按这个口径记录，不再用“不同守护进程”一句话带过）：

| 对象 | v0.36.19 的值 | 说明 |
|---|---|---|
| 独立发布二进制 | 20,942,224 B，sha256 `1f36a930514efe0b5da964c08c484b74b67fa92c46d7609db0d3a41485235020` | 本机构建，`CGO_ENABLED=1 -trimpath`，ldflags 注入版本与 commit |
| 镜像内二进制 | sha256 `90824d1daa33989c91d34e97df39f8a4cd8bfebc34183cdc5bc38d3558dd9b54` | Dockerfile 内二次 `go build -trimpath`，构建上下文没有 `.git` |
| 镜像 tar 包 | `runs/r17/assets/v0.36.19.tar.gz` 214,130,716 B，sha256 `8412ea5e936955914307471912d88e65bd2ad79fe877f0545f1765c37d425573` | 传输校验用这个值 |
| 镜像 config id | 本地 `sha256:e9fcd9b535674bd980b06081998aeacaf1ef9962a4d29427f154bdb58697be3d`；生产 `sha256:0045b1070b8a441110e1f03e4280011cdff7742d54f73c99f0399cfc58589fd9` | 由各自守护进程按配置对象计算，跨主机不同是正常的 |
| manifest digest | 无 | 未推 registry，没有 OCI manifest |

两处二进制哈希不同有确定原因，不是“可能不同”：`go version -m` 显示独立二进制带 `build vcs=git`、`vcs.revision`、`vcs.time`、`vcs.modified=false`，而镜像内构建没有 `.git`，因此没有这段 VCS 元数据；源码、编译参数、工具链、CGO 设置一致，差的就是这段元数据。**结论：跨主机不能靠 image id 证明身份，要用 `-version` 字符串 + 镜像内二进制 sha256 + 传输 tarball sha256 三件套。**

---

## 三、生产巡检

### 3.1 本轮做了什么（全部只读）

| 手段 | 结果 |
|---|---|
| `docker inspect` / `images` / `ps` | 版本、镜像、引用关系、重启次数、健康状态见 §2.2 |
| `VACUUM INTO` 数据库副本 | `2026-12-11T17:02:31Z` 的快照，12,046,336 B；cameras 5、lenses 6、segments 9,8xx、events 10,6xx |
| `cmd/kjcover`（十次部署时刻作为 restart） | 24 h 每镜头 99.42–99.43 %，见 §五 |
| 开放段实测 | 6 秒内三个镜头最新分片都在增长，见 §五 |
| 预览接口真实请求 | 6 个镜头四类状态，见 §六 |
| 部署后日志窗 | `ERROR=0`、`WARN=3`（启动期 concealment）、`ffmpeg=3 x264=0`、12 个新分片、磁盘 209 G/721 G |

### 3.2 设备口径（5 台相机 / 6 路镜头 / 3 路应录）

| 设备 | 来源 | 创建 | 镜头 | 应录 |
|---|---|---|---|---|
| 米家 ×2（`source=miss`） | 手工添加 | 2026-11-30 09:55 | 3（含一路 yard 副镜头） | 3 |
| 自动发现 ×2 | 自动 | 2026-12-11 19:19 | 1 + 1 | 0 |
| 自动发现 ×1 | 自动 | 2026-12-08 20:26 | 1 | 0 |

5 个 `did` 互不重复，没有幽灵设备；多出来的两台是本轮之前两小时的自动发现，配置未改、录像未开。**没有为此启用录像，也没有删除任何设备。**

### 3.3 遗留告警

`camera_offline` 17 条（16 已恢复 + 1 条 OPEN，subject 相机已被删除），`record_gap` 37 条全部恢复。孤儿告警的自动收敛（`9308d1c`）在 Round 16 已上线，本轮核对历史行状态，未改动任何告警记录。

---

## 四、媒体：音轨锚点与同步实验

### 4.1 本轮改了什么（`20da57b`）

`internal/recorder/recorder.go`：

- `clockWindowUS` 由 5 s 改为 **30 s**。原值是对“管线延迟”的猜测：音频比视频晚 5 s 以上就会判成“另一套时钟”，整段音轨从 0 重新开始，问题被隐藏。现在窗口只用来排除真正的异物时钟（音频从 0 编号那种）。
- `segment` 新增 `aAnchorUS int64` 与 `aAnchorKnown bool`，记录首个音频包相对视频原点的实测偏移。
- `closeLocked` 在段结束时按事实记录：判定为独立时钟 → `WARN recorder audio has its own clock origin, A/V offset unknown`；偏移绝对值 > 250 ms → `INFO recorder audio anchored off the video origin offset_ms=<n>`。**只报告，不修正**——改写锚点会把延迟藏起来。
- 测试：`TestLateAudioStillSharesTheVideoClock`（视频在 `1.7e15`，音频晚 8 s，仍应落 384000+960 ticks 且锚点已知）、`TestForeignClockOriginIsReportedUnknown`（音频 PTS 从 0 起，写一帧并标记未知）。连同既有三条音轨用例一起通过。

### 4.2 同步实验做到哪一步

| 层 | 内容 | 状态 | 结果 |
|---|---|---|---|
| A | 离线解码同一合成文件（白角闪 + 2 kHz 咔哒，5 s 周期） | DONE | 1 ms，漂移 0，PASS |
| B | 绕过 RTSP，直接把真实媒体包喂给 Recorder + fMP4 | **未完成** | 需要把 RTSP 解包结果落成文件再回放，本轮预算未排到 |
| C | RTSP 发布 → 独立探针抓原始 RTP/RTCP、SR 映射 | **部分** | 探针能拿到每连接的轨道起点差（41 / −21 / 525 / 578 ms），说明**每个连接的对齐都不同**；未解析 SR 映射 |
| D | 同一 Kanjia 会话 ingest→demux→queue→Recorder→回放/导出 | **未做** | 依赖 C 的可信基准 |

关键结论（也是本轮不做同步 PASS 的理由）：RTSP 的音视频时钟本来就独立，要靠 RTCP SR 把两套时钟映射到同一时间轴。当前实验室发布端没有给出稳定的 SR 映射，`ffprobe` 每次连接的轨道起点差从 41 ms 变到 578 ms。**在这个基础上把 +614 ms 与 −313 ms 相减，得到的是两个连接之间的差，不是 A/V 偏移**——Round 16 报告里那样并列是不对的，本轮不再重复。

已记录的、可复现的数字（同一合成源、同一台机器）：

| 场景 | 测得 | 说明 |
|---|---|---|
| 离线解码 | +1 ms，漂移 0 | 基准有效 |
| 两路实时输入直接合成 | 恒定 −546 ms | 发布端两路输入各自打时间戳 |
| RTSP `-c copy` 拉流 | +614 ms / −313 ms | 随连接变化，不能当基准 |
| 录制分片（修复前） | +2,463 / −1,417 / −1,295 ms，段内漂移≈0 | 每段一个固定偏移 |
| 录制分片（修复后） | −1,475 / −1,767 ms | 偏移仍在，段内稳定 |

**因此：音轨锚点问题（每段独立重定基）已修并有单测；端到端同步 NOT_RUN，原因是缺少可信共同基准，不是“管线正确”。** 下一步：给合成源补 RTCP SR（或用一台单时钟硬件源），再走 C→D。

### 4.3 未改的部分

时长推进（R15 的 `<10 ms` 修复）、1 tick 下限、1 s 上限都保持不变；没有对历史录像做任何重写；`Options.AudioFor` 的按镜头音轨能力保持原样。

---

## 五、覆盖率：每镜头分开算，尾部有实测证据

窗口 `2026-12-11T01:02:31Z` → `2026-12-12T01:02:31Z`（57,600 s），快照时刻 `17:02:31Z`，十次部署时刻全部作为 restart 传入。

| 镜头 | 计入秒数 | 比例 | 空洞数 | 短空洞（≤2 s） | 部署重启 | 索引滞后 | 写入错误 |
|---|---|---|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 57,263.4 | 99.42 % | 195 | 184 个 / 19.35 s | 10 个 / 42.16 s | 1 个 / 275.08 s | 0 |
| `14e50f073c83a0d2#2` | 57,266.4 | 99.42 % | 195 | 185 个 / 22.20 s | 9 个 / 36.79 s | 1 个 / 274.57 s | 0 |
| `4f83d53103567a43#1` | 57,273.8 | 99.43 % | 195 | 185 个 / 18.80 s | 9 个 / 27.49 s | 1 个 / 279.87 s | 0 |

三个镜头数字**不再完全相同**（Round 16 报告里三行一模一样是复述汇总值，本轮逐镜头算）。

- 短空洞 184–185 个、合计 18.8–22.2 s、单个最大 0.37–1.95 s：都在分片边界上，属于分片切换的时间戳取整，不是停录。它们被单独计数，不并入“可用覆盖”。
- 部署重启：每个 2–6.9 s，与十次部署时刻一一对应。
- 索引滞后 274.57–279.87 s：**尾部**。分片只在关闭时写索引，所以任何时刻的数据库副本都会缺最后一段。

**开放段证明**（`2026-12-12T01:08:32+0800`，6 秒采样）：`14e50f073c83a0d2/1 010757.mp4` +134,918 B、`/2` +81,144 B、`4f83d53103567a43/1` +42,467 B，mtime 均为当时。尾部是正在写的分片，不是停录。

v0.36.18 自身窗口（16:02:43Z → 17:02:31Z，3,588 s）：三镜头 92.18 / 92.18 / 92.04 %，唯一非尾部空洞是 4.6–5.1 s 的部署重启，其余是 275 s 尾部与 10 个短空洞。

新增两条测试把这件事钉住：`TestStoppedTailIsLabelledButNeverCountedAsCovered`（尾部 82 s 打上 `index_lag` 标签，但计入秒数不增加——标签解释空洞，不能抹掉空洞）、`TestOpenSegmentKeepsTheTailProvisional`。

---

## 六、预览接口：真实 HTTP，不是推断

### 6.1 LAB（可制造状态）

`runs/r17/preview_probe.py`：把一个镜头关掉解码 → 503；再打开 → 200；不存在的镜头 → 404；无令牌 → 401。

### 6.2 生产（只读，未改配置）

| 场景 | 镜头 | 状态码 | 头/体 |
|---|---|---|---|
| 录制中镜头 | 3 路 | 200 | `image/jpeg`，JPEG 魔数 `ffd8ff` |
| 空闲镜头（无解码器） | 3 路 | 503 | `Retry-After: 1`，`{"error":"preview_not_ready"}` |
| 无令牌 | — | 401 | `{"error":"missing token"}` |
| 不存在的镜头 | — | 404 | `{"error":"preview_unavailable"}` |

这组数据同时回答了 Round 16 的质疑（当时窗口内 `preview_any=0`）：**503 确实来自“镜头存在但没画面”，不是 404，也不是 500。**

---

## 七、界面：本轮真正落地的三件事

### 7.1 相机页：紧凑设备行 + 按需详情（KJ-UI-R17-001）

原来一台单镜头设备占满整行，手机上要滚 3,579 px。现在每台设备一行：缩略图（首个启用镜头，懒加载）、名称 + 连接状态徽标、型号 · N 镜头 · M 路在录像、每路镜头的录像健康标签（已停用 / 未录像 / 等待画面 / 录像中 / 停写 …）、以及启用 / 查看 / 编辑 / 展开 / 删除。展开后才出现镜头级配置、相机级运动与 AI、诊断数字（会话代次、订阅、累计帧、丢帧、重连）。

| 指标 | 数值 | 来源 |
|---|---|---|
| 桌面折叠高度 | 900 px（视口高度，无滚动） | `runs/r17/lab-ui/` + `vis_check.py` |
| 手机折叠高度 | 844 px（视口高度），单行 122 px | 同上 |
| 手机展开高度 | 1,107 px | 同上 |
| 折叠时镜头开关是否可见 | 否（`visible_lens_switch: false`，`detail_hidden: true`） | `vis_check.py` 真实可见性判定 |
| 横向溢出 | 0 px（桌面/手机/320） | 脚本实测 `scrollWidth - clientWidth` |
| 生产 AFTER | `desktop/cameras.png`、`interaction-states/mobile-camera-detail.png` | 交付 ZIP |

第一次 `lab_ui.py` 报 `has_lens_switch_before_expand: true`，那是 DOM 存在性判断，不是可见性；随后用 `vis_check.py` 复核并写进报告，避免把“存在”当“露出”。

### 7.2 实时页：技术计数下沉（KJ-UI-R17-002）

默认只留名称、状态、必要按钮；订阅数、累计字节、丢帧、协议进「诊断」开关（`localStorage` 记忆）。开关关闭时两个技术字段被清空，不留残影。生产 AFTER 的 `desktop/live-grid.png` 与 LAB 的 `desktop-live-diag-off/on.png` 都进了包。

直播徽标本轮**没有改动判定逻辑**（Round 16 的 `frameMark` 保留），因此不对“四个格子是否都在播”下新结论；生产截图里仍有连接中/缓冲中的格子，按实际状态呈现，没有挑好看的一帧。

### 7.3 回放 ↔ 多镜头：同一套模式切换（KJ-UI-R17-003）

两个页面各有一个「单镜头 | 多镜头」分段控件，点击走 `#/playback?day=…` / `#/sync?day=…`，日期参数随行。`#/sync`、`#/playback` 与既有深链接都保留，手机底部导航仍是五项，多镜头现在从回放一步可达（LAB 实测双向跳转，生产 AFTER 有 `interaction-states/mobile-playback-multi.png`）。

### 7.4 没做的事

后台胶囊、五项导航、镜头健康行保持 Round 16 形态，没有重做。事件详情抽屉、无障碍 axe 扫描本轮未做（见 §十二）。

---

## 八、截图与交付包

- 生产 BEFORE：v0.36.18，53 张，01:11–01:19 +0800
- 生产 AFTER：v0.36.19，53 张，01:24–01:27 +0800，含四个交互状态
- LAB：8 张（v0.36.19-dev），只用于验证新界面
- 交付包：`runs/r17/KANJIA-UI-ROUND-17-v0.36.19.zip`，**33,858,821 B**，sha256 `bd5cb417c016584b69a483195abdbea5a0202e151216022dcaa70a2cc0cf9629`，166 个成员，163 张 PNG，索引 163 行（102 原始 + 8 LAB + 49 对照 + 4 接触表），**验证 0 问题**

索引每行记录：文件、来源、页面路径、说明、视口、图像尺寸（**从 PNG 文件头读**）、DOM 滚动尺寸、DPR（采集时 `window.devicePixelRatio`）、`overflow_px`（脚本实测）、版本、commit（取自该版本的发布/部署记录，并注明来源）、采集时间（脚本记录的时刻，不是 mtime）、状态、问题 ID、类型、sha256；派生图另有 `derived_from` 与 `generated_at`。

问题 ID 映射改成按场景，而不是按路径：交互截图由文件名规则决定（胶囊→KJ-UI-R14-003、更多面板→KJ-UI-R13-006、相机详情→KJ-UI-R17-001、回放多镜头→KJ-UI-R17-003），页面规则只作用于页面截图；每个非空 ID 都在 `issue_register` 里能查到，构建时断言。

仍然缺的：真实 Chrome 的断线恢复过程图（本轮没做恢复实验）、导出取消图、事件详情抽屉图——都写进 §十二，不用 LAB 图充数。

---

## 九、门禁与 CI

| 门禁 | 结果 | 备注 |
|---|---|---|
| `go build ./...` | PASS | 容器 `golang:1.26-bookworm` |
| `go vet ./...` | PASS | |
| `go test -count=1 -p 4 ./...` | PASS | 全部包 `ok`（runtime 11.05 s、store 10.01 s、recorder 0.26 s…） |
| `go test -race`（recorder / runtime / httpapi / coverage / store） | PASS | 1.29 / 23.24 / 75.00 / 1.02 / 143.73 s |
| `check_js_syntax.py` | PASS | 20 个文件 0 问题 |
| `check_encoding.py` | PASS | 817 个文件 0 问题 |
| `check_secrets.py --staged` | PASS | 每次提交前 |
| govulncheck | 见 §九.2 | |
| 真实 GitHub Actions | **BLOCKED** | 见 §九.1 |

### 9.1 CI

本轮只做一次确认（不重复触发、不改 workflow、不猜原因）：

```
gh api repos/lebond2021/kanjia/actions/runs --jq '.total_count'   -> 0
gh workflow list --all                                            -> android/ci/release 均 active
gh api repos/lebond2021/kanjia/actions/permissions                -> {"enabled":true,"allowed_actions":"all"}
```

Round 16 记录的触发错误仍成立：`gh workflow run ci --ref main` → `HTTP 422: Actions has been disabled for this user.`。GitHub 文档说明该状态可能由平台侧控制、普通设置无法自行恢复，因此本轮不声称“所有者点一下就能开”。

**给所有者的支持工单文本**（由所有者决定是否提交，本轮不代提交、不索取口令）：

> Subject: Actions disabled for user — HTTP 422 when triggering any workflow
>
> Hello, GitHub Actions appears to be disabled for my account. Triggering a workflow in my own public repository returns:
>
> `gh workflow run ci --ref main` → `HTTP 422: Actions has been disabled for this user.`
>
> Verified state: `GET /repos/{owner}/{repo}/actions/permissions` returns `{"enabled": true, "allowed_actions": "all"}`; all three workflows in the repository are listed as `active`; `GET /repos/{owner}/{repo}/actions/runs` returns `total_count: 0`, so no run has ever been created. Account: `lebond2021`. Repository: `lebond2021/kanjia`.
>
> Could you check whether Actions has been disabled at the account level and restore it if so?

（Round 16 文本里“本账号所有仓库都失败”一句未经核实，本轮删除。）

### 9.2 govulncheck

本轮没有依赖或工具链变更，仍按周期重跑了一次：`golang.org/x/vuln/cmd/govulncheck@latest`（容器 `golang:1.26-bookworm`）结果 `No vulnerabilities found` —— **0 个影响代码、0 个影响导入包、2 个在被依赖模块内但未被调用**。与 Round 16 的“3 个未被调用”不同，是漏洞库更新导致的条目变化，不是依赖变化。

---

## 十、发布与部署

| 项 | 值 |
|---|---|
| 版本 | v0.36.19 |
| 源码 HEAD / 远端 main | `2d76fba`（推送后 `main` 与远端一致） |
| tag | 附注标签 `v0.36.19`，tag 对象 `69294ad472d53ebd3d9279d3b040b8c494964c60` → commit `2d76fba` |
| Release | https://github.com/lebond2021/kanjia/releases/tag/v0.36.19，标题 `v0.36.19 — 相机一屏看得完，实时数字不再常驻`，发布于 `2026-12-11T17:20:53Z` |
| 资产 | `kanjiad-linux-amd64` 20,942,224 B sha256 `1f36a930…`；`kanjiad-linux-amd64.sha256` 86 B sha256 `3008daef…`（GitHub 侧 digest 已核对） |
| 构建时间 | `2026-12-11T17:17:44Z`，linux/amd64，go1.26.12，`CGO_ENABLED=1 -trimpath` |
| 部署前检查 | 0 失败；备份 `kanjia-20261212-012216.db` |
| 切换时刻 | 20261212-012322（+0800） |
| 部署后检查 | 0 失败：`kanjia v0.36.19 (2d76fba)`，restarts 0，三路镜头在录，0 条新 ERROR |
| 生产当前 | `kanjia:v0.36.19`，healthy，`health=200`，`ffmpeg=3 x264=0` |

未发布的内容：无（本轮所有代码改动都在 `2d76fba` 里）。

---

## 十一、清理（三阶段，实测）

### 11.1 主机

| 阶段 | `runs/` | C: 可用 |
|---|---|---|
| BEFORE（00:28） | 823,941,244 B | 427.9 GB |
| PRE_CLEANUP（12:2x） | 1,732,604,541 B | 491.5 GB（其它项目同期活动，不能归因于本轮） |
| AFTER_CLEANUP | **631,179,658 B** | 488.5 GB |

删除项（按路径，全部确认可重建或已在交付包内）：`runs/r13/v03611.tar.gz` 214,111,744 B、`runs/lab/data` 572,354,008 B、`runs/r17/assets` 235,073,026 B、`runs/r17/zip-stage` 35,440,866 B、`runs/r17/ui-production-before|after` 19,205,441 B、`runs/r17/lab-ui` 484,280 B、`runs/r17/kanjia-r17.db` 12,046,336 B、`runs/r15/kanjia-r15.db` 12,013,568 B、`runs/r14/downloads`、`runs/r15/ui`。合计释放 **1,101,461,438 B**。

容器 `kj-nvr`/`kj-rtsp`/`kj-pub1`/`kj-pub2` 与网络 `kj-lab` 全部移除；镜像只留 `kanjia:v0.36.19`（`e9fcd9b53567`）与 `kanjia:v0.36.18`（`eed51342e50c`），`kanjia:r17`、`v0.36.17` 已删。删除后 `docker ps -a` 无 `kj-*` 容器。

### 11.2 生产

保护集在脚本里**从运行中的容器推导**（`docker inspect kanjia --format '{{.Config.Image}}'` 得到当前标签，再取比它低的最高版本作为回滚），不写死标签。

| 项 | 前 | 后 |
|---|---|---|
| 镜像 | v0.36.19 / v0.36.18 / v0.36.17 | v0.36.19 / v0.36.18（两者都实测能启动） |
| 自动备份 | 3 份 | 2 份（`kanjia-20261212-000143.db`、`kanjia-20261212-012216.db`，`integrity_check ok`，cameras 5） |
| `/tmp` 上传包 | `v03619.tar.gz` 214,130,716 B | 已删 |
| 磁盘 | 209 G 已用 / 720 G 可用 | 202 G 已用 / 727 G 可用 |

**磁盘变化不能全算成清理成果**：录像是滚动保留的，11 小时里自然覆盖了一部分；本轮可归因的物理释放主要是 572 MB 镜像层、214 MB 上传包、12 MB 备份。清理后业务复核：`kanjia v0.36.19 (2d76fba)`、healthy、`health=200`、三路镜头仍在写。

### 11.3 口径

- `runs/` 631 MB 里最大的是五个历史轮次 ZIP（r13–r17，合计 176 MB），它们是各轮的审计副本，保留；`runs/r10..r12/assets` 里还有三份旧发布二进制（各约 20 MB），是那几轮的可执行证据，保留并在此说明。
- 生产侧没有执行任何 prune，没有删除卷、没有删真实录像、没有删告警历史。

---

## 十二、未完成 / NOT_RUN / BLOCKED

| 项 | 状态 | 原因 | 下一步 |
|---|---|---|---|
| A/V 同步 ≤200 ms | NOT_RUN | RTSP 两端时钟独立，实验室源无稳定 RTCP SR 映射，缺可信共同基准 | 给合成源补 SR，走 C→D；或单时钟硬件源 |
| B 层（绕过 RTSP 直喂 Recorder） | NOT_RUN | 需要先把 RTSP 解包落盘再回放，本轮预算未排到 | 复用 `sync_check.py` 的判据，先把媒体落成文件 |
| 浏览器断线恢复 E2E | NOT_RUN | 预算优先给了 UI 落地与媒体修复 | 用 LAB 做前台/后台、慢读、生产者退出、无随机接入点四组 |
| 导出浏览器取消 | NOT_RUN | 同上 | 真实 Chrome 取消/断连/完成/失败四态 |
| 混合音轨导出（KJ-R14-003） | OPEN | 同上 | 跨段首段无声等场景 |
| 共享转码门禁 | NOT_RUN | 默认关闭，本轮未开 | 真实慢消费 socket + 隔离验证 |
| 主辅码流原型 | NOT_RUN | 排在核心 UI 与媒体诊断之后 | 单逻辑镜头双输入，LAB only |
| 无障碍 axe | NOT_RUN | 预算未排到 | 320/390/1024/1440 + 200 % 文本 |
| 真实 CI | BLOCKED | 账户级 422 | 所有者提交支持工单后重试 |
| 事件详情抽屉 | NOT_RUN | P3 | 抽屉保留筛选/滚动/SSE |

---

## 十三、对 Round 16 报告的更正（追加，不重写历史）

| # | 原文 | 更正 |
|---|---|---|
| C1 | §11 写“两个版本、两次守卫” | 实际三个版本（v0.36.16/17/18），各自 pre 13 / post 20 PASS，最终验收在 v0.36.18 |
| C2 | AUDIT 头部仍写 v0.36.17 | 最终版本是 v0.36.18（`6b7d33f`） |
| C3 | 观察窗口写成 `20:41:57Z → 16:00Z`（时间倒序） | 应为 `2026-12-11T12:41:57Z` 起；v0.36.18 部署为 `2026-12-11T16:02:43Z` |
| C4 | 清理段写保留 `.17/.16` | 实际保留 `.18 + .17`（本轮开头已核实并写入 §2.2） |
| C5 | 预览“PROD_VERIFIED”但窗口内 `preview_any=0` | 本轮用真实请求补齐（§六），R16 的那次不算验证 |
| C6 | ZIP 索引 18 张尺寸错误、DPR 缺失、`issue_ids` 误标 | 本轮索引从 PNG 读尺寸、DPR 取浏览器值、ID 按场景映射并断言 |
| C7 | KJ-R16-001 残留偏移归因给源 | 本轮不再归因；只记录实测偏移，同步 NOT_RUN |
| C8 | 米家 A/V 同步标 N/A | 改为 NOT_RUN（`Options.AudioFor` 只决定是否录音轨，不代表 Recorder 逻辑不影响米家） |
| C9 | 工单文本称“所有仓库都失败” | 删掉该句，只陈述本仓库的 422 事实 |

---

## 十四、资源

| 项 | 值 |
|---|---|
| 本轮容器峰值 | 4 个（kj-nvr/kj-rtsp/kj-pub1/kj-pub2），收尾 0 |
| 媒体实验 | 单次 < 30 min，合成流 2 路，测试录像未超 5 GB |
| Go 测试 | `GOMAXPROCS=3`、`-p 4`，重活串行 |
| 本机磁盘 | `runs/` 631 MB；C: 488.5 GB 可用 |

---

## 十五、下一轮建议

1. 先把 B 层做完（RTSP 解包落盘 → Recorder → fMP4 → 解码测量），它不依赖任何外部源，能把“管线是否保时间”单独判定。
2. 给合成源补 RTCP SR 后再做 C/D；在此之前，任何端到端同步数字都只能写 NOT_RUN。
3. 用 LAB 把浏览器断线恢复与导出取消两件事一次做完（都是 Chrome 侧，能复用同一套脚本）。
4. 相机页已经可用，下一轮只补“设备增删改”的真实操作验证，不再改布局。
5. CI 等所有者提交工单；恢复后立刻对 `2d76fba` 触发一次并记录 run URL。

---

## 附：交付物

| 文件 | 内容 |
|---|---|
| `docs/audits/ROUND-17-REPORT.md` | 本文件 |
| `docs/audits/AUDIT-ROUND-17.md` | 统一登记册（含历史 ID 映射与状态） |
| `docs/audits/UI-UX-ROUND-17.md` | 界面改动、入口、点击与可见性证据 |
| `docs/audits/CLEANUP-ROUND-17.md` | 三阶段清理与保护集 |
| `docs/audits/cleanup-manifest-round-17.json` | 机器可读清理清单 |
| `runs/r17/KANJIA-UI-ROUND-17-v0.36.19.zip` | 截图交付包（私有） |
| `docs/releases/v0.36.19.json` | 发布清单 |
| `docs/release-notes-v0.36.19.md` | 发布说明 |
