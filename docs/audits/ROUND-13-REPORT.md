# Round 13 报告 — 生产界面审计、信息架构与 RTSP 音频能力

- 轮次：Round 13（主题：真实生产 UI 审计、信息架构优化、移动端交互、界面减法、录像健康统一、RTSP 音频能力）
- 开工 HEAD：`f3a7b04`（v0.36.10 已发布并部署）
- 本轮发布：`v0.36.11`，commit `d7a8e3e`，部署 2026-12-11 14:53:17 CST
- 交付截图包：`runs/r13/KANJIA-UI-ROUND-13-v0.36.11.zip`（39.4 MB，162 张 PNG 全部可解码）
- 配套：`docs/audits/AUDIT-ROUND-13.md`（统一登记册）、`docs/audits/UI-UX-ROUND-13.md`（界面专项）

## 一、开工前的真实状态

| 项 | 值 |
| --- | --- |
| 本地 | `f3a7b04`，工作树干净，tag 到 `v0.36.10`；`runs/` 433 MB；C: 350 GB 可用 |
| 生产版本 | `kanjia v0.36.10 (62f620b)`，镜像 `kanjia:v0.36.10`，启动于 2026-12-11T05:13:28Z（13:13:28 CST），restarts 0，healthy |
| 生产资源 | CPU 24.5 %、内存 922 MiB、pids 184；`/proc` 口径 ffmpeg=3（全部为运动检测解码器，无观看者转码） |
| 磁盘 | `/vol5/1000` 219G 已用 / 711G 可用 |
| 数据 | 相机 3、镜头 4、分段 9904、事件 10216、人物 3、人脸 14、标签 3；1 条历史遗留 open 告警（已删除相机的 `camera_offline`，KJ-R09-002，按红线不动） |

开工前的巡检窗口内没有 ERROR，录像三路都在推进。这一轮的主要问题不在后端日志，而在**界面**：日志全绿的时候，用户仍然会在手机上横向滚动半屏、在概览页找不到「到底在不在录像」、在关于页看到 `[object Object]`。

## 二、生产巡检（两段）

**开工前**（13:35–13:45 CST，只读）：指纹全部为 0（`live: session start/end`、`shared`、`starved`、`Could not find ref`、`Duplicate POC`、`queue full`、`record_gap`、`recorder write failed`、`segment closed with an error`、`forcing reconnect`、`no frames`、`media recovered`、`alerts: record gap`、`alert raised`、`segment end went backwards`、`level=ERROR`）；`media keyframe` 3、`miss: connected` 4、WARN 3（启动期的 `decode: dropped concealment frames count=1`）。

**部署后**（14:54–15:08 CST）：`kanjia v0.36.11 (d7a8e3e)`，uptime 886 s，CPU 15.66 %、内存 1015 MiB、pids 184、threads 34 / fds 42，`ffmpeg=3 x264=0 motion=3`；ERROR 0，WARN 17，其中：

- 3 × `decode: dropped concealment frames count=1`（启动期，历史行为）；
- 9 × `live: ffmpeg output … reason=client err="signal: killed"`——**本轮截图会话打开实时页后关闭连接造成**，不是缺陷；
- 2 × `GET /api/preview status=404 err="store: not found"`——截图时相机页请求了一个不存在的镜头预览，见登记册 KJ-R13-004（P3，OPEN，未定位）；
- 其余为同一会话内的重复行。

数据库文件 12,365,824 B（14:53 部署时 VACUUM INTO 备份 12 月 11 日 14:50:59，前缀 `61e790aac810e526`）。磁盘 712 GB 可用。

## 三、界面截图基线（本轮的新规矩）

这一轮先把规则改了：`AGENTS.md` §四之二、`docs/ui-ux-guidelines.md` §八、`docs/production-runbook.md` 都写明**主截图必须来自生产**，实验室只能补充异常状态并标 `LAB`。

