# AUDIT-ROUND-16 — 统一问题登记册（Round 16）

- 观察环境：生产 `v0.36.15` → `v0.36.16` → `v0.36.17`；实验室 `kanjia:r16` / `kanjia:v0.36.15`（合成源）
- 生产观察窗口：2026-12-11 20:41:57Z 起（v0.36.15 启动）至 2026-12-11 16:00Z（v0.36.17 部署后 30 分钟）；本地时间为 Asia/Shanghai
- 证据等级：生产确认 / 复现确认 / 源码推断 / 可疑现象 / 未验证
- 状态词表：OPEN / PARTIAL / CODE_FIXED / LAB_VERIFIED / RELEASED / DEPLOYED / PROD_VERIFIED / DISPROVED / BLOCKED / NOT_RUN / NOT_APPLICABLE / OBSERVING
- **状态含义**：`RELEASED` 只表示代码进了版本；`DEPLOYED` 表示生产已切换；`PROD_VERIFIED` 表示在生产上测到了预期行为。三者不互相代替。

## 零、ID 映射修复（先做，不改历史报告）

Round 15 的登记册把 `KJ-R14-001` 用在“录像时间轴声明偏长”、`KJ-R14-002` 用在“RTSP 音频丢包”，与本项目 Round 14 的原始定义不一致。按本轮要求：**不静默重编号、不改历史报告，只在本册声明映射与别名。**

| 原始 ID | Round 14 定义 | Round 15 误用 | 本册处理 |
|---|---|---|---|
| KJ-R14-001 | 回放页窄屏横向溢出（UI，FIXED） | 当成“时间轴声明偏长” | 恢复原定义；时间轴问题归 KJ-R14-002 |
| KJ-R14-002 | RTSP 录像时间轴声明偏长（duration inflation） | 当成“音频丢包” | **保持 KJ-R14-002 = 时间轴声明偏长** |
| KJ-R14-003 | 跨段导出的音轨取决于当天第一段 | 与 `KJ-UI-R14-003`（胶囊遮挡）混用 | 保持 KJ-R14-003 = 导出音轨；胶囊为 `KJ-UI-R14-003` |
| 音频丢包 / 音轨重定基 | 无（Round 14 未登记） | 误挂在 KJ-R14-002 | **新开 KJ-R16-001**，别名“R15 表里的 KJ-R14-002（音频）” |

`KJ-R15-003`（合成推流器每分钟缺约 7.6 秒音频）由本轮 `KJ-R16-002` 进一步定位为“夹具与 RTSP 一跳的接入偏移”，`KJ-R15-003` 保留原 ID、状态改为 `PARTIAL`（现象仍在，归因更精确）。

## 一、本轮登记

