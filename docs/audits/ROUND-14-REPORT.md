# Round 14 报告：工程发布规范、双环境清理、生产 UI 收口、RTSP 音频

- 轮次：Round 14
- 时间：2026-12-11 14:30 – 18:40 CST（Asia/Shanghai）
- 代码基线：`acfa472` → 发布 `v0.36.14`（`d917a77`）
- 生产：v0.36.11 → v0.36.14，三次部署（v0.36.12 / v0.36.13 / v0.36.14）
- 一句话结论：RTSP 摄像头的声音真的进了录像且重启后不再丢；首页把「哪一路没在录」放到首屏；回放页窄屏溢出在生产实测修好；本地与生产的冗余资源按白名单清掉；**RTSP 录像时间轴声明偏长（KJ-R14-002）测到但未修**。

## 一、基线与身份

| 项 | 值 |
|---|---|
| 本地 HEAD（开工） | `acfa472`，工作树干净，`main...origin/main` 同步 |
| 已有未发布提交 | `2f49e11`（320px 回放修复，Round 13 遗留） |
| 生产版本（开工） | `kanjia v0.36.11 (d7a8e3e)`，镜像 ID `sha256:2ab7b1165880…`，重启 0，healthy |
| 生产数据 | 摄像头 3 / 镜头 4 / 索引 9871 段，录像 184 G，磁盘剩余 714 GB |
| 发布后 | `kanjia v0.36.14 (d917a77)`，重启 0，三路镜头持续写入 |

## 二、生产巡检（开工）

窗口：2026-12-11 14:30–15:10 CST，只读。

- 容器：healthy，重启 0，`/api/health` 正常；`ffmpeg=3 x264=0 motion=3`（`/proc` 按第一 argv 计数，排除扫描器自身）。
- 日志（40 分钟窗口）：`level=ERROR` 0；WARN 17 = 启动期 3 条 `decode: dropped concealment frames` + 9 条 `live: ffmpeg output … reason=client err="signal: killed"`（本轮截图会话自己造成的）+ 2 条 `GET /api/preview status=404`（新问题，见 KJ-R13-001）。
- 录像：三路镜头最后分段均在 0.2 分钟内；`record_gap` / `recorder write failed` / `segment closed with an error` 全为 0。
- 存储：`/vol5/1000 932G 217G 712G 24%`；`kanjia.db` 12,365,824 B。
- 旧资产：12 个 kanjia 镜像（6.3 GB 冗余）、8 个旧 tar（1.6 GB）、10 个自动备份、`/tmp` 4 个上传包（约 850 MB）。

## 三、功能与问题 → 提交 → LAB 验证 → Release → 生产验收

| 功能 / 问题 | 提交 | LAB 验证 | Release | 生产验收 |
|---|---|---|---|---|
| RTSP 音频进录像（KJ-R12-002/003） | `2733340` | 分段含 `opus 48 kHz`，`mean_volume −21.1 dB`；包数 2359–3105/段 | v0.36.12 | 部署后 0 ERROR；生产为小米源，未改变其音频行为 |
| 音频能力持久化（重启后首段不静音） | `2733340` | 重启后 `cameras.audio=1`，17:36:07 起每段都有音轨 | v0.36.12 | 迁移自动补列，旧库无损 |
| 概览页顺序与录像健康（KJ-UI-R14-002） | `728998b` | DOM 顺序 录像健康 → 统计 → 最近事件 → 活动 → 系统状态（折叠） | v0.36.12 | 生产 AFTER 截图 `desktop/overview.png` |
| 事件页首屏（KJ-UI-R13-011） | `728998b` | 手机 `evMore.open=false`、`evDenWrap.open=false`、`#evGrid` 顶部 421 px | v0.36.12 | AFTER `mobile/events.png` |
| 多镜头空态（KJ-UI-R14-004） | `728998b` | 有录像 `offHidden=true`；无录像显示「没有录像」 | v0.36.12 | AFTER `desktop/sync.png` |
| 导出改原生下载 | `728998b` | 2,233,187,216 B 落盘，ffprobe `h264` 4437.79 s | v0.36.12 | 生产按钮可用（未做 2 GB 生产下载，见 NOT RUN） |
| 后台播放条不压内容（KJ-UI-R14-003） | `728998b` | `body.has-pill` 预留高度 | v0.36.12 | AFTER 手机截图无遮挡 |
| 回放窄屏溢出（KJ-UI-R14-001） | `728998b` `6d94246` `d917a77` | 三次修正，最终 320/390 均 0 px | v0.36.12→13→14 | **生产脚本实测 `scrollWidth == innerWidth`（320/390）** |
| 跨段导出丢音轨的说明 | — | 首段无音轨则导出无音轨（已记录） | v0.36.12 | 未在生产触发 |