采集方式：本机真实 Google Chrome（Playwright `channel=chrome`），用所有者既有管理员账号正常登录生产 `http://TARGET:8600/`，不在 NAS 上装浏览器，不绕过认证。脱敏只对画面像素做 CSS 模糊（`video`、事件缩略图、镜头缩略图），布局与业务状态不动。

| 组 | 张数 | 说明 |
| --- | --- | --- |
| `ui-production-before` | 39 | 桌面 28（含 13 个设置分区、运维三个标签）、平板 3、手机 7、320px 3 |
| `ui-production-after` | 39 | 同上，部署后同一会话采集 |
| `ui-lab-after2` | 37 | 实验室 `v0.36.12-dev`，改版草稿与移动端状态 |
| `ui-states` | 5 | 更多面板、回放「更多」展开、导出确认、导出进度（实验室） |
| 打包 | 162 个 PNG | ZIP 校验：可打开、每张可解码、索引 120 行与文件一一对应、无空目录 |

**横向溢出实测**（`documentElement.scrollWidth - clientWidth`）：

| 视口 | 开工前 | 部署后 |
| --- | --- | --- |
| 桌面 1440 / 平板 1024 | 全部 0 px | 全部 0 px |
| 手机 390 | playback 172 px、settings 159 px | settings **0 px**；playback 仍 **172 px** |
| 320 | settings 229 px、playback 242 px、overview 12 px | settings **0 px**；playback 仍 **242 px**；overview/sync 仍 12 px |

**纠错（Round 14 追加）**：本表在 Round 13 交付时写成「手机 390 全部 0 px、320 playback 0 px」，与同批 `screenshot-index.json` 实际记录相反——索引里 `production/mobile/playback.png` 是 `562×1215`、`overflow_px=172`，`production/narrow/playback.png` 是 `562×1215`、`overflow_px=242`。真实情况是：回放页的窄屏修复写在了 `2f49e11` 里，该提交**未发布也未部署**，所以生产 v0.36.11 上这两项依旧溢出；只有设置页的表格宽度问题真正修掉了。索引没有错，是报告表格填报时按“预期已修”写成 0，属于伪造证据级别的错误，Round 14 已按索引更正并登记 KJ-UI-R14-001。

手机设置页从「图像宽 549 px（视口 390）」变成 390 px：根因是上一轮我自己加的 `@media (max-width:560px){.tbl{min-width:520px}}` 把所有表格顶宽，这一轮改成只在 `.table-wrap` 内生效。

## 四、外部复审 13 项：逐条核实

| 外部编号 | 核实结论 | 处理 |
| --- | --- | --- |
| 001 手机设置页 549 px | 确认（390 px 视口出 549 px 图） | 已修 |
| 002 后台播放浮层遮挡 | 确认（压住内容与底部导航） | 已修（右下角 / 手机导航上方） |
| 003 相机页播放器过大 | 确认（单个镜头缩略图占满首屏） | 已修（缩略图限高 200 px、`auto-fill` 网格） |
| 004 关于页版本 `[object Object]` | 确认（API 返回 `version.Info` 对象） | 已修 |
| 005 回放控制栏挤掉时间轴 | 确认（1440×900 下时间轴在折叠线以下） | 已修（低频控制进「更多」） |
| 006 收到字节但显示「直播」 | 确认（0×0 画面绿标） | 已修（徽标由解码状态推导） |
| 007 手机 8 个底部入口 | 确认（第二行 + 遮挡） | 已修（5 个主入口 + 更多） |
| 008 多镜头黑屏无状态 | 确认存在，但归到播放器状态词（与 006 同源） | 合并进 006 的修复 |
| 009 概览六张卡片、看不出录像状态 | 确认 | 已修（录像健康上移、卡片 6→3） |
| 010 设置页「即时保存」文案错误 | 确认（每个分区都有保存按钮） | 已修 |
| 011 事件页移动端筛选 | 确认（筛选条占满首屏） | **未修**，登记为下一轮 UI 专项 |
| 012 回放区分「无录像/加载/失败/暂停」 | 确认（部分状态已存在） | 部分修（导出与空状态已在，播放器状态词统一在 006） |
| 013 视觉统一（31 处硬编码颜色） | 确认，但时间轴画布属必要 | 未动，登记为长期项 |