| ID | 标题 | 严重度 | 环境 | 证据等级 | 状态 |
|---|---|---|---|---|---|
| KJ-R16-001 | 每段录像的音轨从 0 重定基，产生 1.3–2.5 秒逐段不同的音画偏移 | P1 | LAB（RTSP） | 复现确认 | CODE_FIXED / RELEASED / DEPLOYED |
| KJ-R16-002 | 同步夹具经 RTSP 一跳后带 41–578 ms 接入偏移，不能作为同步基准 | P1（方法） | LAB | 复现确认 | OPEN |
| KJ-R16-003 | `/api/preview` 用 425 表达“还没画面”，语义错误 | P2 | 源码 + LAB | 复现确认 | RELEASED / DEPLOYED / PROD_VERIFIED |
| KJ-R16-004 | 存在但没解码器的镜头返回 404，与“镜头不存在”混同 | P2 | 生产 + LAB | 生产确认 | RELEASED / DEPLOYED / PROD_VERIFIED |
| KJ-R16-005 | `preview_not_ready` 的 503 被请求日志记成 ERROR | P2 | 生产 | 生产确认 | RELEASED / DEPLOYED / PROD_VERIFIED |
| KJ-R16-006 | `kjcover` 把“快照之后的未知”算成停录 | P1（统计） | 生产（DB 副本） | 生产确认 | CODE_FIXED / RELEASED |
| KJ-R16-007 | 设备/镜头数 3 相机 5 镜头 → 5 相机 6 镜头 | — | 生产 | 生产确认 | DISPROVED（非缺陷） |
| KJ-R16-008 | 独立二进制与镜像内二进制哈希不同、镜像 ID 跨守护进程不同 | — | 本地 + 生产 | 复现确认 | DISPROVED（机制已解释） |
| KJ-R16-009 | 截图索引缺 DPR / 采集时间 / 问题 ID | P2（交付） | 本地 | 复现确认 | CODE_FIXED / RELEASED |
| KJ-R16-010 | 生产截图里出现“后台 N 路播放中”胶囊，与“当时无活动会话”矛盾 | P2（证据） | 生产 | 生产确认 | DISPROVED（采集自身会话） |
| KJ-R16-011 | 相机管理仍是巨卡、回放与同步入口分裂 | P2（UI） | 生产 | 生产确认 | DEFERRED（本轮未做） |
| KJ-R16-012 | 跨段导出的音轨取决于第一段（继承 KJ-R14-003） | P3 | 源码 | 源码推断 | OPEN |
| KJ-R16-013 | 共享转码默认关闭、门禁未验证（继承） | P2 | 源码 | 源码推断 | OPEN（默认关） |
| KJ-R16-014 | 主辅码流原型未实现（继承路线图） | P3 | — | 未验证 | DEFERRED |
| KJ-R16-015 | `LastSegmentEnd` 语义无证据、不动 | P3 | 源码 | 源码推断 | OPEN（不处理） |
| KJ-R16-016 | 后台标签页被 15 秒停流界限收掉（继承 KJ-R15-001） | P2 | 生产 | 可疑现象 | OBSERVING |
| KJ-R16-017 | 实时徽标在画面未前进时显示「直播」 | P1（状态） | 生产 | 生产确认 | RELEASED / DEPLOYED / PROD_VERIFIED |
| KJ-R16-018 | 浏览器前后台/慢消费/生产端故障的恢复 E2E | P1（方法） | — | 未验证 | NOT_RUN |

## 二、逐条说明

### KJ-R16-001 — 音轨逐段重定基（P1，CODE_FIXED / RELEASED / DEPLOYED）

- 现象：同一镜头相邻两段的音画偏移不同（+2 463 ms、−1 417 ms、−1 295 ms），段内漂移≈0。
- 定位：`internal/recorder/recorder.go` `addAudio` 每段把 `aDTS` 从 0 开始，而视频也从 0 开始；队列里跨过段边界的那部分声音被贴到 0 点，于是偏移量等于“边界时队列里剩了多少”。
- 修复：段内记录 `vStartPTS`（`open()` 里第一帧的 PTS）；首包判定两条轨是否共用时钟（`|f.PTS-vStartPTS| < 5 s`，`clockWindowUS`）；共用时钟则 `aDTS = (f.PTS-vStartPTS)*rate/1e6`，独立时钟则从 0 起算；之后只按包时长前进（`aDTS = dts + dur`），避免重复源时间戳坍缩成静音。
- 两次失败尝试已记录：按包重定位导致同时间戳包坍缩（3004 包，前三包均为 `0.553438`，解码静音，峰值 0.0001）；按 `vStartPTS` 丢弃导致一条镜头整段静音（音视频 PTS 起点不同）。
- 验证：`internal/recorder/audio_timeline_test.go` 三个用例；LAB 重测咔哒回到两路镜头；剩余 −1 475 / −1 767 ms 归因到源侧（见 KJ-R16-002），不归本项。
- 生产：米家路线不带这条路径（`Options.AudioFor` 仅 RTSP 走 `rtspsource`），因此生产是 **DEPLOYED 但 N/A 可验证**；RTSP 侧为 LAB_VERIFIED。

### KJ-R16-002 — 同步夹具的 RTSP 接入偏移（P1，OPEN）

