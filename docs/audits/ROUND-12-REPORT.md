# Round 12 报告：界面说真话，空的一天不再报错

- 上轮基准：v0.36.9（ba9c374）
- 本轮成果：v0.36.10（62f620b），已发布并部署生产
- 生产部署时间：2026-12-11 13:13:28 CST
- 时间窗：2026-12-11 10:20–13:20 CST

## 一、本轮结论

1. 首次建立 UI/UX 持续审计流程：规则进 `AGENTS.md` 第四之二节，规范进 `docs/ui-ux-guidelines.md`，功能清单进 `docs/ui-feature-map.md`，专项报告 `docs/audits/UI-UX-ROUND-12.md`。
2. 采集 40 张真实界面截图（桌面 1440×900、平板 1024×768、手机 390×844），全部来自实际运行的镜像，不用设计稿或静态假页面。
3. 从截图和实际操作里确认 17 个 UI 问题，修了 14 个；另外修了 2 个后端缺陷（`/api/thumbs/strip` 500、`/api/preview` 401）。
4. `record_gap` 第一次端到端验收通过：停录 57 秒触发、恢复 86 秒解除，同机另一镜头不受影响。
5. 观看者恢复在真实 Chrome 与无头消费者两条路径上都实测：服务端 16.13 秒结束响应，客户端重连后画面继续。
6. 共享转码在同一台机器上做了冷/热分离的配对测量：2 观看者降约 48 %，3 观看者降约 61 %，单观看者略高（+3.6 个百分点，在采样波动内）。默认仍然关闭。
7. 回放与导出按用户路径验收：真实 Chrome 选日期、点时间轴播放、导出 9 段 → 下载 276 MB → ffprobe 时长 548.2 秒，与导出计划一致。
8. 明确写出没做的：RTSP 主辅码流原型、共享音频端到端（实验室无音轨）、WCAG 自动化审计、生产界面截图。

## 二、生产巡检（部署前）

- 版本 v0.36.9（ba9c374），镜像 `sha256:f4847089853c…`，启动于 2026-12-11T01:51:46Z，重启 0，健康。
- `/api/health` uptime 1868 s；CPU 23.44 %，内存 1.014 GiB，pids 184，threads 34，fds 42。
- 进程按 `/proc/<pid>/cmdline` 的真实 argv[0] 统计：`ffmpeg=3 x264=0 motion=3`（当时没有观看者）。
- 日志窗口 09:51:46→10:13:34：所有 live/record 指纹为 0（`live: session start/end`、`starved`、`Could not find ref`、`Duplicate POC`、`queue full`、`record_gap`、`recorder write failed`、`segment closed with an error`、`forcing reconnect`、`no frames`、`media recovered`、`alerts: record gap`、`segment end went backwards`、`level=ERROR`），只有 3 条启动期 `decode: dropped concealment frames`。
- 磁盘 `/vol5/1000` 932G 已用 221G 可用 709G；DB 12,328,960 B；配置 `audio: true`、`segment_sec: 300`，没有 `shared_transcode` 键（默认关闭）。
- DB 快照（`VACUUM INTO`，11,886,592 B，sha256 `ee16c6a4…`）：quick_check ok；cameras 3 / lenses 4 / segments 9949 / events 10216 / persons 3 / faces 14 / labels 3；部署后 0 条告警；1 条历史未恢复 `camera_offline id=16`（对象为已删除摄像头 `806888cf6fd24e07`，KJ-R09-002）。
- 每镜头：`14e50f073c83a0d2#1` 3302 段/0 写错误/最后一段 151 s 前；`#2` 3282/0/160 s；`452e50038cb68949#1` 不录像；`4f83d53103567a43#1` 3365/0/154 s。
- 覆盖率（`cmd/kjcover`，最近 24 h）：96.5 % / 96.5 % / 99.6 %，写错误 0，最长空洞 2294 s / 2292 s / 228 s（均为历史版本窗口）。
- 一个 474–484 s 的"空洞"出现在 v0.36.9 专属窗口里，实际是 **DB 快照边界**（快照时间 10:24 CST，最新索引正好停在 02:22:06Z），不是停录。

## 三、开发成果

### 3.1 UI（本轮主体）