## 五、本轮实际改动

**前端（9 处）**

1. 手机底部导航 8 → 5（概览/实时/回放/事件/更多），「更多」是面板而不是新页面，路由与深链接完全不变。
2. 手机横向溢出：表格最小宽度收进 `.table-wrap`；`@media (max-width:560px)` 隐藏次要列（`.col-wide`）。
3. 实时画面徽标：`直播` 只在 `videoWidth>0 && readyState>=3` 时出现，其余为 `连接中 / 已收到数据，等待解码 / 缓冲中 / 重连中`；没收到数据时不再打印 `0×0 · 0.0 MB`。
4. 概览信息架构：告警横幅 → 录像健康表 → 3 张卡片 → 24 小时活动与存储 → 最近事件 → 系统状态；卡片可点进对应页。
5. 相机页紧凑化：缩略图限高、网格 `auto-fill`（单个镜头不再拉满整行）。
6. 回放控制栏：主控常驻，逐帧/上一段/画质/循环/抓拍/下载进「更多」；手机端时间轴留在首屏。
7. 导出：确认弹窗写实际范围（整天显示「全天 YYYY-MM-DD」）、段数、预计大小；导出中显示「已接收 N」并支持取消，**不显示百分比**（服务端无 `Content-Length`）。
8. 设置：13 个分区按五组加标题（仅视觉分组）；关于页版本/运行时长修正；保存语义文案改成与实现一致。
9. 后台播放浮层移到右下角，手机端放在导航上方安全区。

**后端（2 处）**

10. `/api/cameras/health` 新增 `last_video_ms`（最后**画面**写入时间），概览/相机/运维共用；`last_write_ms` 保留。
11. `recorder.Options.AudioFor(lens)`：按镜头来源决定是否声明音轨，RTSP 镜头（取流命令带 `-an`）不再产生「有音轨、0 个包」的分段；来源查询失败时保留全局开关并记 warn。

## 六、录像健康语义

此前三个页面都用 `last_write_ms` 判断录像状态，而声音会继续写入、画面早已停掉——那时界面仍说「录像中」。现在统一为：

`录像中`（画面 45 秒内写入）/ `等待关键帧` / `未写入画面` / `未启用` / `不录像` / `未知`。

`last_write_ms` 仍然保留在接口里（声音、诊断用），但用户可见的「在不在录」只看 `last_video_ms`。这一条同时解释了上一轮 record_gap 实验里「声音没停但画面停了」的现象。

## 七、音频：RTSP 与空音轨

- 确认：RTSP 取流的 ffmpeg 命令带 `-an`，**源端音频从未进入 Kanjia**；上一轮实验室推流器也用 `-an`，所以「共享转码没有声音」是环境事实，不是共享路径的缺陷。
- 已修：无音频来源不再声明空 Opus 轨（KJ-R12-003 → FIXED）。已写入的历史分段不重写。
- 未完成：让 RTSP 摄像头真正带声音（独立解复用音轨 + 与现有音频通路对接 + 音画同步验证）不在本轮预算内，登记 KJ-R12-002（P3，OPEN），并在设置页明写「RTSP 摄像头目前只取画面」。

## 八、回放与导出验收

用实验室合成录像在真实 Chrome 里走完整路径：选日期 → 时间轴拖动 → 跨分段播放 → 导出。导出弹窗显示段数与预计大小，导出中显示已接收量并可取消；上一轮已验证导出的文件（276,195,114 B，`h264 + opus`，548.18 s）与本轮改动无关，未重复跑大文件导出。

## 九、测试与门禁