- 夹具离线自检通过：`sync-src.mkv` 偏移 1 ms、漂移 0；`sync-src10-nobf.mkv` 1 ms。
- 经 RTSP 一跳后，同一文件不同连接的轨道起点偏移为 41 ms、−21 ms、525 ms、578 ms；两路实时输入恒为 −546 ms；`-c copy` 拉流为 +614 ms / −313 ms。**方法依赖连接，不能当基准。**
- 结论：≤200 ms 判据 **NOT_RUN**；需要“单一硬件时钟”的源（真实摄像头，或推流器内部只用一个时钟并消除接入偏移）。
- 影响面：不改变 KJ-R14-002 的结论（时间轴声明已由原子级证据确认），只影响“音画同步”这一条判据。

### KJ-R16-003 / 004 / 005 — 预览接口语义（P2，全部 PROD_VERIFIED）

- 425 Too Early 属 RFC 8470 的 TLS early data 语义，不能表达“稍后再试”；改为 200 JPEG / 503 + `Retry-After: 1` + `preview_not_ready` / 404 仅表示镜头不存在。
- “镜头存在但没有解码器”（生产三路 `record=0` 镜头）此前落到 404，现由 `CameraSourceOfLens` 区分，返回 503。
- 503 最初被请求日志记成 ERROR：v0.36.16 部署后立刻出现 4 条 ERROR（三路空闲镜头 + 一次重试）。v0.36.17 把 `/api/preview` 的 503 降为 INFO，其他 503 与预览路径的 500 仍是 ERROR。
- 生产验证：v0.36.17 部署后 30 分钟窗口 **ERROR=0**、`preview_any=0`（本轮未触发预览）、WARN=3（启动期 concealment）。

### KJ-R16-006 — 覆盖统计越过快照（P1，CODE_FIXED / RELEASED）

- `internal/store/cameras.go:397` 的 `InsertSegment` 只在片段关闭时写行，因此活系统天然有“最多一个片段”的尾部空洞；旧工具把它算成停录，Round 15 的 125–126 秒空洞即此。
- 现在 `Analyze` 只判定到 `SnapshotMS`，其后记未知；尾部空洞在 `1.2×maxDur + minGap` 内记 `index_lag`，部署重启前后（±90 s）记 `deploy_restart`，开着的片段单独标暂定。
- 24 小时窗口（快照 13:48:29Z）：三路镜头 85 752 s 索引 / 85 889 s 判定 = **99.8 %**，291 个空洞共 137 s，最长 84 s，全部落在 `deploy_restart` 或 `index_lag`；**没有 >2 s 的未解释空洞**。
- v0.36.15 之后（3 994 s）：97.9 % 原始，缺口 = 2 s 部署重启 + 81–84 s 索引滞后 → 真实未解释≈0。两种口径都写进报告，不合并成一个数字。

### KJ-R16-007 — 设备数变化（DISPROVED）

- 5 台相机 / 6 路镜头，5 个互不相同的 `did`，无重复；`4f83d53103567a43` 与 `14e50f073c83a0d2` 为 `source=miss`（2026-11-30 09:55 建立），`452e50038cb68949` 为 `source=auto`（2026-12-08 20:26），`27cb7f857b8750e1` 与 `57374912c5a9a080` 为 `source=auto`、**2026-12-11 19:19 自动发现**（本轮开始前两小时）。
- 三路 `record=0, detect=0` 即“发现了但没启用录像”，不是幽灵设备；配置未被修改，本轮也没有开启录像。

### KJ-R16-008 — 身份哈希差异（DISPROVED，机制已解释）

- 独立二进制带 `build vcs=git`、`vcs.revision`、`vcs.time`；镜像内二进制由 `docker/Dockerfile:27` 在无 `.git` 的构建上下文里 `go build -trimpath` 生成，**没有 VCS 戳**。同源码、同 flag、同工具链、同 CGO，差的就是这段元数据。
- 镜像 ID 由本地配置对象算哈希，跨守护进程不同（`RepoDigests=[]`）。身份证明用三件套：`-version` 字符串 + 镜像内 `/opt/kanjia/kanjiad` sha256 + 传输两端 tarball sha256。