| 问题 | 现象 | 修复 |
|---|---|---|
| KJ-UI-R12-001 | 输错密码提示"登录已失效" | 只有带旧令牌的 401 才算会话过期 |
| KJ-UI-R12-003 | 概览状态值被截断 | 值独占一行 |
| KJ-UI-R12-004 | 卡片说可点却不可点 | 六个统计卡片加跳转 |
| KJ-UI-R12-005 | 整天导出显示 00:00:00–00:00:00 | 显示"全天 YYYY-MM-DD" |
| KJ-UI-R12-009 | 弹窗跨路由残留 | 路由切换清弹窗 |
| KJ-UI-R12-010 | 手机标签栏 7 列放 8 项 | 8 列 + 底部留白 |
| KJ-UI-R12-011 | 时间轴被舞台挤出屏 | 舞台按视口限高 |
| KJ-UI-R12-012 | 停录在概览看不见 | 概览横幅（红/黄） |
| KJ-UI-R12-013 | 手机镜头表挤成竖条 | 窄屏最小宽度 |
| KJ-UI-R12-014 | `/api/preview` 一直 401 | 缓存击穿参数改 `ts=` |
| KJ-UI-R12-015 | 新账号进系统处处 403 | 首次登录改密表单 |
| KJ-UI-R12-016 | 告警卡埋在第 5 位 | 提到首位并改写文案 |
| KJ-UI-R12-017 | 告警历史无入口 | 加"全部（含已恢复）" |
| KJ-UI-R12-019 | 事件页只能手动刷新 | 接入 SSE |
| KJ-UI-R12-020 | 媒体健康无入口 | 运维新增"媒体状态" |

未修：KJ-UI-R12-018（导出无进度/取消，P3）。

### 3.2 后端

- `/api/thumbs/strip`：没录像的一天返回空白 JPEG（`Frames: 0`）+ 2 分钟 empty 标记，不再 500（KJ-R12-001）。
- `/api/preview`：修复令牌参数冲突（KJ-UI-R12-014）。
- 测试专用停录注入：`internal/recorder/stall_testonly.go`（`//go:build teststall`），发布构建里 `stallHook == nil` 有测试守着；`docker/Dockerfile` 增加 `ARG BUILDTAGS=`（发布构建为空）。

## 四、全部新问题

见 `docs/audits/AUDIT-ROUND-12.md`。摘要：3 个后端问题（KJ-R12-001 已修、002/003 未修），17 个 UI 问题（14 已修、1 未修、2 合并进上述编号），另有 5 条被证伪的假设。

## 五、录像告警端到端验收（KJ-R07-009）

- 方法：测试构建开启停录钩子，只让 HEVC 镜头在第 60 秒起停写 180 秒；音频继续写（模拟"画面没了、连接还在"）。
- 结果：最后一次视频写入 11:13:58 → 告警 11:14:55（**57 秒**）→ 恢复写入 11:16:59 → 解除 11:18:55（**86 秒**）。索引空洞 181 秒，另一镜头 `last_write_ms` 持续前进（12,002 ms 增量），完全不受影响。
- 界面：停录期间概览红条与设置·维护卡片同时可见（`desktop/overview-record-gap.png`、`desktop/settings-maint-record-gap.png`、手机两张）。
- 门限说明：45 秒门限 + 30 秒评估周期 ⇒ 名义窗口 45–75 秒，实测落在窗口内。文档只写窗口，不写"45 秒就报警"。

## 六、观看者恢复（KJ-R07-001）

| 场景 | 结果 |
|---|---|
| 真实 Chrome，冻结该观看者的 ffmpeg | 服务端 16.13 s 结束响应（`reason=starved`），浏览器重连后 `currentTime` 继续增长 |
| 真实 Chrome，看门狗先触发 | 旧会话 `reason=client dur_ms=67890`，新会话 `session starts at a keyframe`，画面恢复 |
| 无头消费者（脚本） | 收到 EOF，重连首字节 820 ms，6 s 内 2.2 MB |
| 共享生产者被 kill -9 | 两个观看者 3.21 s 同时 EOF，新生产者 1.3 s 起播；浏览器里受影响那一路约 9 s 恢复，另一路全程不受影响 |

## 七、共享转码音频与权限