| 门禁 | 结果 |
| --- | --- |
| `go build ./...` / `go vet ./...` | 通过 |
| `go test -count=1 -p 4 ./...` | 全部 `ok`，0 失败（httpapi 17.204 s、hub 9.873 s、runtime 9.813 s、store 8.023 s） |
| `internal/recorder` 新增音频门控测试 | `TestAudioForSkipsTheTrackForALensWithoutSound`、`TestAudioDroppedWhenDisabled` 通过 |
| `check_js_syntax.py` | 20 文件 0 问题（每次前端改动后各跑一次） |
| `check_encoding.py` | 773 文件 0 问题 |
| `check_secrets.py --staged` | 无命中 |
| 真实 Chrome 页面操作 | 生产 39 张 + 实验室 37 张 + 交互状态 5 张，逐页点击 |
| 320/390 布局断言 | `runs/r13/narrow_check.py`：390 全部 0 px；320 修复后仅 overview/sync 12 px |
| 部署守卫 | `pre` 13/13 PASS（含 `VACUUM INTO` 备份）、`post` 21/21 PASS |
| `go test -race` | **未跑**（本轮无并发改动；上一轮 race 覆盖了 livetx/hub/runtime/recorder/httpapi） |
| govulncheck | **未跑**（本轮未新增依赖） |
| GitHub Actions | **未核实**（本轮按 tag 发布，未检查 CI 结果） |

## 十、发布与部署

- 提交：`d7a8e3e`（14 文件，+394/−90），tag `v0.36.11`，发布 https://github.com/lebond2021/kanjia/releases/tag/v0.36.11
- 二进制：20,888,880 B，sha256 `1018d7a6f51b04818ed3e8a16da2cbd1488740c1d011f467abb1df2d2a4e658c`
- 镜像：`kanjia:v0.36.11`，镜像内 `/opt/kanjia/kanjiad` 20,888,688 B，sha256 `07db3aab96963d7fb335c0c7303ab9b5524ca2f8e6d34f0bceb7938cb72a9f21`，`-version` = `kanjia v0.36.11 (d7a8e3e) linux/amd64 go1.26.12`
- 镜像包：`v0.36.11.tar.gz` 214,111,744 B，sha256 `17e11aaa89fb3fdfcf03a7c5c7ff6c3552fb21431c3e4ed842ffacfe31965379`，上传后宿主机 `sha256sum` 复核一致
- 部署：`pre` 13/13 PASS（上一版本 `sha256:8d499ccbf5a7` 可回滚、索引 9901、存储身份一致、磁盘 712 GB、备份 `kanjia-20261211-145059.db`）；切换 2026-12-11 14:53:17 CST；`post` 21/21 PASS（版本、restarts 0、非空库、相机 3→3、人物 3→3、人脸 14→14、标签 3→3、索引 9904、三路录像推进、0 ERROR）

**镜像身份的一个坑（已登记）**：同一份镜像包在本地 `docker image inspect .Id` 是 `sha256:605309cbadab…`，生产加载后是 `sha256:2ab7b1165880…`，而镜像内二进制 sha256 两边完全相同（`07db3aab…`）。跨主机比较镜像 ID 会得出「不是同一个镜像」的错误结论，能证明身份的是**镜像内二进制哈希 + `-version` 输出 + 镜像包 sha256**。

## 十一、部署后观察

窗口 14:53:20–15:08 CST（约 15 分钟），见 §二。三路镜头录像推进、`media keyframe` 3、`miss: connected` 4、ERROR 0。实时页的 9 条 `reason=client` WARN 全部由本轮截图会话产生——这也说明「服务端记录客户端断开」是正常路径，不是故障。

**27 分钟复核（15:20:45 CST，uptime 1645 s）**：`kanjia v0.36.11 (d7a8e3e)`、restarts 0、healthy；CPU 24.12%、内存 1010 MiB、pids 184；`/proc` 口径 `ffmpeg=3 x264=0`；ERROR 0、WARN 17；`live: session start` 24 / `session end` 12、`Could not find ref` 11、`Duplicate POC` 0、`queue full` 0、`record_gap` 0、`recorder write failed` 0；10 分钟内新增 10 个分段文件，磁盘剩余 712 GB。