### KJ-R16-009 — 截图索引元数据（CODE_FIXED / RELEASED）

- 每行现在带 `dpr`（图像宽/视口宽）、`captured_at`（文件 mtime）、`issue_ids`（路径规则表）、`sha256`、`type`（original / derived-composite / derived-contact-sheet）。
- 交付包 `KANJIA-UI-ROUND-16-v0.36.17.zip`：124 成员、121 PNG 解码通过、索引 121 行 = 78 原始 + 39 前后对照 + 4 拼图。

### KJ-R16-010 — 胶囊与“无活动会话”（DISPROVED）

- 胶囊自 v0.36.15 起是页头内的行内元素（`#pillHost`），不再是 `position: fixed` 的覆盖层，结构上不可能压住内容。
- 截图里出现“后台 N 路播放中”是因为**采集脚本自己打开了实时页**（同一合法会话、逐页采集），不是用户会话。Round 15 报告写的“无活动会话”指的是用户侧；本轮改为显式说明采集自身会产生会话，并据此解释胶囊。

### KJ-R16-017 — 实时徽标撒谎（P1，RELEASED / DEPLOYED / PROD_VERIFIED）

- 证据：v0.36.17 的 AFTER 截图 `production/after/mobile/live-grid.png`，`yard 镜头2` 绿色「直播」+ 页脚 `0×0 · 0.1 MB 已接收`；同一张图里 `yard 镜头1` 是「已收到数据，等待解码」、另两格「连接中」，说明判定逻辑本身存在但会被旧尺寸骗过。
- 根因：徽标只读 `video.videoWidth > 0 && readyState >= 3`。切换镜头或切换质量后，元素上仍留着上一段解出的尺寸，于是"曾经解出过一帧"被当成"正在播放"。
- 修复（`internal/web/dist/assets/js/views/live.js`，`6b7d33f`）：`frameMark()` 记录 `getVideoPlaybackQuality().totalVideoFrames` 与 `currentTime`，每拍比较——只有新帧或 `currentTime` 前进 >50 ms 才给「直播」，否则「缓冲中」；`重连中` 优先级不变；统计行尺寸改读同一元素，两行不会再互相矛盾。
- 验证：`check_js_syntax.py` 20 文件 0 问题；v0.36.18 部署后复测 `runs/r16/ui-verify-live/mobile/live-grid.png`——四格全部「直播」，分别 864×480 · 3.0 MB、640×360 · 2.7 MB、640×360 · 3.3 MB、864×480 · 0.5 MB，没有一格在 0×0 上显示直播。
- 残余：浏览器前后台切换、慢消费、生产端故障的恢复路径仍未做 E2E（`KJ-R16-018`，NOT_RUN）。

### KJ-R16-011 / 014 — 本轮未做的 UI 与原型（DEFERRED）
- 相机管理减法（紧凑列表 + 按需详情）、回放/同步入口合并、事件详情抽屉、可访问性 axe 扫描、主辅码流原型：**均未做**。
- 原因：本轮把预算压在媒体正确性上（音轨重定基、时间轴、覆盖统计、预览语义），且同步判据未能验收（KJ-R16-002）。按“媒体正确性未证明前不扩范围”的要求推迟，不写成完成。

## 三、继承状态表

