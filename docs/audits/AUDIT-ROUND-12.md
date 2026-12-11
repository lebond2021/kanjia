# Round 12 统一问题登记册

- 版本基线：v0.36.9 → v0.36.10（commit 62f620b）
- 观察窗口：2026-12-11 10:20–13:20 CST（生产）；实验室窗口见各条证据
- 生产实例：单机 Docker，数据目录 `/vol5/1000/kanjia`
- 严重度：P0 录像/数据损坏；P1 主要功能不可用；P2 局部功能受损或有误导；P3 体验/一致性
- 证据等级：生产确认 / 复现确认 / 源码推断 / 可疑现象 / 未验证

## 一、本轮新发现

### KJ-R12-001 没有录像的一天让缩略图接口 500

| 字段 | 内容 |
|---|---|
| 来源 | 生产巡检 + UI 截图（`/api/thumbs/strip` 500） |
| 环境 | 生产 v0.36.9；实验室复现 |
| 观察窗口 | 2026-12-11 10:20–10:40 CST |
| 频次 | 每次打开没有录像的一天的回放页 |
| 预期 | 返回空条或明确的"无录像" |
| 实际 | `status=500 ms=5087 err="strip: no frame could be read for this span"` |
| 业务影响 | 回放页在没有录像的日期报错，用户以为服务坏了 |
| 严重度 | P2 |
| 证据等级 | 生产确认 |
| 证据 | `runs/r12/ui-final/desktop/playback-export.png` 的控制台 500；容器日志同名错误 |
| 根因 | `internal/runtime/strips.go` 把"这一段抽不到帧"当成错误返回 |
| 状态 | **FIXED**（v0.36.10） |
| 修复 | 新增 empty 标记（2 分钟 TTL）与 `blankStrip`，返回同尺寸空白 JPEG（`Frames: 0`），不再起十二次 ffmpeg 去找不存在的画面 |
| 验收 | `TestStripWithoutFootageIsBlankNotAnError`、`TestEmptyMarkerExpires` 通过；UI 上无录像的一天正常显示空条 |

### KJ-R12-002 RTSP 摄像头永远没有声音

| 字段 | 内容 |
|---|---|
| 来源 | 共享转码音频验收时的意外发现 |
| 环境 | 实验室（RTSP 源，`storage.audio: true`） |
| 观察窗口 | 2026-12-11 11:40–12:10 CST |
| 频次 | 必然 |
| 预期 | 配置开了"录像声音"，有音轨的 RTSP 摄像头应当录到声音 |
| 实际 | 拉流命令带 `-an`（`internal/source/rtspsource/rtspsource.go:91`），音频在源头被丢弃；录像里的 opus 轨 0 个包 |
| 业务影响 | RTSP 用户的"音频"开关不可能生效；米家摄像头不受影响 |
| 严重度 | P3 |
| 证据等级 | 复现确认 |
| 证据 | `runs/r12/audio_check.py`：录像 `hevc+opus`，但 `ffprobe -select_streams a -show_packets` 计数为 **0**；进程命令行为 `ffmpeg … -i rtsp://… -an -c:v copy … pipe:1` |
| 根因 | RTSP 源只实现视频通路；音频需要独立的解复用与封装路径 |
| 状态 | **DEFERRED**（本轮预算不足，且不是回归） |
| 建议 | 要么实现 RTSP 音频直通（AAC/Opus 到 mp4 的封装），要么在 UI 明确标注"RTSP 摄像头无声音"。本轮已先做后者：设置页注明 |
| 验收 | 若实现：RTSP 流录音含真实音频包且与视频同步；若只标注：设置页与功能清单口径一致 |

### KJ-R12-003 没有音频的源也会声明空 opus 轨

| 字段 | 内容 |
|---|---|
| 来源 | 同上 |
| 环境 | 实验室 |
| 观察窗口 | 2026-12-11 11:40–12:10 CST |
| 频次 | 必然 |
| 预期 | 源没有音频时，录像不应声明音轨 |
| 实际 | 段文件里有 opus 轨，`duration=107.6`，但 0 个包 |
| 业务影响 | 播放器显示一条静音音轨，用户以为"录到了但没声音" |
| 严重度 | P3 |
| 证据等级 | 复现确认 |
| 证据 | `runs/r12/audio_check.py` + `runs/r12/playback-accept.json` 导出文件 ffprobe（`h264` + `opus`，时长 548.2 s） |
| 根因 | `recorder.Options.Audio` 是全局开关，写段时就建音轨，等第一个音频包才写入（设计上为了避免中途换 init 段） |
| 状态 | **OPEN** |
| 建议 | 按摄像头来源决定是否声明音轨（RTSP → 不声明）；需要按镜头的音频开关，属于录制器结构改动 |
| 验收 | RTSP-only 部署下新段不含音轨；米家摄像头仍含音轨 |