## 四、UI 缺陷收口（生产确认 → 修复 → 生产复测）

| ID | 现象（生产实测） | 处理 |
|---|---|---|
| KJ-UI-R14-001 | 回放页 390 视口 562 px 宽、溢出 172 px；320 视口 242 px | 修好，v0.36.14 复测 0 px |
| KJ-UI-R14-002 | 概览首屏是三张卡片，录像健康在第二屏 | 顺序改为 告警 → 录像健康 → 业务摘要 → 最近事件 → 活动与存储 → 系统状态（折叠） |
| KJ-UI-R14-003 | 「后台 N 路播放中」悬浮条压住表格/时间轴 | 预留高度，手机与桌面都不再覆盖 |
| KJ-UI-R14-004 | 多镜头第 4 块黑屏无说明 | 空态文案「没有录像」，副标题承诺与实现一致 |
| KJ-UI-R14-005 | 区域预览、回放缩略图未脱敏 | 本轮截图改为**不透明遮挡**（`video,img,canvas,picture` 整块隐藏，容器填充底色，背景图置空） |
| KJ-UI-R13-011 | 手机事件页首屏全是筛选 | 收进「更多筛选」+ 条件计数 + 密度图折叠 |
| KJ-UI-R13-014 | 320 概览/多镜头横向 12 px | `minmax(min(320px,100%),1fr)` 修好 |

## 五、RTSP 音频（本轮主体）

实现要点：

- 拉流第二路输出 `-map 0:a:0? -c:a libopus -b:a 48k -ar 48000 -ac 1 -f ogg pipe:3`；`?` 保证无音轨摄像头照常连接。
- `internal/media/oggread.go` 解析 Ogg 页与 255-lace 续包；`internal/media/opus.go` 按 TOC 字节算每包采样数（SILK/CELT 全配置），取代按到达间隔估算——后者把 60 秒写成 85 秒。
- 能力持久化：`cameras.audio`（-1/0/1），启动时按需补列；`audioForLens` 先看库再看源类型，RTSP 在未证明前保持 false。
- `Probe` 改 JSON 解析（csv 的字段顺序导致「每台摄像头都被拒」的假故障）。

实测（实验室，合成 440 Hz 正弦）：

| 指标 | 值 |
|---|---|
| 分段音轨 | `opus 48 kHz 单声道`，2359–3105 包/60 秒段 |
| 音量 | `mean −21.1 dB / max −18.0 dB`（非静音） |
| 重启后首段 | 有音轨（`cameras.audio=1` 生效） |
| 音轨跨度 | 47–54 秒（视频轨声明 101–110 秒，见第六节） |

## 六、测到但未修：RTSP 时间轴声明偏长（KJ-R14-002，P2 OPEN）

- 现象：60 秒目标分段声明 `dur≈106.9 s`，`video=1300 帧 PTS 0..106.8`，而相邻分段起始时间相差 61 秒（墙钟正确）；音轨只覆盖 0..52.18 s。
- 生产对照（小米路径）：每包声明 `duration_time=0.050`，PTS 间隔 66–80 ms，文件时长 233–305 秒（与墙钟一致）。
- 判断：不是录制器整体错误，而是 RTSP 源侧帧时间戳推进慢于到达；录制器在小米路径上正确。未在本轮改，避免在证据不足时动时间戳代码。

