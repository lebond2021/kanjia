# Round 20 报告 — 多路媒体传输与交付真实性

- 观察窗口：2026-12-13 01:25 – 16:00 +0800（生产 v0.36.21 → v0.36.22）
- 生产：`http://192.168.50.20:8600`，容器 `kanjia`，部署后 `kanjia v0.36.22 (d971b18)`
- 本机：`C:\Users\nick\Documents\micamera\kanjia`，HEAD `d971b18`（发布提交）

## 一、结论

| 结论 | 证据等级 |
|---|---|
| 实时墙会把自己页面的接口饿死，根因是浏览器对单一源的六条 HTTP/1.1 连接被六路媒体占满 | 生产确认（页内 `fetch` 3/3 在 60 s 上限处 `AbortError`，关墙 7.7 ms） |
| v0.36.22 用**有界降级**把页面从「互相饿死」拉回可用：同页最多四路媒体、其余「等待资源」、离开页面即断开 | 已发布、已部署、生产确认（8.9–12.8 ms，全部 200） |
| 六路**同时播放**仍未达成；需要复用一条连接的多路传输，本轮未实现 | 未完成，明确不声明 |
| Round 19 交付包里有 5 张实时墙交互图含真实监控画面（采集脚本未走脱敏） | 生产确认；已出更正包并排除这 5 张 |
| 09:25 的容器重启不是崩溃，是令牌刷新后进程主动退出让 Docker 重启 | 源码 + 日志确认（KJ-R20-001） |
| 生产 6 路镜头里 5 路可看，第 6 路是真实离线的小米云通道设备 | 生产确认（连续 225 条 `no cloud relay servers returned`） |

一句话：这一版修的是「实时墙把自己弄死」，不是「六路并发」；两者不能混为一谈。

## 二、基线

| 项 | 值 |
|---|---|
| 起始 HEAD | `2bcd3ce`（Round 19 文档提交），工作树干净，与远端同步 |
| 起始 `runs/` | 689,542,393 B |
| 起始 C: 可用 | 404.50 GB |
| 起始生产版本 | `kanjia v0.36.21 (8726ada)`，`.Image` `sha256:ef4a8e9d2efd…` |
| 起始镜像 | `kanjia:v0.36.21` + `v0.36.20`（本地与生产各一对） |
| 起始备份 | `kanjia-20261213-003442.db` 12,414,976 B、`-012417.db` 12,431,360 B，两者 `integrity ok` |
| Docker 根 | 生产 `/vol6/docker`（与录像卷 `/vol5/1000` 不同盘，磁盘数字不可互相代替） |

## 三、生产巡检（四个时点）

### 3.1 开工（v0.36.21）

- 容器 `running`、`restarts=1`、`healthy`，`uptime_s=17947`。
- 09:25:21 +0800 有一次重启：`docker inspect` 显示 `ExitCode=0`、`OOMKilled=false`、策略 `unless-stopped`；日志里两条 `msg=starting`（01:25:18 与 09:25:21）。主机已连续运行 14 天 3:13，Docker 守护进程自开机未重启。
- 根因见 §四（KJ-R20-001）。
- 备份、镜像、磁盘、`/tmp` 均无异常；`/tmp` 无残留发布包。
- 日志窗口（当前容器，自 01:25 起）：`miss: lens disconnected` 225 条、`upstream ended` 45 条、`no frames since connect, forcing reconnect` 45 条，**全部来自 `27cb7f857b8750e1#1` 一路**（约每 2.5 分钟一轮，`attempt=44/45`，`err="dial: cs2: no cloud relay servers returned"`）。这不是应用抖动，是一台只能走小米云通道的设备拿不到中继。
- 告警：`id=55 camera_offline subject=27cb7f857b8750e1 count=863` 仍在开；`id=16`（已删除相机 `806888cf6fd24e07`）`resolved_ms=1797003030498`、`resolved_note='subject_deleted'`，**保持关闭，不重开**。

### 3.2 部署后（v0.36.22，2026-12-13 15:30:51 +0800）

- `guard.py post --expect-version v0.36.22`：**0 失败**；标签 3→3，段 9,644，三路录像 0.4 分钟前仍在写，新增 ERROR 0。
- 容器 `running restarts=0`，`kanjia v0.36.22 (d971b18)`，`/api/health` 200。

### 3.3 截图后