### KJ-UI-R12-001 登录失败提示"登录已失效"

| 字段 | 内容 |
|---|---|
| 来源 | UI 截图基线 |
| 环境 | 实验室 v0.36.10-dev；生产 v0.36.9 同样 |
| 观察窗口 | 2026-12-11 10:45 CST |
| 频次 | 每次输错密码 |
| 预期 | 提示"用户名或密码不正确" |
| 实际 | 提示"登录已失效" |
| 业务影响 | 首次使用者以为会话出了问题，而不是密码错了 |
| 严重度 | P2 |
| 证据等级 | 复现确认 |
| 证据 | `runs/r12/ui/desktop/login-failed.png`；服务端返回 401 `invalid username or password` |
| 根因 | `internal/web/dist/assets/js/api.js` 把所有 401 统一改写为"登录已失效" |
| 状态 | **FIXED** |
| 修复 | 只在请求确实携带了旧 token 时才按会话过期处理 |
| 验收 | 错密码显示正确文案；过期会话仍回登录页 |

### KJ-UI-R12-003 概览系统状态值被截断

来源 UI 截图；P2；复现确认；`desktop/overview.png` 中「AI 检测在设置里是关…」「已用 61.1% / 阈值 8…」；根因 `.hstat` 单行 `nowrap` + 三列网格；**FIXED**：值独占一行；验收：三类状态值完整可见（1440 与 390）。

### KJ-UI-R12-004 卡片说"点任意卡片进到对应页面"却不可点

来源 UI 截图；P3；复现确认；副标题承诺跳转，六个统计卡片无点击处理；**FIXED**：卡片加 `data-go` 与点击跳转；验收：每张卡片都能到对应页面。

### KJ-UI-R12-005 导出对话框显示 00:00:00 – 00:00:00

来源 UI 截图；P2；复现确认；整天导出时起止被格式化成零点；**FIXED**：显示"全天 YYYY-MM-DD"，并附段数/大小/时长；验收：`playback-export.png` 文案正确。

### KJ-UI-R12-009 弹窗跨路由残留并吃掉点击

来源 UI 截图（导出弹窗盖在运维页上）；P2；复现确认；根因 `#modalHost` 在 `#view` 之外，路由切换不清理；**FIXED**：dispatch 时先派发 Esc 再清空宿主；验收：切换页面后无残留弹窗。

### KJ-UI-R12-010 移动端标签栏 7 列放 8 个入口

来源 手机截图；P2；复现确认；「设置」换行并被固定栏遮住正文；**FIXED**：列数 8、正文底部留白 84px；验收：`mobile/overview.png` 单行显示。

### KJ-UI-R12-011 回放时间轴被舞台挤出首屏

来源 桌面截图；P2；复现确认；16:9 舞台在 900px 高窗口把时间轴推到折叠线下；**FIXED**：舞台 `max-height: calc(100dvh - 340px)`；验收：`playback-playing.png` 中时间轴可见。

### KJ-UI-R12-012 停录在概览完全看不见

来源 停录验收截图；**P1**；复现确认；告警只存在于设置·维护；**FIXED**：概览横幅（红＝停录、黄＝离线）+ 录像列实时状态；验收：停录期间概览有红条且文案含镜头与最后写入时间。

### KJ-UI-R12-013 移动端镜头表挤成竖条

来源 手机截图；P2；复现确认；**FIXED**：窄屏表格最小宽度 520 可横向滚动；验收：`mobile/cameras.png` 文字不拆行。

### KJ-UI-R12-014 `/api/preview` 一直 401