- 音频：实验室 RTSP 源带 `-an`，**没有音轨**；录像里的 opus 轨是空轨（0 包）。因此共享路径 `audio=false` 是正确结论，不是 bug。真实音频只能在米家摄像头上验证，本轮未在生产开启共享。
- 权限：无 token 401；管理员 200；新建 viewer 因 `must_change_password` 被 403（促成 KJ-UI-R12-015 的修复）；删除账号后其令牌立即 401。产品没有按摄像头 ACL，"任何已认证的只读账号可看全部镜头"是现状，已在功能清单写明。

## 八、回放与导出（用户路径）

真实 Chrome：选择日期 → 点时间轴播放（`readyState 4`、1280 宽、`currentTime` 45.6→48.6 前进）→ 打开导出 → 计划 9 段 / 264.7 MB / 547,952 ms → 下载 276,195,114 B → ffprobe 548.18 s、`h264 + opus`。命令行 ffmpeg 成功不算数，这条路径才是用户真正走的。

## 九、共享转码配对测量

同一镜像、同一 HEVC 720p 输入、同一观看时长，冷启动与稳定态分开，进程数按 `/proc` argv[0] 统计：

| 观看者 | 独立：x264 / CPU 均值 | 共享：x264 / CPU 均值 | 变化 |
|---|---|---|---|
| 1 | 1 / 52.3 % | 1 / 55.9 % | +7 % |
| 2 | 2 / 112.2 % | 1 / 58.3 % | −48 % |
| 3 | 3 / 153.7 % | 1 / 59.7 % | −61 % |

冷启动首字节：共享 510 ms（首个观看者）/ 4–9 ms（后来者加入既有生产者）；独立 506–530 ms。共享转码继续默认关闭。

## 十、测试

- `go build ./...`、`go vet ./...` 通过。
- 全量测试所有包通过，0 FAIL（`internal/runtime 10.684 s`、`internal/store 10.532 s`）。
- race：`internal/livetx 1.253 s`、`internal/hub 10.881 s`、`internal/runtime 24.244 s`、`internal/recorder 1.261 s`、`internal/httpapi 60.557 s`，无数据竞争。
- `go build -tags teststall ./...` 通过（测试构建可用），发布构建的 `stallHook == nil` 有单测守着。
- 编码检查 769 个文件 0 问题；凭据扫描 0 命中（pre-commit 报告 10 个暂存项无发现）；前端语法检查 20 个文件 0 问题。
- 新增测试：`TestStripWithoutFootageIsBlankNotAnError`、`TestEmptyMarkerExpires`、`TestTheReleaseBuildHasNoStallHook`。

## 十一、发布与部署

- 提交：`62f620b`（代码 + UI + 测试钩子）、`19eff07`（发布说明）。
- 标签 `v0.36.10` → `62f620b`；Release：https://github.com/lebond2021/kanjia/releases/tag/v0.36.10
- 发布资产：`kanjiad-linux-amd64` 20,872,496 B，sha256 `c31c9f37d101c8108a9c3136d618c5d80c0184e772ea92adf388adf84af34be7`，自报 `kanjia v0.36.10 (62f620b) linux/amd64 go1.26.12`。
- 镜像：`kanjia:v0.36.10`，本机 `.Id` `sha256:15aa57f6a35fc7026a9811c10077decee2f9b652779b3a3d6313c825cbcaec7a`；镜像内二进制 sha256 `78f273e7b8d810012995a4ba74a29c1f55bb6b5471b51167c3fdc3320d36d0fc`（与发布资产差 192 B，因为 `.dockerignore` 排除了 `.git`，镜像构建没有 VCS stamp；两者自报同一 commit）。
- 镜像包：214,103,228 B，sha256 `e862c46c52bec6b9e0a595f19f1ffec582a5b4666191696153bdceb0cc8f2fef`；上传后远端 `sha256sum` 一致，`docker load` 成功。
- 部署：compose 目录 `/vol5/1000/kanjia/docker`，备份 `.env.bak-03610-20261211-131328`、`docker-compose.yml.bak-03610-20261211-131328`，`KANJIA_TAG=v0.36.10`，`docker compose up -d --no-build`。
- `deploy_guard.py pre`：13 项全 PASS（上一镜像 v0.36.9、回滚镜像存在、索引 9915、存储身份在 mapper 设备、磁盘 710 GB、备份 `kanjia-20261211-131251.db` sha 前缀 `0207cbd6db87323e`）。
- `deploy_guard.py post`：**21 项全 PASS**（版本、重启 0、无空库初始化、cameras 3→3、persons 3→3、faces 14→14、labels 3→3、segments 9921、三镜头录像推进、镜像内二进制 sha 匹配、0 条新 ERROR）。