- 页内接口 8.9/9.3/9.0 ms（v0.36.21 上是 3/3 在 60 s 上限失败）；单画面 `videos: 1`。
- 六宫格：4 路在播（`4f83d53103567a43#1` 864×480 345 帧、`14e50f073c83a0d2#1` 640×360 338 帧、`#2` 338 帧、`57374912c5a9a080#1` 864×480 264 帧，其中最后一路是 `record=false` 的只看镜头），2 路「等待资源」（`27cb7f857b8750e1#1` 离线、`452e50038cb68949#1` 排队）。

### 3.4 清理后

- 生产：`kanjia:v0.36.22` + `kanjia:v0.36.21`，三个备份（见 §八），`df` 183 G 用 / 746 G 可用，容器 `running restarts=0`，`health=200`。
- 本机：`kanjia:v0.36.22` + `v0.36.21`；`runs/` 723,191,346 B；C: 402.4 GB 可用。

## 四、KJ-R20-001：09:25 的重启

- 日志序列：`09:25:18.935 xiaomi: access token refreshed expires_in_h=72` → `09:25:19.774 restarting to apply changes reason="scheduled refresh"` → `09:25:21.391 msg=starting`。
- 源码：`internal/runtime/token.go:232` 的 `restartSoon`，由 `tokenLoop`（同文件 280 行）在刷新后的令牌与旧令牌不同时调用；228 行注释写明原地重新初始化 MIoT 库不安全（CS2 线程会活过一次重新握手，进程随后 SIGSEGV），所以主动退出、交给 Docker 的 `unless-stopped` 拉起。
- 结论：**不是崩溃、不是主机重启、不是 cron**（`/etc/cron.d` 与 systemd 定时器在该时刻没有任何条目；`docker events` 已不保留那么早的记录；`.env` 修改时间 01:25，compose 文件 2026-12-09）。
- 影响：约 2 秒不可用，实时会话与正在写的那一段被中断，重启计数看起来像故障。
- 未做：把原因写进 health/状态页、测量真实空窗、评估能否避免重启。已登记，未修。

## 五、KJ-UI-R19-002：证据与修复

### 5.1 证据（生产 v0.36.21）

| 场景 | 页内 `/api/health` |
|---|---|
| 关掉实时墙 | p50 7.7 ms / p95 10.5 ms，0 次失败（12 次） |
| 打开实时墙（六格） | 12/12、20/20 全部在 5 s 上限 `AbortError` |
| 单画面播放，60 s 上限 | 3/3 在 60,000 ms 处 `AbortError`；同刻 Python 直连 2–26 ms |
| Resource Timing | `open` 条目 0（MSE 取流对 Resource Timing 不可见），`videos: 6`——单画面时其余五路仍在隐藏容器里活着 |

结论：不是服务端慢、不是代理、不是主线程阻塞，而是页面把同源的六条 HTTP/1.1 连接全用在媒体上，自己的接口排不上队。

### 5.2 修复（有界降级，不是并发）

`internal/web/dist/assets/js/views/live.js`：

- `MEDIA_BUDGET = 4`：同页最多四条媒体流，超出显示「等待资源」，title 说明原因。
- `mountTiles()` 先算本页 `list`，再对不在 `keep` 里的条目 `pool.stopOne(...)` 并删除——离开页面的镜头不再占连接。
- `syncStreams()` 用 `streaming` 计数控制 `want`，超预算即停。

明确不做：新端口/域名/TLS/反代（需所有者单独授权）、WebSocket 多路传输（本轮预算不够安全落地）。所以**六路同时播放仍未达成**，这一版只保证页面可用。

### 5.3 验证

- LAB（`kanjia:r20` = v0.36.22-dev，2 路合成源 → 6 逻辑镜头）：6 格挂载、**4 路在播且帧在前进**（441/480/443/480），2 路「等待资源」，页内接口 2.8–5.1 ms 全 200；单画面时 `videos: 1`。
- 生产：见 §3.3。

## 六、隐私更正（Round 19 交付包）

- 问题：`runs/r19/ui-production-after/interaction-states/desktop-live-6*.png`、`desktop-live-page2.png`、`desktop-live-picker.png` 由 `prod_wall.py` 采集，该脚本从不调用脱敏，图片里是真实监控画面与设备名。**原包不得分发。**
- 更正包：`runs/r19/KANJIA-UI-ROUND-19-CORRECTED.zip` 20,073,457 B sha256 `e177a994…d9413`，171 张收录、**5 张排除**、175 个成员、`problems: []`。每行保留原始采集时间与版本，另记 `redaction_reprocessed_at` 与新旧哈希；被排除项写进 `excluded.json` 并说明原因，不假装是新采集。
- 一次走偏：第一版把「遮罩覆盖率 <5%」当安全判据，误排 96 张（没有画面的页面天然是 0）。覆盖率不是隐私判据，已改成「只排被点名的交互图及其合成图」。
- 新管线：`scripts/tools/mask_shots.py` 是唯一交付后处理器——按 DOM 矩形涂不透明底色、逐点校验（容差 2）、标签不再从原图回贴（回贴会把周围真实画面带出来），需要保留的文字写进索引或画在安全底色上。

