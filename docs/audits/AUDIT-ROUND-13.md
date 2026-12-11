# 统一问题登记册 — Round 13

字段固定：ID / 标题 / 发现来源 / 环境 / 观察窗口 / 频次 / 预期 / 实际 / 影响 / 严重度 / 证据等级 / 证据 / 根因 / 状态 / 修复 / 验收标准。历史问题沿用原 ID。

## 一、本轮新增：界面（生产截图确认）

### KJ-UI-R13-001 手机设置页实际宽度 549 px（视口 390）
- 来源：外部复审 + 本轮生产截图；环境：生产 `v0.36.10`；窗口：2026-12-11 13:40 CST；频次：稳定复现
- 预期：390 px 视口不出现整页横向滚动；实际：`mobile/settings.png` 图像宽 549 px，整页可左右拖动
- 影响：手机上半数设置项要靠横向拖动才能读；严重度 P2；证据等级：生产确认
- 证据：`runs/r13/ui-production-before/mobile/settings.png`（390×2744 声明，实际 549 px 宽）；索引 `overflow_px=159`
- 根因：Round 12 我自己加的 `@media (max-width:560px){.tbl{min-width:520px}}` 把页面上所有表格顶宽；图片宽度就是证据
- 状态：FIXED（`d7a8e3e`）；修复：最小宽度只作用于 `.table-wrap .tbl`/`.tbl-wrap .tbl`，`.tbl` 本体 `min-width:0` + `overflow-wrap:anywhere`；手机端隐藏次要列 `.col-wide`
- 验收：390 px 下 8 个路由 `scrollWidth == clientWidth`；`runs/r13/ui-production-after/mobile/settings.png` 宽 390、`overflow_px=0`

### KJ-UI-R13-002 「后台 N 路播放中」浮层遮挡内容
- 来源：外部复审 + 生产截图；环境：生产；窗口 13:40；频次：稳定
- 预期：后台播放提示不遮挡页面内容与导航；实际：固定左下角，压住设置导航底部与相机卡片
- 影响：低频但可点的控件被盖住；P2；证据等级：生产确认
- 证据：`ui-production-before/desktop/settings-rec.png`（左下角浮层压住「关于」）
- 根因：`.stream-pill{left:16px;bottom:16px}` 与左侧导航列重叠
- 状态：FIXED；修复：桌面改右下角；手机端 `left/right:var(--sp-3)`、`bottom:calc(64px + safe)`（导航上方），`justify-content:space-between`
- 验收：`ui-production-after` 任一桌面图无遮挡；手机图浮层在导航之上、不盖内容

### KJ-UI-R13-003 相机页每个镜头一张大播放器
- 来源：外部复审；环境：生产；P2；证据等级：生产确认
- 证据：`ui-production-before/desktop/cameras.png`（缩略图占满视口，编辑/删除被推到折叠线以下）
- 根因：`.lens-thumb` 无高度上限 + `.grid-3` 用 `auto-fit`，单个镜头卡片被拉满整行
- 状态：FIXED；修复：`.lens-thumb{max-height:200px}`、`.grid-3` → `auto-fill`；缩略图仍是 `/api/preview` 静态帧（不是直播流），不会为每台相机起转码
- 验收：3 台相机/4 镜头时首屏能看到两台设备与全部主要按钮；`ui-production-after/desktop/cameras.png`

### KJ-UI-R13-004 关于页版本显示 `[object Object]`、运行时长恒 `0 小时`
- 来源：外部复审；P3；证据等级：生产确认
- 证据：`ui-production-before/desktop/settings-about.png`；根因：`/api/system/info` 的 `version` 是 `version.Info{Version,Commit,Go,OS,Arch}` 结构体，前端直接插值
- 状态：FIXED；修复：按字段拼 `vX (commit)`；运行时长改小时+分
- 验收：`ui-production-after/desktop/settings-about.png` 显示 `v0.36.11 · d7a8e3e` 与真实运行时长

