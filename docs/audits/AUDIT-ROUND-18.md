# AUDIT-ROUND-18 — 统一问题登记册

- 轮次：Round 18
- 观察窗口：2026-12-12 22:30 – 2026-12-13 00:0x（Asia/Shanghai）
- 生产版本：观察期 v0.36.19（`2d76fba`）→ 部署后 v0.36.20（`278c92e`）
- 证据等级用语：生产确认 / 复现确认 / 源码推断 / 可疑现象 / 未验证

## 零、历史 ID 映射更正（先改映射，再登记新问题）

Round 17 的截图索引里有两处 ID 挂错，本轮按历史登记册更正，不改动旧报告：

| 位置 | R17 用的 ID | 历史含义 | 正确 ID |
|---|---|---|---|
| 覆盖尾部/`index_lag` | `KJ-R15-001` | 观看者 15 秒停流界限（OBSERVING） | **`KJ-R16-006`**（kjcover 把快照之后算成停录） |
| 移动端「更多」菜单 | `KJ-UI-R13-006` | 手机实时页 `0×0` 徽标与底栏重叠 | **`KJ-UI-R13-007`**（手机总览 + 更多菜单） |

同时确认历史沿用关系不变：`KJ-R14-001` 窄屏回放溢出、`KJ-R14-002` 时长膨胀、`KJ-R14-003` 跨段导出音轨、`KJ-UI-R14-003` 后台播放胶囊、`KJ-R16-001` 音轨重定基、`KJ-R16-002` 夹具接入偏移、`KJ-R16-017` 实时徽标、`KJ-R16-018` 浏览器恢复 E2E、`KJ-R09-002` 孤儿离线告警。

## 一、本轮新登记

| ID | 标题 | 严重度 | 环境 | 证据等级 | 状态 |
|---|---|---|---|---|---|
| KJ-R18-001 | 无音轨的 RTSP 源被当成有 opus 音轨，ffmpeg 解析失败，实时预览无画面 | P1 | LAB | 复现确认（三次独立运行） | **OPEN** |
| KJ-R18-002 | 米家取流侧断连/重连在 21 h 内 556+113+112 条，需长期观察 | P2 | 生产 | 生产确认 | **OBSERVING** |
| KJ-R18-003 | 生产告警 `alert raised` 1 条需与数据库告警行对齐 | P2 | 生产 | 可疑现象 | **OPEN**（待对账） |
| KJ-UI-R18-002 | 相机列表对同一路镜头给出两个录像结论 | P1（状态） | 生产 + LAB | 生产确认 | **RELEASED / DEPLOYED**（生产复验待 AFTER 截图） |
| KJ-UI-R18-003 | 截图脱敏从未生效：伪元素不会在 `<video>`/`<img>` 内渲染 | **P0（隐私）** | 本地 + 生产 | 复现确认 | **FIXED / 已在生产探针验证** |
| KJ-UI-R18-004 | `settings-share` 截图空白（路由未稳定就截） | P2（证据） | 本地 | 复现确认 | **CODE_FIXED**（`wait_ready` 断言） |
| KJ-UI-R18-005 | 回放页日期 12/12 而 OSD 显示 12/11 23:59:09（跨零点） | P2（UI） | 生产 | 可疑现象 | **NOT_RUN** |
| KJ-R18-004 | 备份轮转脚本误删全部自动备份（已重建一份并校验） | P1（运维） | 生产 | 生产确认 | **FIXED**（备份已重建、规则已写进清理文档） |

### KJ-R18-001 — 视频-only RTSP 源在实时预览无画面（P1，OPEN）
- 现象：`medialab.py` 的 `kj-pub1` 只推 `testsrc2`（命令行无音频输入），应用却打印 `rtsp: audio present … codec=opus rate=48000` 与 `live: session start … audio=true`，随后 `[opus] Error parsing the packet header` 反复出现、`live: ffmpeg output reason=client err="signal: killed"`；浏览器 12 s 内 `videoWidth 0 / readyState 0`。
- 影响：实时预览完全不可用；连带使浏览器恢复 E2E、导出取消、共享转码门禁、主辅码流原型四项无法验收。
- 假设（未验证）：SDP 里没有 `m=audio`，但探测/封装层仍按「有音轨」构造 ffmpeg 参数，Opus 解析器读到视频包。
- 验收标准：视频-only RTSP 源 5 s 内出首帧；日志不出现 opus 解析错误；有音轨的源行为不变。
- 证据：`runs/r18/live_probe.py`、`runs/lab/` 容器日志。

### KJ-UI-R18-003 — 截图脱敏从未生效（P0 隐私，FIXED）
- 根因：`.kj-mask::after` 伪元素不会在替换元素（`<video>`/`<img>`）内部渲染，覆盖层根本不存在；R17 交付包因此含可辨识画面。
- 修复：改为在**已保存的 PNG** 上用 PIL 涂遮罩（文档坐标矩形 + 标签矩形回贴），并做采样校验（每通道差 ≤2）。
- 验证：生产探针 cameras 5 个 `img`、live 4 个 `video`、mobile 3 个矩形，`verify.ok=true`、`spread=0`。
- 后续：R17 包标记为**不可分发**，另出纠正包（`redaction_reprocessed_at`，不伪装成新采集）。

### KJ-UI-R18-002 — 相机列表两个录像结论（RELEASED / DEPLOYED）
- 根因：摘要按 `record=1` 计数，标签按 `last_video_ms` 新鲜度，二者都被写成「在录像」。
- 修复：摘要改「N 路已开启录像（M 路正在写入）」；标签细分 已停用/未开录像/状态未知/已开启·未写入/正在写入/停写 <ago>；健康接口失败显示「状态未知」。
- 证据：`5ebe35e`；LAB 与生产 AFTER 截图。