## 七、截图与交付包

- BEFORE：`runs/r20/ui-production-before`（v0.36.21）50 行，21 行有遮罩像素、29 行无可遮罩区域（`noop`）、0 行校验失败；3 个问题：`cameras-detail`、`cameras-edit`、`mobile-camera-detail` 在旧版本上因连接被占而超时——这本身是缺陷证据。
- AFTER：`runs/r20/ui-production-after`（v0.36.22）**53 行，problems 0**，同样三条现在都能采集。
- 包：`runs/r20/KANJIA-UI-ROUND-20-v0.36.22.zip` **13,278,771 B** sha256 `3531f89cb3af545c27b3bbc73a6980252cf66e44d0d1dd195081059127b1ba56`，157 个成员、154 行索引、`problems: []`；含 README、`screenshot-index.json`、`SHA256SUMS.txt`、`production/{before,after}/…`、`before-after/`、`interaction-states/`、`laboratory/wall6-lab.png`（唯一 LAB 图，合成源）。
- 每行字段：`file/path/source/version/commit/viewport/dpr/image_w/image_h/scroll_w/scroll_h/overflow_px/type/state/issue_ids/masked_* /bytes/sha256`；`noop` 明确表示「这张没有可遮罩的画面」，不是漏遮。
- 未打包：`runs/r20/pool-prod-six.png`、`wall6-prod.png` 是未脱敏的探针图，已在清理中删除。

## 八、门禁、发布、部署

- 门禁（`golang:1.26-bookworm`，`GOMAXPROCS=3`）：BUILD_OK、VET_OK、`internal/web 0.006s`、`internal/httpapi 19.841s`、`internal/runtime 9.458s`；`check_js_syntax.py` 20 文件 0 问题；`check_encoding.py` 843 文件 0 问题；提交前 `check_secrets.py --staged` 干净。
- 发布：tag `v0.36.22`（对象 `eda988f2…`）→ `d971b18`；二进制 20,950,416 B `d5bb6201…`；`.sha256` 86 B `72d8e6b7…`；Release id 480183822，2026-12-13T07:26:44Z。
- 镜像：本地 ID `sha256:ceb2e0b3…`（manifest 摘要，containerd 存储），生产 `.Image` `sha256:1098a917…`（config 摘要，classic 存储）——同一镜像的不同对象类别；身份由 `-version` 字符串 + 镜像内 `/opt/kanjia/kanjiad` sha256 `1ba45172…` 证明。tar 214,134,274 B `dfd73ad8…`。
- 部署：`pre` 0 失败（备份 `kanjia-20261213-152927.db`），切换 15:30:51 +0800，`post` 0 失败。
- CI：`gh api …/actions/runs` 仍返回 `HTTP 422`，本轮只验证一次、不改工作流、不猜原因，记为 BLOCKED。

## 九、清理

- 本机：`runs/` **1,801,435,348 → 723,191,346 B**（释放 1,078,244,002 B）；删除内容：实验室容器 `kj-nvr/kj-rtsp/kj-pub1/kj-pub2`、网络 `kj-lab`、镜像 `kanjia:r20` 与 `kanjia:v0.36.20`、`runs/lab`、`zip-stage`、两个截图目录、`runs/r20/assets`（tar + 二进制）、两张未脱敏探针图、`__pycache__`。删除前先用 `zipfile.testzip()` 校验交付包。
- 生产：删 `kanjia:v0.36.20`（4 层），保留 `v0.36.22`（在跑）与 `v0.36.21`（回滚）；`/tmp` 的部署脚本与上传工具已删；备份 3 份**全部保留**——`rotate_backups.py` 的 dry run 输出 `nothing to delete`，因为三份都是用途受保护的 `pre-upgrade`，这是 fail-closed 的结果，不是「保留两份」的承诺被打破。
- 磁盘：生产 183 G 用 / 746 G 可用（与清理前 184 G/746 G 基本持平，逻辑删除不等于物理释放）；本机 C: 402.4 GB 可用，比开工时少 2.1 GB——这一轮新增了 13 MB 交付包与文档，缺口不在本项目可归因范围内，不作整体磁盘改善的声明。

## 十、未完成