## 七、发布与部署

| 版本 | 提交 | 部署时间 | pre | post | 说明 |
|---|---|---|---|---|---|
| v0.36.12 | `9892501` | 2026-12-11 17:50:12 CST | 13/13 PASS | 20/20 PASS | RTSP 音频 + UI 收口 |
| v0.36.13 | `49947f6` | 2026-12-11 18:04:50 CST | 0 failure | 0 failure | 回放窄屏第一版修正（不完整） |
| v0.36.14 | `d917a77` | 2026-12-11 18:11:28 CST | 0 failure | 0 failure | 选择器落到真实 DOM 结构，生产复测 0 px |

资产身份（三者是不同对象，分别记录）：

| 版本 | 发布二进制 | sha256 | 镜像本地 ID | 镜像内二进制 sha256 |
|---|---|---|---|---|
| v0.36.12 | 20,913,488 B | `eca58717d5404e26…` | `sha256:2c6681088b30…` | `ccaeb90576ee1a83…` |
| v0.36.13 | 20,913,488 B | `c407e1b577e4be97…` | `sha256:3b69b03c476e…` | `3ebb39d71b863aba…` |
| v0.36.14 | 20,913,488 B | `6e45dc4bf2bd438f…` | `sha256:f20bdd105fe5…` | `ddc29cf67b20928d…` |

镜像 tar 传输校验：v0.36.12 `e7ed87feec603de5…`、v0.36.13 `89954b712aa53c1a…`（tar 层）、v0.36.14 上传后由宿主机 `sha256sum` 核对。

GitHub 治理：

| 项 | 结果 |
|---|---|
| 提交规范 | 5 个提交，均为 `type(scope): imperative`，正文含现象/根因/兼容性 + `Refs:` |
| 推送 | `acfa472..d917a77` 已推送，本地与远端同步 |
| 标签 | `v0.36.12` `v0.36.13` `v0.36.14` 指向各自提交 |
| Release | 三个 Release 均有 `kanjiad-linux-amd64` + `.sha256` |
| README / CHANGELOG | 本轮重写 README（产品入口），新增 CHANGELOG |
| 线上 CI | **BLOCKED**：`gh run list` 为空，仓库没有可核对的 CI 运行记录 |
| govulncheck | NOT RUN（本版无依赖/工具链变更，按 30 天策略下一轮补） |

## 八、生产 AFTER 与截图

- 采集：本机真实 Chrome（`channel=chrome`），注入现有管理员令牌，未绕过认证；禁用缓存；每页等待稳定。
- BEFORE：v0.36.11（`d7a8e3e`），85 张（43 视口 + 42 整页）。
- AFTER：v0.36.14（`d917a77`），85 张，**全部 overflow 0 px**。
- 溢出对比（视口宽 − 页面宽）：`mobile/playback` 172 → 0；`narrow/playback` 242 → 0；`narrow/overview` 12 → 0；`narrow/sync` 12 → 0。
- 交付包：`runs/r14/KANJIA-UI-ROUND-14-v0.36.14.zip`，41,699,180 B，sha256 `8cb0a021772ac9d1…`，264 个成员（262 张 PNG 全部解码通过，174 行索引与文件一一对应）。

| 页面 | 生产 AFTER 文件 | 真实尺寸 | overflow | 状态 |
|---|---|---|---|---|
| 概览 | `production/desktop/overview.png` | 1440×900 | 0 | 顺序已改 |
| 回放 | `production/mobile/playback.png` | 390×844 | 0 | 已修 |
| 回放（320） | `production/narrow/playback.png` | 320×720 | 0 | 已修 |
| 事件 | `production/mobile/events.png` | 390×844 | 0 | 首屏有事件 |
| 多镜头 | `production/desktop/sync.png` | 1440×900 | 0 | 空态有说明 |
| 设置（13 分区） | `production/desktop/settings-*.png` | 1440×900 | 0 | 全部分区 |