### KJ-R09-002（历史，重新打开）— 孤儿离线告警仍在
- 现象：报告口径 `camera_offline` 17 条 = 16 已恢复 + **1 条 OPEN，其 subject 相机已被删除**。R16 加了 `sweepOrphanAlerts`，但这条仍在。
- 可能原因（未验证）：该告警在 sweep 之后才产生；或 sweep 只在启动时跑一次；或 subject 类型判定不匹配。
- 状态：**OPEN（重新打开，INVESTIGATING）**。验收：生产上该行被正常 resolve，`resolved_note` 写明 `subject_deleted`，历史保留。

## 二、继承问题状态表（本轮未解决的仍在）

| ID | 标题 | 状态 |
|---|---|---|
| KJ-R16-001 | 音轨逐段重定基 | RELEASED / DEPLOYED；**B 层验收本轮 PASS**（59,880 vs 59,960 ms） |
| KJ-R16-002 | 同步夹具经 RTSP 一跳带 41–578 ms 接入偏移 | OPEN（本轮未再测） |
| KJ-R16-006 | kjcover 把快照之后算成停录 | CODE_FIXED；本轮 24 h 归因 99.4 %，空洞全部为部署或尾部 |
| KJ-R16-012 / KJ-R14-003 | 跨段导出音轨取决于第一段 | OPEN |
| KJ-R16-013 | 共享转码默认关闭、门禁未验证 | OPEN（默认关） |
| KJ-R16-014 | 主辅码流原型 | DEFERRED → 本轮 BLOCKED（KJ-R18-001） |
| KJ-R16-016 / KJ-R15-001 | 后台标签页被 15 秒界限收掉 | OBSERVING（本轮 `viewer stalled` 0） |
| KJ-R16-018 | 浏览器恢复 E2E | NOT_RUN → **BLOCKED**（KJ-R18-001） |
| KJ-R16-017 | 实时徽标 | PROD_VERIFIED（本轮未回归） |
| KJ-R16-003/004/005 | 预览语义 | PROD_VERIFIED；本轮再次实测 200/503/404/401 |
| KJ-UI-R13-007 | 手机更多菜单 | 已修；本轮 R17 索引 ID 挂错已更正 |

## 三、对 Round 17 报告的更正（追加，不改旧文）

1. **截图隐私**：R17 交付包中相机/实时/总览/回放多张含可辨识画面，脱敏方法本身不成立（KJ-UI-R18-003）。原包不可分发。
2. **覆盖口径**：R17 的 24 h「99.4 %」是**索引覆盖率**，不是可用录像率；且窗口内有 8 h 属于未知（快照之后）。本轮把空洞全部归因（部署重启 / 尾部 index_lag），并给出 open 分段增长证据。
3. **尾部证明时点**：R17 的 6 s 采样晚于快照 6 分 01 秒，不能直接证明快照时刻的尾部；本轮如实写明这是「同一路镜头同一时段仍在写」的证据，而不是快照瞬间的快照级证明。
4. **清理数字**：R17 目录差值与逐项清单差 42,555 B（1,101,424,883 / 1,101,461,438 / 1,101,467,193），属于同一轮内多次统计口径不同，本轮起统一以「同一时刻、同一工具、同一路径」为准。
5. **回滚镜像验证**：`-version` 只能证明二进制能跑，不能证明能对外服务；本轮把「回滚可用」限定为「镜像存在 + 版本字符串正确 + 二进制哈希匹配」，不声称服务级回滚演练。
6. **孤儿告警**：R16 声称已 sweep，R17 报告仍显示 1 条 OPEN——本轮重新打开 KJ-R09-002。

## 四、本轮 NOT_RUN / BLOCKED 清单

| 项 | 状态 | 原因 |
|---|---|---|
| RTSP 端到端音画同步（C/D 层） | NOT_RUN | 传输层时钟映射未验 |
| 浏览器恢复 E2E | BLOCKED | KJ-R18-001 |
| 导出浏览器取消 / 混合音轨 | NOT_RUN | KJ-R18-001 |
| 共享转码视频-only 门禁 | BLOCKED | KJ-R18-001 |
| 主辅码流最小原型 | BLOCKED | KJ-R18-001 |
| 相机增删改 LAB 回归 | NOT_RUN | 时间被 KJ-R18-001 占用 |
| axe 无障碍 | NOT_RUN | 同上 |
| govulncheck | NOT_RUN | 无依赖/工具链变更，按 30 天周期 |
| 真实 GitHub Actions | BLOCKED | HTTP 422，账号级 |

## 五、ID → 证据索引

| ID | 证据 |
|---|---|
| KJ-R18-001 | `runs/r18/live_probe.py` 输出、`docker logs kj-nvr` 片段 |
| KJ-R18-002 | `runs/r18/prod-before.txt`（WARN 846 分组） |
| KJ-R18-003 | `runs/r18/prod-before.txt`（`alert raised` 1） |
| KJ-UI-R18-002 | `5ebe35e`、`runs/r18/ui-production-*/desktop/cameras.png` |
| KJ-UI-R18-003 | `runs/r18/probe/*`（mask verify）、`runs/r18/shots18.py` |
| KJ-UI-R18-004 | `runs/r18/shots18.py` 的 `wait_ready` 断言字段 |
| KJ-UI-R18-005 | `runs/r17/ui-production-after/mobile/playback.png`（OSD 23:59:09） |
| KJ-R16-001 | `runs/r18/blayer/`、`internal/recorder/blayer_test.go` |
| KJ-R16-006 | `runs/r17/coverage-24h.json`、`runs/r17/open_seg.sh` |
| KJ-R09-002 | 生产 `alerts` 表 id=16（只读） |