### KJ-UI-R13-005 回放控制栏把时间轴挤出首屏
- 来源：外部复审；P2；证据等级：生产确认
- 证据：`ui-production-before/desktop/playback.png`（时间轴在 900 px 折叠线以下）
- 根因：控制条 15 个控件一行，`.pb-stage` 用 `100dvh-340px` 仍偏高
- 状态：FIXED；修复：低频（逐帧/上一段/画质/循环/抓拍/下载）进 `#pbMorePanel`，桌面 `display:contents` 保持单行、手机折叠为第四行按需展开；`.pb-stage` 高度收紧
- 验收：1440×900 与 390×844 下时间轴与播放键同屏；`ui-production-after/desktop/playback.png`、`runs/r13/ui-states/mobile/playback-more-open.png`

### KJ-UI-R13-006 收到字节但画面 0×0 时显示绿色「直播」
- 来源：外部复审；P1（误导性状态）；证据等级：生产确认（实验室复现）
- 证据：`ui-production-before/mobile/live-grid.png`（`0×0 · 0.0 MB 已接收` + 绿标）
- 根因：徽标由「已收到数据」推导，没有看解码结果
- 状态：FIXED；修复：`paintBadge()` 依据 `videoWidth`/`readyState`/重连状态输出 `连接中 / 已收到数据，等待解码 / 缓冲中 / 直播 / 重连中`
- 验收：同一时刻的画面与徽标一致；`runs/r13/ui-lab-after2/mobile/live-grid.png`（连接中 / 缓冲中）

### KJ-UI-R13-007 手机底部导航 8 个入口
- 来源：外部复审；P2；证据等级：生产确认
- 证据：`ui-production-before/mobile/overview.png`（两行、压住内容）
- 根因：`.tabs{grid-template-columns:repeat(8,…)}`
- 状态：FIXED；修复：手机端 5 列（概览/实时/回放/事件/更多），其余进「更多」面板；桌面导航不变；路由与深链接不变
- 验收：手机任意页面底部只有 5 个入口、无第二行、`.view` 底部留白足够；点「更多」可达多镜头/相机/运维/设置

### KJ-UI-R13-008 多镜头页黑屏画面无状态
- 来源：外部复审；P2；证据等级：生产确认
- 状态：MERGED → KJ-UI-R13-006（同一个播放器状态词根因）；多镜头卡片复用同一套状态词

### KJ-UI-R13-009 概览是六张统计卡片，看不出是否在录像
- 来源：外部复审；P2；证据等级：生产确认
- 状态：FIXED；修复：顺序改为告警横幅 → 录像健康 → 3 张卡片 → 活动与存储 → 最近事件 → 系统状态；卡片可点；采样帧/丢帧移入运维→媒体状态
- 验收：首屏出现每一路的录像状态；`ui-production-after/desktop/overview.png`

### KJ-UI-R13-010 设置页声称「改动即时保存」，实际每区有保存按钮
- 来源：外部复审；P3；证据等级：生产确认（代码核对：sSave/mSave/aSave/vSave/rSave/hSave/fSave/rtSave 均在）
- 状态：FIXED；修复：副标题改为「改完点该区右下角保存」；13 个分区按五组加标题（仅视觉分组，不加点击层级；手机端隐藏分组标题）
- 验收：`ui-production-after/desktop/settings-rec.png`

### KJ-UI-R13-011 事件页移动端筛选占满首屏
- 来源：外部复审；P2；证据等级：生产确认；证据：`ui-production-before/mobile/events.png`
- 状态：OPEN（本轮未修）；建议：常用筛选留一行，其余进「筛选」抽屉并显示已选条件与清除；密度图默认折叠
- 验收：390 px 下首屏至少出现 3 条事件

### KJ-UI-R13-012 回放状态区分（无录像/加载/失败/暂停）
- 状态：PARTIAL；空日期的条带与导出范围已修（Round 12 的 KJ-R12-001 + 本轮导出文案），播放器级状态词随 006 统一，黑屏原因细分仍 OPEN

### KJ-UI-R13-013 31 处硬编码颜色
- 状态：OPEN（长期）；时间轴画布（`timeline.js:151-213`）为必要，`util.js:78` 与 `share.js:54` 的重复调色板可收口