| 字段 | 内容 |
|---|---|
| 来源 | UI 截图（设置·动静页控制台两条 401） |
| 环境 | 实验室；生产同样路径 |
| 观察窗口 | 2026-12-11 11:20 CST |
| 频次 | 每次打开运动区域/灵敏度预览 |
| 预期 | 返回预览图 |
| 实际 | `err="invalid or expired token"`，三处调用把时间戳塞进 `t=` |
| 业务影响 | AI 运动区域和灵敏度无法预览，用户只能盲配 |
| 严重度 | P2 |
| 证据等级 | 复现确认 |
| 证据 | `runs/r12/ui-final/screenshot-index.json` 中 `settings-motion` 的 console_errors；容器日志同名错误 |
| 根因 | 缓存击穿参数与媒体令牌参数同名 `t` |
| 状态 | **FIXED** |
| 修复 | 缓存击穿改用 `ts=`（三处） |
| 验收 | 预览图正常渲染，控制台无 401 |

### KJ-UI-R12-015 新账号首次登录后处处 403

| 字段 | 内容 |
|---|---|
| 来源 | 权限验收（新建 viewer 账号后请求全被拒） |
| 环境 | 实验室 v0.36.10-dev |
| 观察窗口 | 2026-12-11 12:35 CST |
| 频次 | 每个新建账号首次登录 |
| 预期 | 引导改密码，改完正常使用 |
| 实际 | 只弹一条 toast，随后进入主界面，所有请求 403 `password_change_required` |
| 业务影响 | 新账号看到的是空壳界面，且没有可见的出路 |
| 严重度 | P2 |
| 证据等级 | 复现确认 |
| 证据 | `runs/r12/shared-auth.json`（viewer 拉流 403）→ 修复后 `runs/r12/first-login.json`（改密表单 → 总览 → 实时 2 路 `readyState 4`） |
| 根因 | `main.js` 只 toast，不拦截 |
| 状态 | **FIXED** |
| 修复 | `#pwForm` 改密表单，`must_change_password` 时优先展示，改完 `boot()` |
| 验收 | `desktop/first-login-password.png`、`desktop/first-login-after.png` |

### KJ-UI-R12-016 告警埋在维护页第 5 张卡片

来源 UI 截图；P2；复现确认；告警在「备份与诊断」中部，文案"已经 X 没有录像"与真实判据（没有写入画面）不符；**FIXED**：提到首位、`id="alerts"`、文案改为"45 秒没有写入画面（最后一次写入 HH:MM:SS）"；验收：`desktop/settings-maint-record-gap.png`。

### KJ-UI-R12-017 告警历史无入口

来源 UI 截图；P3；复现确认；只能看未恢复；**FIXED**：范围切换"全部（含已恢复）"，显示恢复时间与 `resolved_note`；验收：`desktop/settings-maint-history.png`。

### KJ-UI-R12-018 导出没有进度与取消

来源 导出验收；P3；复现确认；点确认后浏览器下载阶段无进度、无取消；**状态 OPEN**（建议：先 HEAD 拿长度再流式下载 + 进度条 + AbortController）。

### KJ-UI-R12-019 事件页只能手动刷新

来源 功能清单比对；P3；源码推断 + 本轮实测；`/api/events/stream` 早已存在但前端未用；**FIXED**：SSE 接入，`#evLive` 显示实时/离线，筛选时不打扰；验收：新事件在无刷新情况下出现。

### KJ-UI-R12-020 媒体健康没有入口

来源 功能清单比对；P3；源码推断；`/api/cameras/health` 只有概览摘要；**FIXED**：运维新增"媒体状态"标签；验收：`desktop/ops-media.png` 显示两镜头"录像中"、最近写入、关键帧、段数、丢帧、观看者、上游。

## 二、继承问题的状态变化

| ID | 标题 | 上轮状态 | 本轮状态 | 说明 |
|---|---|---|---|---|
| KJ-R07-001 | 观看者掉队后没有服务端上界 | FIXED（仅单测） | **FIXED / OBSERVING** | 本轮真实 Chrome 与无头消费者双路径实测：服务端 16.13 s 结束响应 `reason=starved`，浏览器与脚本均能重连并继续出画 |
| KJ-R07-009 | `record_gap` 缺少端到端验收 | OPEN | **FIXED / OBSERVING** | 57 s 触发、86 s 解除、旁路镜头不受影响；`LastSegmentEnd` 陈旧读取仍单列 |
| — | `LastSegmentEnd` 偶发陈旧读取 | OPEN | **OPEN** | 本轮未复现，未做任何无证据修改 |
| KJ-R09-002 | 已删除摄像头的历史告警仍 OPEN | OPEN | **OPEN（DEFERRED）** | 按红线不直接改生产数据；建议下一轮做一次带确认的清理 |
| KJ-R07-005 | 每个观看者一个转码进程 | OPEN | **INVESTIGATING** | 共享转码原型可用、默认关闭；配对数据见报告 §九 |
| KJ-R10-003 | 导出/播放 DTS 非单调 | OPEN | **DISPROVED（探针伪影）** | `-c copy` 0 警告、12 个样本 0 重复 POC；不再改录制器时间戳 |