## 九、门禁

| 门禁 | 结果 |
|---|---|
| `go build ./...` | ok |
| `go vet ./...` | ok |
| `go test -count=1 -p 4 ./...` | 全部包 ok，0 FAIL |
| `go test -race`（store/runtime/recorder/rtspsource/media） | ok（store 109.6 s、runtime 23.5 s） |
| `check_encoding.py` | 787 文件 0 问题 |
| `check_secrets.py --all` | 3396 项 0 findings |
| `check_js_syntax.py` | 20 文件 0 问题 |
| 真实 Chrome 回放/导出/布局 | 通过（导出 2.14 GB 落盘可解码） |
| 媒体/告警/音频 | 音频：LAB 通过；告警：本轮未重复注入（Round 12 已验收） |
| 导出取消与临时文件 | **NOT RUN**（原生下载的取消由浏览器接管，未做端到端取消验证） |
| 线上 CI | BLOCKED（无运行记录） |
| govulncheck | NOT RUN |

## 十、双环境清理

详见 `docs/audits/CLEANUP-ROUND-14.md` 与 `runs/r14/cleanup-manifest.json`。

| 环境 | 类别 | BEFORE | AFTER | 释放 |
|---|---|---|---|---|
| 本地 | `runs/` | 7.55 GB | 790 MB | 6.76 GB |
| 本地 | kanjia 镜像 | 9 个（7.3 GB） | 2 个（1.62 GB） | 5.7 GB |
| 本地 | 测试容器 | 4 个 | 0 | — |
| 生产 | kanjia 镜像 | 12 个（6.3 GB 冗余） | 2 个 | 5.7 GB |
| 生产 | 部署目录旧 tar | 8 个（1.6 GB） | 0 | 1.6 GB |
| 生产 | 自动备份 | 10 个 | 2 个 | 约 90 MB |
| 生产 | `/tmp` 上传包 | 4 个（约 850 MB） | 0 | 约 850 MB |

录像真实增长（184 G → 仍为 184 G 量级）单独列出，不计入清理收益。

## 十一、未做 / 未验证（明确列出）

- **NOT RUN**：导出取消端到端验证；生产 2 GB 导出下载；告警注入复测；共享转码音频门禁；govulncheck；线上 CI。
- **BLOCKED**：CI 运行记录（仓库无运行）；PTZ / 分享页 / 小米账号页面截图（需真实设备或第三方账号）。
- **未修**：KJ-R14-002（RTSP 时间轴声明偏长，P2 OPEN）；`GET /api/preview` 404（KJ-R13-001，P3 OPEN，未复现）。
- **INCOMPLETE**：UI 的 200% 文字缩放与 24×24 目标尺寸只做了抽样检查，未做全页 WCAG 扫描。

## 十二、资源

- 本地峰值：媒体实验 1 套（4 容器）、合成流 2 路、CPU 峰值约 74%（`kj-pub2` 73% 为 HEVC 推流）、测试录像 < 3 GB。
- 单次媒体实验时长：均 < 30 分钟。
- 生产：CPU 15–61%（截图会话期间偏高）、内存 1.0–1.1 GiB、pids 184。

## 十三、下一轮建议

1. 专门处理 KJ-R14-002：把 RTSP 源的帧时间戳改成按到达时间单调推进，或改为从 ffmpeg 输出携带的 PTS 取时间；用 60 秒分段 × 20 次采样验收「声明时长 ≈ 墙钟」。
2. 把「导出取消 → 服务端停止写入 → 临时文件清理」做成自动化验收。
3. 补 govulncheck 与 CI（或明确放弃 CI，改为本地 `scripts/gate.sh` 记录）。
4. 事件页在手机上的详情抽屉、设置页 200% 缩放与 24×24 触控目标做全量检查。
5. 共享转码的音频与慢客户端门禁补齐后，再决定是否在生产开启。