### KJ-UI-R13-014 320 px 下概览/多镜头仍溢出 12 px
- 来源：本轮 320px 断言（`runs/r13/narrow_check.py`）；环境：生产 `v0.36.11`；频次：稳定
- 预期：320 px 不横向滚动；实际：`scrollWidth 332 vs clientWidth 320`
- 严重度 P3；证据等级：复现确认；证据：`runs/r13/narrow_check.py` 输出、定位到 `div.card` 宽 320 起点 x=12
- 根因：疑为卡片内子元素把卡片撑到视口宽度（未定论，不做猜测性修复）
- 状态：OPEN；验收：320 px 下 8 个路由溢出 ≤1 px

### KJ-UI-R13-015 回放页 320 px 溢出 242 px（已修未发）
- 根因：7 天日期条的最小内容宽度把整列撑宽（`.pb-side` 的 flex 子项不收缩）
- 状态：FIXED（`2f49e11`，**未发布**）；修复：`.pb/.pb-side/.pb-main/.pb-player{min-width:0}`、`.daystrip` 自身横向滚动
- 验收：实验室 `v0.36.12-dev` 上 320 px 回放页 `scrollWidth == clientWidth`（实测 OK）

## 二、继承问题的状态变化

| ID | 标题 | 上轮状态 | 本轮状态 | 说明 |
| --- | --- | --- | --- | --- |
| KJ-R12-002 | RTSP 摄像头音频从未接入（取流带 `-an`） | OPEN | OPEN | 本轮确认并让界面如实说明；实现需单独立项 |
| KJ-R12-003 | 无音频来源仍声明空 Opus 轨 | OPEN | **FIXED** | `recorder.Options.AudioFor` 按镜头来源门控；历史分段不重写 |
| KJ-R09-002 | 已删除相机留下 open 告警 | FIXED | FIXED | 生产仍留一条历史行（按红线不动） |
| KJ-R07-009 | 停录告警端到端 | FIXED | FIXED | 本轮再次用 last_video_ms 验证语义一致 |
| KJ-R07-001 | 观看者恢复 | FIXED | FIXED | 本轮未回归，无新证据 |

## 三、本轮新发现：后端 / 运维

### KJ-R13-001 `/api/preview` 出现 `404 store: not found`
- 来源：部署后生产日志；环境：生产 `v0.36.11`；窗口 15:05；频次：2 次
- 实际：`GET /api/preview?lens=… status=404 err="store: not found"`（来自本轮截图会话的 IP）
- 影响：预览图空白，不影响录像；P3；证据等级：可疑现象（未复现）
- 状态：OPEN；下一步：在相机页与回放页分别记录请求的 lens id，比对 `/api/cameras` 列表
- 验收：正常相机页不再产生 404

### KJ-R13-002 跨主机镜像 ID 不一致（**不是缺陷**）
- 现象：同一份镜像包，本地 `docker image inspect .Id` = `sha256:605309cbadab…`，生产 = `sha256:2ab7b1165880…`，镜像内二进制 sha256 完全相同
- 结论：DISPROVED（作为缺陷）——镜像 ID 跨 daemon 不能直接比对；身份以镜像内二进制哈希 + `-version` + 镜像包 sha256 为准
- 验收：报告与 runbook 不再用镜像 ID 做跨主机身份证明

## 四、被否证的旧结论 / 需要纠正的表述