## 十二、部署后生产状态

- `kanjia v0.36.10 (62f620b)`，重启 0，健康；三镜头录像推进（最近一段 1.1 分钟前）。
- 日志：`media keyframe 3`、`miss: connected 4`、`live: session start 0`、`level=ERROR 0`、`level=WARN 3`（启动期 concealment）、`record_gap`/`recorder write failed`/`segment closed with an error`/`forcing reconnect`/`Could not find ref`/`Duplicate POC` 全为 0。
- 磁盘 `/vol5/1000` 219G 已用、710G 可用（24 %）。

## 十三、资源与清理

- 本轮实验室：1 套（`kj-rtsp`、`kj-nvr`、2 个推流容器），2 路 1280×720 合成流，`kj-nvr` 限制 2 核 / 3 GiB / 1024 pids。
- 构建/测试/媒体实验串行执行；重型 gate 单独跑（GOMAXPROCS=3、`-p 4`）。
- 清理：实验室容器与网络拆除；开发镜像 `kanjia:r12`、`r12b`、`r12c`、`r12d`、`r12t` 删除；保留 `kanjia:v0.36.10` 与 `kanjia:v0.36.9`（回滚）。
- `runs/` 只保留截图、JSON/CSV/日志证据与发布资产；导出的 276 MB 测试录像在验收后删除。

## 十四、没做与为什么

1. **RTSP 主辅码流原型**：本轮核心是 UI 审计与可靠性验收，时间用尽。阻塞点已明确：需要一条第二路 RTSP 输入与"逻辑镜头↔主/辅流"的存储结构；预计 1 轮可完成最小原型。
2. **共享音频端到端**：实验室 RTSP 源无音轨；要真实验收必须在米家摄像头上开共享，本轮不做（默认关闭的生产开关不轻易打开）。
3. **WCAG 2.2 自动化审计**：只做人工检查表（对比度、键盘、焦点、图标按钮可访问名，0 个缺名）。
4. **生产界面截图**：涉及真实家庭画面，按红线只在隔离实验室采集。
5. **24 小时以上长跑**：用自然生产积累，不占会话。

## 十五、与前几轮的口径修正

- Round 11 报告里"独立模式 3 观看者 153.7 % "与"共享 59.7 %"本轮复核一致，但上一轮曾把共享测成 1 x264 而实际配置仍开着共享——本轮改用配置文件核对 + `/proc` 计数双确认，配置持久化问题已登记为 D5。
- 「45 秒报警」统一改为「45–75 秒窗口」，Release Notes 同步。
- 生产进程计数一律用 `/proc/<pid>/cmdline` 的真实 argv[0]，不再用 `docker top` 或含关键字匹配。

## 十六、交接要点（给下一轮）

1. 打开 `docs/ui-feature-map.md`，先看"入口缺失/UI 不完整"两栏。
2. KJ-R12-002/003（RTSP 音频与空音轨）需要录制器层面的按镜头音频开关，改动集中但有回归面。
3. KJ-UI-R12-018（导出进度/取消）是纯前端改造，风险低。
4. RTSP 主辅码流原型可直接从 `docs/design-notes.md` 的既有设计继续。
5. 共享转码转正条件：并发安全、真实恢复、音频、权限、性能、细粒度控制——前五项已有证据，缺"细粒度灰度"。

## 十七、结论

这一轮没有改媒体管线主干，改的是"用户看到的是不是真的"：登录失败说人话、停录在概览就能看见、新账号先改密码、空的一天不再报错、事件实时到、媒体健康有入口。同时把 `record_gap` 和观看者恢复这两条反复讨论的链路第一次端到端跑通，并给了共享转码一份同机配对数据。共享转码继续默认关闭，RTSP 音频与主辅码流登记为下一轮候选。
