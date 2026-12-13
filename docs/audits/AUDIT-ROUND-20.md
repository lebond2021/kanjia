# 统一问题登记册 — Round 20

本册沿用历史 ID，不重编号。状态取值：OPEN / INVESTIGATING / CODE_FIXED / LAB_VERIFIED / RELEASED / DEPLOYED / PROD_VERIFIED / FIXED / OBSERVING / DEFERRED / DISPROVED / BLOCKED / NOT_RUN。

## 零、ID 对照（防再错）

| 曾用错 | 正确含义 | 本轮动作 |
|---|---|---|
| `KJ-R15-001` 被 R17 索引当作「覆盖尾部」 | 历史上是「观看者回收」 | 覆盖尾部改用 `KJ-R19-003`（见下），R17 索引已注明 |
| `KJ-UI-R13-006` 被 R17 索引当作「更多菜单」 | 历史上是「相机预览/巨型卡片」 | 更多菜单改用 `KJ-UI-R17-004`，本轮索引保留历史 ID 并在寄存器里写清含义 |
| `KJ-R18-001` | 纯视频 RTSP 被 Theora 塞进 Opus 管道 | 保持，Round 19 已修并验收 |
| `KJ-R18-004` | 备份轮转删掉全部自动备份 | 保持，工具已重写并回归 |
| `KJ-R09-002` | 已删除相机的 `camera_offline` 告警长期未关 | 保持关闭（`subject_deleted`），不重开 |

## 一、本轮新增

### KJ-R20-001 — 容器在 09:25 自行重启，看起来像崩溃

- 来源：主动巡检；环境：生产 v0.36.21；窗口：2026-12-13 09:25 +0800
- 频次：一次（`restarts=1`）
- 预期：刷新令牌不应让服务不可用
- 实际：`09:25:18.935 xiaomi: access token refreshed` → `09:25:19.774 restarting to apply changes reason="scheduled refresh"` → `09:25:21.391 msg=starting`，约 2 秒不可用，正在写的那一段被中断
- 业务影响：短时不可用；实时会话中断；运维看到重启计数会误判为崩溃
- 严重度：P2；证据等级：源码推断 + 生产确认
- 根因：`internal/runtime/token.go:232` `restartSoon`，由 `tokenLoop`（280 行）在令牌变化时调用；228 行注释说明原地重初始化 MIoT 库会 SIGSEGV（CS2 线程活过重新握手），所以退出 0 交给 Docker `unless-stopped` 拉起
- 状态：DEFERRED（原因未暴露给使用者、空窗未测量、能否避免未评估）
- 建议：把 `reason` 写进 health/状态页与日志级别说明；用一次计划内重启测量真实空窗；评估令牌刷新能否不重启
- 验收：状态页能看到「最近一次重启原因=令牌刷新」，并有实测空窗数字

### KJ-R20-002 — Round 19 交付包里有真实监控画面（隐私回归）

- 来源：外部复审 + 自查；环境：`runs/r19/ui-production-after/interaction-states/`
- 预期：交付包内所有画面区域不透明遮罩
- 实际：`desktop-live-6.png`、`desktop-live-6-full.png`、`desktop-live-6-again.png`、`desktop-live-page2.png`、`desktop-live-picker.png` 由 `prod_wall.py` 采集，该脚本从不脱敏，图中有真实画面与设备名
- 业务影响：原包不可分发；已发布过一次（交付链接），需撤回并给更正包
- 严重度：P0；证据等级：生产确认
- 根因：脱敏是「采集脚本自己实现」的，绕开管线的采集脚本没有脱敏；`prod_wall.py` 只用于取证，却被直接放进交付目录
- 状态：FIXED（更正包 `KANJIA-UI-ROUND-19-CORRECTED.zip` 20,073,457 B，171 收录 / 5 排除）
- 建议：交付只允许来自统一后处理器；取证脚本产物不得进入交付目录
- 验收：更正包 CRC/PNG/索引全通过，且排除项写进 `excluded.json`

### KJ-R20-003 — 标签从原图回贴会把真实画面带回截图