| 编号 | 旧表述 | 实际 | 处理 |
| --- | --- | --- | --- |
| D1 | Round 12 截图"来自真实运行界面" | 40 张全部来自实验室 `v0.36.10-dev`，不是生产 | 本轮报告写明来源；规则改为生产截图 |
| D2 | record_gap「86 秒解除」 | 写入恢复 11:16:59 → 解除 11:18:55 是 116 秒；86 秒是「首次写入后两个健康 tick」的另一种算法 | 统一口径：检测 57 s（门限 45 + 评估 30 的名义窗口内），解除 116 s，并写清算法 |
| D3 | 「45 秒就报警」 | 45 秒门限 + 30 秒评估周期 = 45–75 秒窗口（下一轮 tick 抖动可能到 105 秒） | Release Notes 与设置页文案均已改写 |
| D4 | 「共享转码没有音频是共享路径缺陷」 | RTSP 源本身没有音轨（`-an`），实验室推流器也无音轨 | 登记为 KJ-R12-002，不再归因共享路径 |
| D5 | 「生产在跑 10 个 ffmpeg」等计数 | 探针会数到自己（Round 10 教训已修），本轮口径 `ffmpeg=3 x264=0` | 报告统一用 argv[0] 口径 |

## 五、本轮未验证 / 未执行

| 项 | 状态 | 原因 |
| --- | --- | --- |
| `go test -race` | NOT RUN | 本轮无并发改动；上一轮覆盖 |
| govulncheck | NOT RUN | 未新增依赖 |
| GitHub Actions 实际结果 | NOT RUN | 未检查 CI |
| 共享转码音频端到端 | NOT VERIFIED | 无带音轨的源 |
| PTZ 面板截图 | NOT COVERED | 生产三台相机均不支持 PTZ |
| 分享页截图 | NOT COVERED | 需新建分享令牌（写入操作），本轮只读巡检 |
| 小米账号页截图 | NOT COVERED | 只读查看，未做登录动作 |
| WCAG 2.2 完整合规 | NOT VERIFIED | 只做了触控目标与可访问名抽查 |

## 六、复现命令

```bash
# 生产基线截图（BEFORE / AFTER 同一脚本）
py -3 runs/r13/run_prodshots.py http://TARGET:8600 runs/r13/ui-production-after

# 320 / 390 横向溢出断言
py -3 runs/r13/narrow_check.py http://LAB:18740 <labpw>

# 溢出元素定位
py -3 runs/r13/overflow_probe.py http://LAB:18740 x /overview 320

# 截图包构建与校验
py -3 runs/r13/build_zip.py

# 部署守卫
py -3 runs/r13/guard.py pre  --baseline runs/r13/pre-check-03611.json --backup
py -3 runs/r13/guard.py post --expect-version v0.36.11 --baseline runs/r13/pre-check-03611.json
```

## 七、编号 → 证据索引

| 编号 | 证据文件 |
| --- | --- |
| KJ-UI-R13-001 | `ui-production-before/mobile/settings.png`、`ui-production-after/mobile/settings.png` |
| KJ-UI-R13-002 | `ui-production-before/desktop/settings-rec.png` |
| KJ-UI-R13-003 | `ui-production-before/desktop/cameras.png`、`…-after/desktop/cameras.png` |
| KJ-UI-R13-004 | `…-before/desktop/settings-about.png`、`…-after/desktop/settings-about.png` |
| KJ-UI-R13-005 | `…-before/desktop/playback.png`、`…-after/desktop/playback.png` |
| KJ-UI-R13-006 | `…-before/mobile/live-grid.png`、`ui-lab-after2/mobile/live-grid.png` |
| KJ-UI-R13-007 | `…-before/mobile/overview.png`、`…-after/mobile/overview.png`、`ui-states/mobile/more-sheet.png` |
| KJ-UI-R13-009 | `…-after/desktop/overview.png`、`…-after/mobile/overview.png` |
| KJ-UI-R13-010 | `…-after/desktop/settings-rec.png` |
| KJ-UI-R13-011 | `…-before/mobile/events.png` |
| KJ-UI-R13-014 | `runs/r13/narrow_check.py` 输出、`ui-production-after/narrow/overview.png` |
| KJ-UI-R13-015 | `runs/r13/narrow_check.py` 输出（实验室 320 回放 OK） |
| KJ-R13-001 | 生产日志 `GET /api/preview status=404 err="store: not found"`（15:05 窗口） |
| KJ-R12-002 | `runs/r12/seg_probe.py` 输出：取流命令含 `-an` |
| KJ-R12-003 | `runs/r12/audio_check.py`：分段声明 opus 轨但 0 个包 |