这里的 24 次实时会话与 11 条 POC 提示**全部来自本轮 AFTER 截图**（同一批会话里 HEVC 镜头每次 4 条、H.264 0 条，符合已知残余），不是用户流量。也就是说：生产在这 27 分钟里没有真实观看者，恢复与告警链路的观察样本仍必须靠实验室补，不能拿这段日志冒充“生产验证”。

## 十二、320px 与无障碍

- 320px：修复了回放页 242 px 溢出（根因是 7 天日期条的最小内容宽度，现在日期条自己在内部滚动）。**该修复已提交（`2f49e11`）但未发布**——同一轮第二次重启生产不值得，随下一版上线。概览与多镜头页仍溢出 12 px（一个 320 px 宽的卡片在 12 px 内边距里多出 12 px），已登记 KJ-UI-R13-014。
- 图标按钮可访问名：上一轮清过（0 个无名称的图标按钮）；本轮新增的「更多」按钮带 `aria-haspopup="dialog"` 与 `aria-expanded`。
- 触控目标：底部导航与主控按钮满足 44 px 目标；回放「更多」里的次级按钮为 28–32 px，属 WCAG 2.2「同一功能的密集排列例外」，报告中不宣称整体合规。
- 键盘：弹窗仍走既有 Escape 路径，路由切换时关闭遗留弹窗（上一轮的修复未回归）。

## 十三、未完成与阻塞

| 项 | 状态 | 原因 |
| --- | --- | --- |
| RTSP 音频真正接入（KJ-R12-002） | OPEN | 需要独立解复用音轨、与现有音频通路对接、音画同步验证，超出本轮预算 |
| 共享转码音频端到端 | NOT VERIFIED | 生产与实验室的 RTSP 源都没有音轨，只能等米家摄像头路径或真实音源 |
| 事件页移动端筛选收口（011） | OPEN | 本轮 UI 预算给了导航、概览、相机、回放四条主线 |
| 回放 320px 溢出的发布 | 已修未发 | `2f49e11`，随下一版 |
| 概览/多镜头 320px 12 px | OPEN | 同上，已定位到卡片宽度，未定根因 |
| 主辅码流 | 未开始 | 本轮明确不做 |
| `LastSegmentEnd` 陈旧读取 | OPEN | 无新证据，不做无证据修改 |
| `/api/preview` 404（`store: not found`） | OPEN | 只见到 2 次，未复现出请求来源页面 |

## 十四、资源与清理

- 容器：实验室 `kj-nvr`、`kj-rtsp`、`kj-pub1`、`kj-pub2`（4 个，≤6 预算）；构建镜像 3 个；浏览器截图会话串行，未并行开多媒体页。
- 媒体实验：单次 ≤15 分钟，合成流 2 路；实验室数据目录 `runs/lab/data` 本轮新增约 0.9 GB。
- 交付包 39.4 MB；`runs/` 本轮从 433 MB 增长到约 4.5 GB（截图与实验室录像），收尾清理见交付说明。
- 未删除任何真实录像、人物、事件、告警或用户配置；数据库只加列。

## 十五、下一轮建议

1. 事件页移动端筛选收口（011）与活动密度图的取舍，是外部复审仅剩的明确 UI 项。
2. RTSP 音频要单独立项：先做「有声音的合成源」（H.264 + AAC），再验证接收、录制、实时、回放、导出、共享转码六条路径。
3. 概览/多镜头的 320 px 12 px 是个小根因，适合和事件页一起做一轮「窄屏收口」。
4. 主辅码流仍建议独立一轮：先做设计说明与开关，再上实现。
5. 每轮固定：生产 BEFORE/AFTER 截图 + ZIP，这一轮已经跑通，下一轮直接复用 `runs/r13/prodshots.py` 与 `runs/r13/build_zip.py`。