- 来源：本轮重写脱敏时自查；环境：R18/R19 的 `paint()`
- 预期：遮罩后只剩不透明底色与可公开的文字
- 实际：旧实现把标签矩形从原图裁剪回贴，标签周围像素仍是真实画面（半透明文字更明显）
- 严重度：P1；证据等级：源码确认
- 状态：FIXED（`scripts/tools/mask_shots.py` 不再回贴；标签在遮罩上重绘或只写进索引，`labels_suppressed` 明确记录）
- 验收：50/53 行逐点校验 0 失败；`noop` 行明确标注「无可遮罩画面」

### KJ-UI-R19-002 — 实时墙饿死页面自己的接口（状态推进）

- 证据：见 `ROUND-20-REPORT.md` §五；生产 v0.36.21 上页内请求 3/3 在 60 s 上限 `AbortError`，关墙 7.7 ms
- 修复：`d971b18` 有界降级（同页 ≤4 路、其余「等待资源」、离开页面断开）
- 状态：FIXED / RELEASED / DEPLOYED / **PROD_VERIFIED（作为降级）**；**六路并发仍 NOT_RUN**
- 说明：不得把「页面恢复可用」写成「六路并发达成」

### KJ-R19-003 — 覆盖分析把「快照尾部」当成停录

- 来源：Round 19 复审；环境：`cmd/kjcover`
- 实际：24 h 窗口的 37–48 s 尾部是正在写的段，不是停录；`index_lag` 只是标签，不能计入已覆盖
- 状态：FIXED（`TestStoppedTailIsLabelledButNeverCountedAsCovered`、`TestOpenSegmentKeepsTheTailProvisional`）
- 残余：`1.2×maxDur` 与 ±90 s 两个启发式仍不能排除真实停录，需要按镜头逐段区间复核（本轮未做，NOT_RUN）

### KJ-UI-R17-004 — 手机「更多」菜单入口

- 状态：FIXED（R17 已并入底部导航），索引沿用历史 ID `KJ-UI-R13-006` 时需注明含义不同

## 二、继承状态表

| ID | 标题 | 状态 | 本轮变化 |
|---|---|---|---|
| KJ-R18-001 | 纯视频 RTSP 黑屏 | RELEASED / DEPLOYED / PROD_VERIFIED | 无（生产无 RTSP 设备，LAB 已验） |
| KJ-R18-004 | 备份轮转删光 | CODE_FIXED / LAB_VERIFIED | 生产 dry run `nothing to delete`，3 份全保留 |
| KJ-R09-002 | 已删除相机的离线告警 | DISPROVED-as-open / FIXED | `id=16` 仍为 `subject_deleted`，不重开 |
| KJ-R19-001 | 6 格只有 5 路在播 | PARTIAL | 现为 4 播 2 等待（预算 4），第 6 路设备离线 |
| KJ-UI-R19-001 | 实时墙可扩展布局 | RELEASED / DEPLOYED / PROD_VERIFIED | 无 |
| KJ-R14-001 | 回放窄屏溢出 | FIXED | 无 |
| KJ-R14-003 | 导出丢第二音轨 | OPEN | 本轮 NOT_RUN |
| KJ-R16-001 | 音频重定基 | RELEASED | 端到端同步仍 NOT_RUN |
| KJ-R16-018 | 浏览器恢复 E2E | NOT_RUN | 本轮未跑 |

## 三、对历史报告的更正（追加，不改原文）

1. R19 报告称「6 格 5 路在播」是产品能力，实际是「5 路可看、同页 4 路」；第 6 路是真实离线设备。本轮报告已改正。
2. R19 报告把 `interaction-states` 计入交付证据，未发现其中 5 张未脱敏；本轮补记并出更正包。
3. R19 的 `.21` 镜像 ID 写成 config 摘要 `a0a1595a…`，与清理报告用的运行 `.Image` `ef4a8e9d…` 不一致；本轮按「manifest 摘要 vs config 摘要」区分记录。
4. R19 备份一节写「保留两份」，实际三份都被用途保护留下；本轮改为如实记录「三份，均 pre-upgrade」。

## 四、NOT_RUN / BLOCKED（不得当作 PASS）

- 六路同时播放、9/16 真实并发：NOT_RUN（缺多路传输）
- RTSP 音画同步 B/C/D 层：NOT_RUN
- 浏览器导出取消、混合音轨、共享转码门禁、主辅码流原型：NOT_RUN
- 无障碍扫描：NOT_RUN
- GitHub Actions：BLOCKED（`HTTP 422`，账户级）