## 三、被证伪的假设（本轮）

| 编号 | 假设 | 证据 |
|---|---|---|
| D1 | "设置页没有深链接，无法直接打开某个分区" | `settings.js` 的 `show(params.get("sec") || "rec")` 工作正常；概览卡片跳转 `#/settings?sec=rec` 实测有效 |
| D2 | "事件页密度条画坏了" | 它是 64px 画布，按设计如此，不是图表 |
| D3 | "回放没有倍速" | 控制栏有 `1×` 选择，`SPEEDS = [0.5, 1, 2, 4, 8, 16]` |
| D4 | "设置页没有粘性保存栏" | 每个分区自带保存按钮，语义是"分区级保存" |
| D5 | "共享转码在独立模式下仍被复用，说明代码有 bug" | 真实原因是实验室配置里 `stream.shared_transcode: true` 被上一次 `--shared` 运行持久化；改回 false 后 3 观看者出现 3 个 x264 |

## 四、未验证 / 未执行

1. WCAG 2.2 自动化审计（只做了人工检查表）。
2. 生产界面截图（涉及真实家庭画面，按红线不采集）。
3. 24 小时以上长跑（使用自然生产运行积累证据，不为凑时长占用会话）。
4. RTSP 主辅码流原型（本轮核心是 UI 审计与可靠性验收，预算内未开工，见报告 §十四）。
5. 共享转码音频端到端（实验室 RTSP 源没有音轨；米家摄像头是唯一真实音频路径，未在生产开共享）。
6. `govulncheck` 与在线 CI 状态。
7. 真实桌面播放器（VLC/MPV）打开导出文件。

## 五、复现命令

```bash
# record_gap 端到端（测试构建，发布构建无此钩子）
docker build -f docker/Dockerfile --build-arg BUILDTAGS=teststall -t kanjia:r12t .
docker run -e KANJIA_TEST_REC_STALL=60:180 -e KANJIA_TEST_REC_STALL_LENS=<lens> …
python3 runs/r12/wait_gap.py <port> <password>          # 观察 alerts 行与解除时间

# 观看者上界（无头消费者）
python3 runs/r11/freeze.py <port> <password> 40

# 共享生产者退出
python3 runs/r11/kill_shared.py <port> <password> h264

# 回放与导出（真实 Chrome）
python3 runs/r12/playback_accept.py http://127.0.0.1:<port> <password> out.json downloads chrome
python3 runs/r12/playback_play.py  http://127.0.0.1:<port> <password> out2.json chrome

# 首次登录改密
python3 runs/r12/first_login.py http://127.0.0.1:<port> <adminpw> out3.json chrome
```

## 六、ID → 证据索引

| ID | 证据文件 |
|---|---|
| KJ-R12-001 | `runs/r12/ui-final/desktop/playback-export.png`、`internal/runtime/strips_test.go` |
| KJ-R12-002/003 | `runs/r12/audio_check.py` 输出、`runs/r12/playback-accept.json` |
| KJ-UI-R12-001…013 | `runs/r12/ui-final/screenshot-index.json` |
| KJ-UI-R12-014 | `settings-motion` 的 console_errors、容器日志 |
| KJ-UI-R12-015 | `runs/r12/shared-auth.json`、`runs/r12/first-login.json` |
| KJ-UI-R12-016/017/020 | `desktop/settings-maint-*.png`、`desktop/ops-media.png` |
| KJ-UI-R12-019 | `internal/web/dist/assets/js/views/events.js`、实验室实时插入观测 |
| KJ-R07-001 | `runs/r12/browser-recovery.json`、`runs/r12/shared-recovery.json` |
| KJ-R07-009 | `runs/r12/recgap.json` |
| 共享转码成本 | `runs/r12/coldwarm-shared.json`、`runs/r12/coldwarm-independent2.json` |