| ID | 标题 | 上轮状态 | 本轮状态 | 说明 |
|---|---|---|---|---|
| KJ-R14-001 | 回放页窄屏横向溢出 | FIXED | FIXED | 本轮 BEFORE/AFTER 39 张全部 `overflow_px=0` |
| KJ-R14-002 | RTSP 时间轴声明偏长 | FIXED / RELEASED / DEPLOYED | FIXED / RELEASED / DEPLOYED | 本轮未改；原子级证据见 ROUND-15 报告 |
| KJ-R14-003 | 跨段导出音轨跟随首段 | OPEN | OPEN | 本轮未做混音验证 |
| KJ-R13-001 | `/api/preview` 对“没画面”返回 404 | OPEN | **FIXED / DEPLOYED / PROD_VERIFIED** | 503 + `preview_not_ready`，生产 ERROR=0 |
| KJ-R13-002 | 镜像 ID 跨守护进程不同 | DISPROVED | DISPROVED | 见 KJ-R16-008 |
| KJ-R12-002 | RTSP 声音进不了录像 | FIXED | FIXED | 未回退 |
| KJ-R12-003 | 无音源仍声明空音轨 | FIXED | FIXED | 未回退 |
| KJ-R09-002 | 已删相机的孤儿告警 | FIXED（历史 1 行未动） | **FIXED（启动清扫 + `subject_deleted`）** | 生产 `alerts=0`、`subject_deleted=0`（已无待清扫项） |
| KJ-R15-001 | 后台标签页被 15 秒界限收掉 | OBSERVING | OBSERVING（撤回因果表述） | 只有“服务端超时关闭”可证 |
| KJ-R15-002 | GitHub Actions 账号级不可用 | BLOCKED | BLOCKED | 本轮只做一次验证，见 ROUND-16 报告 §12 |
| KJ-R15-003 | 合成推流器音频缺 7.6 秒/分钟 | NOT_RUN | PARTIAL | 归因细化到 KJ-R16-002 |
| KJ-R07-001 | 观看者无服务端上界 | FIXED | FIXED | 15 秒界限仍在，未移除 |
| KJ-R07-009 | 停录告警 | FIXED | FIXED | 生产 `record_gap=0` |

## 四、本轮修正的历史结论（C 系列）

- **C1**：Round 15 的“86 WARN 里 22 stalled / 44 starved 证明后台标签页”不成立——只能证明服务端 15 秒界限触发。本轮回溯到同一容器同一窗口（18:11:30–18:21:30）得 **17 WARN = 3 concealment + 2 preview 404 + 12 `Could not find ref`**，Round 14 的“3+9+2”把后来截图会话造成的 ffmpeg 行算进了旧窗口。
- **C2**：Round 15 的“无活动会话”表述不准确：采集脚本自身会打开实时页并产生会话（见 KJ-R16-010）。
- **C3**：Round 15 的 24 小时 99.8 % 含快照尾部空洞；本轮把它拆成 `index_lag` 与真实空洞，两者分开报告。
- **C4**：Round 15 的“21 WARN 里 1 条未归因”已归因：是 `msg="live: …"` 组里 `msg` 为空的一条 ffmpeg stderr 尾巴；本轮开工前窗口 42 条 WARN 全部归入 26 live + 11 http + 5 decode。
- **C5**：Round 15 声称 `runs/` “890.76 MiB，比上一轮下降”，实际比 Round 14 的 790,508,772 B **增加** 143,517,519 B；本轮重新测量并给出真实差额（见 CLEANUP-ROUND-16）。

## 五、NOT_RUN / BLOCKED 清单（不得当作通过）

| 项目 | 状态 | 原因 |
|---|---|---|
| RTSP 音画同步 ≤200 ms | NOT_RUN | 夹具经 RTSP 一跳带 41–578 ms 接入偏移（KJ-R16-002） |
| 浏览器前后台切换恢复 E2E | NOT_RUN | 本轮未做 |
| 导出浏览器侧取消 / 混合音轨 | NOT_RUN | 本轮未做 |
| 共享转码门禁 | NOT_RUN | 默认关闭，未做配对测量 |
| 主辅码流原型 | NOT_RUN | 未实现 |
| axe 可访问性扫描 | NOT_RUN | 本轮未做 |
| GitHub Actions 真实运行 | BLOCKED | 账号级禁用，`HTTP 422` |
| 米家路线音画同步 | NOT_APPLICABLE | 生产无 RTSP 源；米家段不做同步判据 |