| 项 | 状态 | 下一步 |
|---|---|---|
| 六路同时播放 | NOT_RUN | 复用一条连接的多路传输（HTTP/2 或同源 WebSocket）；需要新端口/证书时先取得所有者授权 |
| 9/16 真实并发 | NOT_RUN | 传输到位后再测；当前只有布局 |
| RTSP 音画同步 B/C/D 层 | NOT_RUN | B 层用真实 Opus 包进 Recorder；C 层解析 SR/SSRC；D 层同会话逐层计数 |
| 浏览器导出取消 / 混合音轨 | NOT_RUN | 用合成历史文件跑真实 Chrome 下载、取消、断开、完成 |
| 共享转码门禁 | NOT_RUN | 单镜头 1/2/3 观看者的慢消费者背压 |
| 主辅码流原型 | NOT_RUN | LAB 单逻辑镜头双输入 |
| 无障碍扫描 | NOT_RUN | axe 有界扫描 + 320/390 键盘 |
| 重启原因可见性（KJ-R20-001） | DEFERRED | 写进 health/状态页并测量空窗 |
| CI | BLOCKED | `HTTP 422`，工单由所有者决定是否提交 |

## 十一、四张表

### 11.1 功能 → 提交 → 验证 → Release → 生产验收

| 功能 | 提交 | 测试环境与断言 | Release | 生产验收 |
|---|---|---|---|---|
| 实时墙不再饿死页面接口 | `d971b18` | LAB `kanjia:r20` 6 格 4 播 2 等待、页内接口 2.8–5.1 ms 全 200；生产前后对比 60 s `AbortError` → 8.9–12.8 ms | v0.36.22 | 已部署并实测 |
| 离开页面的镜头断开连接 | `d971b18` | LAB 单画面 `videos: 1` | v0.36.22 | 生产单画面 `videos: 1` |
| 统一脱敏后处理器 | `d971b18` | 50/53 行逐点校验，0 失败；`noop` 明确标注 | v0.36.22 | 53 行 problems 0 |
| R19 更正包 | 未入库（产物） | 171 收录 / 5 排除 / CRC 通过 | — | 私有交付 |

### 11.2 每镜头录像与观看

| 镜头（匿名） | record | 计划 | 生产观看 | 说明 |
|---|---|---|---|---|
| 镜头 A | 1 | 全天 | 播放 | 864×480，345 帧/10 s |
| 镜头 B | 1 | 全天 | 播放 | 640×360，338 帧 |
| 镜头 C | 1 | 全天 | 播放 | 640×360，338 帧 |
| 镜头 D | 0 | 无 | 播放 | 864×480，264 帧，只看不录 |
| 镜头 E | 0 | 无 | 等待资源 | 同页第 5 路，排队 |
| 镜头 F | 0 | 无 | 不可用 | 小米云通道无中继，`camera_offline` 告警 55 在开 |

### 11.3 镜像 / 回滚 / 清理

| 对象 | 值 |
|---|---|
| 生产运行镜像 | `kanjia:v0.36.22`，`.Image` `sha256:1098a917…` |
| 回滚镜像 | `kanjia:v0.36.21`，`sha256:ef4a8e9d2efd…`，`-version` 可运行 |
| 镜像内二进制 | `1ba451723874d546423ccf06886754818c9434faf627a121f323492387736f94` |
| 恢复点 | `kanjia-20261213-003442.db`、`-012417.db`、`-152927.db`（三份均 `integrity ok`，均为 `pre-upgrade` 用途） |
| 本机删除量 | 1,078,244,002 B |
| 生产删除量 | 镜像 4 层 + `/tmp` 两个文件（逻辑，`df` 未变） |

### 11.4 GitHub 身份

| 项 | 值 |
|---|---|
| Tag 对象 | `eda988f27fb9e14bc3fbabb2d803897e53c8bdde` |
| Commit | `d971b18046fd1eb095ab7113ad8d2e6acc417564` |
| Release | id 480183822，2026-12-13T07:26:44Z |
| 资产 | `kanjiad-linux-amd64` 20,950,416 B `sha256:d5bb6201…`；`.sha256` 86 B `sha256:72d8e6b7…` |
| 推送 | `2bcd3ce..d971b18 main` + tag |

## 十二、资源

- 本轮实验：1 套实验室（4 个容器）、2 路合成源、6 个逻辑镜头；媒体实验均 ≤30 分钟；测试录像 ≤1 GB；临时占用峰值约 1.8 GB（`runs/` 1,801,435,348 B），清理后 723,191,346 B。
- 未做压力测试，未在生产做故障注入。
