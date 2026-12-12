# AUDIT-ROUND-17 — 统一问题登记册

- 本轮最终版本：**v0.36.19**（commit `2d76fba`），部署 2026-12-12 01:23:22 +0800
- 上一版本（回滚点）：v0.36.18（`6b7d33f`）
- 状态词表：OPEN / PARTIAL / CODE_FIXED / LAB_VERIFIED / RELEASED / DEPLOYED / PROD_VERIFIED / DISPROVED / BLOCKED / NOT_RUN / NOT_APPLICABLE / OBSERVING / DEFERRED
- 规则：修复 ≠ 发布 ≠ 部署 ≠ 生产验证。每条都写明环境、版本、观察窗口、实际断言与证据。

---

## 零、历史 ID 映射（不再改动）

Round 16 的报告里对 `KJ-R14-001` 的用法前后不一致。这里按历史报告的实际用法固定下来，旧报告不改写，只在报告里追加更正：

| ID | 历史含义 | 首次出现 | 现行状态 |
|---|---|---|---|
| KJ-R14-001 | 窄屏回放页面横向溢出 | R14 报告 | FIXED（v0.36.12，生产实测 0 px） |
| KJ-R14-002 | RTSP 录像时长膨胀（61 s → 107 s） | R14/R15 主报告 | FIXED（v0.36.15，原子层实测） |
| KJ-R14-003 | 跨段导出音轨只跟第一段 | R14 报告 | **OPEN**（本轮未验证） |
| KJ-UI-R14-003 | 后台播放胶囊遮挡页面 | R14 UI 报告 | FIXED（v0.36.15 移入页头） |
| KJ-R16-001 | 录像音轨按段重定基 | R16 报告 | CODE_FIXED + LAB_VERIFIED（v0.36.19 加锚点与告警，同步仍 NOT_RUN） |
| KJ-R16-002 | A/V 同步合成夹具 | R16 报告 | PARTIAL（离线 1 ms；RTSP 端无共同基准） |
| KJ-R16-017 | 0×0 时仍报“直播” | R16 报告 | RELEASED/DEPLOYED（v0.36.18 帧进度判据）；本轮未改动 |
| KJ-R16-018 | 浏览器断线恢复 E2E | R16 报告 | **NOT_RUN** |
| KJ-UI-R13-006 | 手机端五项导航与更多面板 | R13 UI 报告 | FIXED（v0.36.11） |

音频丢失（R15 的 2588→2598 包）没有独立 ID，R16 起并入 KJ-R16-001 的子项，别名 `KJ-R16-001/audio-loss`。

---

## 一、本轮新增 / 更新

### KJ-R17-001 音轨锚点判定用 5 秒猜测，延迟音频被当成另一套时钟

| 字段 | 内容 |
|---|---|
| 发现来源 | Round 16 外部复审（残留 −1475/−1767 ms 偏移无法解释） |
| 环境 | LAB，v0.36.19-dev；代码路径 `internal/recorder/recorder.go` |
| 观察窗口 | 2026-12-12 01:03–01:11 +0800 |
| 频次 | 每次音频晚到 >5 s 的段都会触发 |
| 预期 | 同一采集链路的音视频共用主机到达时钟；只有当音频从 0 编号时才判为异物时钟 |
| 实际 | `clockWindowUS = 5 s`，队列/解码延迟超过 5 s 就会被判成独立时钟，整段音轨从 0 重新开始，偏移被隐藏 |
| 业务影响 | 回放音画不同步，且偏移不体现在任何日志里 |
| 严重度 | P2 |
| 证据等级 | 源码确认 + 单测 |
| 根因 | 用“延迟大小”代替“时钟域”判断 |
| 修复 | `clockWindowUS` → 30 s；新增 `aAnchorUS`/`aAnchorKnown`；段结束按事实记录 WARN/INFO（`offset_ms`），不修正、不掩盖 |
| 状态 | CODE_FIXED / LAB_VERIFIED（`20da57b`，v0.36.19 已发布并部署） |
| 验收 | 单测：晚 8 s 仍判定共享时钟并落到 384960 ticks；音频从 0 起判定未知。生产观察锚点日志字段出现 |
| 残留 | 端到端同步仍 NOT_RUN（见 KJ-R16-002） |

### KJ-UI-R17-001 相机页设备卡片过大，手机要滚 3,579 px

| 字段 | 内容 |
|---|---|
| 发现来源 | Round 16 外部复审 + 生产 BEFORE 截图 |
| 环境 | 生产 v0.36.18（BEFORE）、v0.36.19（AFTER）；LAB v0.36.19-dev |
| 观察窗口 | BEFORE 2026-12-12 01:11–01:19；AFTER 01:24–01:27；LAB 01:03–01:09 |
| 预期 | 默认列表回答“哪台设备、连没连、几路在录”，配置进详情 |
| 实际 | 一台单镜头设备占满整行；手机上设备标识、检测、录像、画质、累计帧混在一起 |
| 业务影响 | 高频任务（看状态、进详情）需要长距离滚动 |
| 严重度 | P2 |
| 证据 | `production/after/desktop/cameras.png`（1440×900）、`production/after/mobile/cameras.png`（390×844）、`interaction-states/mobile-camera-detail.png`；LAB 折叠 844 px、行高 122 px、溢出 0 |
| 修复 | `c87df51`：紧凑设备行 + 按需详情 + 每路录像健康标签 + 懒加载缩略图 |
| 状态 | RELEASED / DEPLOYED |
| 验收 | 折叠态镜头开关不可见（`vis_check.py` 真实可见性）、横向溢出 0、详情展开后所有既有配置项仍可用 |
| 残留 | 设备增删改的**真实操作**未在 LAB 走一遍（只读生产、写入未测），登记为下一轮 |

### KJ-UI-R17-002 实时页常驻技术计数

| 字段 | 内容 |
|---|---|
| 发现来源 | Round 16 复审（“技术计数常驻”） |
| 环境 | 生产 v0.36.18 → v0.36.19 |
| 预期 | 默认只显示业务状态；订阅/字节/丢帧/协议按需展开 |
| 实际 | 每个格子常驻 `0×0 · 0.0 MB 已接收` 一类文字 |
| 严重度 | P2 |
| 修复 | `c87df51`：`#lvDiag` 开关 + `localStorage` 记忆，关闭时清空两个字段 |
| 状态 | RELEASED / DEPLOYED |
| 证据 | LAB `desktop-live-diag-off/on.png`；生产 `production/after/desktop/live-grid.png` |
| 残留 | 直播徽标判定本轮未改，四个格子是否同时在播仍按实际状态呈现，未下新结论 |

### KJ-UI-R17-003 多镜头只能从一级导航进入，回放页无入口

| 字段 | 内容 |
|---|---|
| 发现来源 | Round 16 复审（“回放与多镜头割裂”） |
| 预期 | 回放页内即可切换单镜头/多镜头，深链接与书签不变 |
| 实际 | 多镜头是独立一级入口，手机需回到底部导航 |
| 严重度 | P2 |
| 修复 | `c87df51`：两页各一个分段控件，`#/playback?day=` ↔ `#/sync?day=` |
| 状态 | RELEASED / DEPLOYED |
| 证据 | LAB `mobile-playback-mode-single/multi.png`（双向跳转带 day 参数）；生产 `interaction-states/mobile-playback-multi.png` |
| 残留 | 顶部一级入口未删除（按计划先立后破），下一轮视使用情况再定 |

### KJ-R17-002 覆盖率尾部被当成停录（工具口径）

| 字段 | 内容 |
|---|---|
| 发现来源 | Round 16 复审（125–126 s 尾部、291 个空洞） |
| 环境 | 生产 DB 快照 `2026-12-11T17:02:31Z` |
| 预期 | 数据库副本缺最后一段是索引机制，不是停录；开放段要能被证明 |
| 实际 | 旧工具把尾部算成空洞；三个镜头汇总数字相同，无法逐镜头核对 |
| 严重度 | P2（影响判断，不影响录像） |
| 修复 | `12c609a`（R16）+ 本轮逐镜头计算；新增 `TestStoppedTailIsLabelledButNeverCountedAsCovered`、`TestOpenSegmentKeepsTheTailProvisional` |
| 状态 | LAB_VERIFIED / PROD_VERIFIED（只读） |
| 证据 | 24 h 每镜头 99.42/99.42/99.43 %，短空洞 184/185/185 个合计 18.80–22.20 s，部署重启 9–10 个，索引滞后 274.57–279.87 s；开放段 6 s 内增长 134,918 / 81,144 / 42,467 B |
| 残留 | 短空洞全部归为“分片边界取整”仍属推断（未逐段比对文件首尾时间戳），下一轮可抽样 20 段核实 |

### KJ-R17-003 预览接口真实状态此前未被请求过

| 字段 | 内容 |
|---|---|
| 发现来源 | Round 16 复审（`preview_any=0`） |
| 环境 | LAB + 生产 v0.36.19 |
| 观察窗口 | 生产 2026-12-12 01:2x +0800（6 个镜头） |
| 预期 | 有画面 200、暂无画面 503 + `Retry-After` + `preview_not_ready`、不存在 404、无令牌 401 |
| 实际 | 生产实测与预期一致（录制中 3 路 200 `image/jpeg`；空闲 3 路 503；无令牌 401；不存在 404） |
| 严重度 | —（验证项） |
| 状态 | **PROD_VERIFIED** |
| 证据 | `runs/r17/prod-preview.json`、`runs/r17/preview-http.json`（LAB 含 503→200 过渡） |
| 残留 | 前端退避与 Abort 的浏览器侧行为未单独截图，随 §十二 的 NOT_RUN 一并处理 |

### KJ-R17-004 孤儿告警历史行核对

| 字段 | 内容 |
|---|---|
| 发现来源 | Round 16 复审（“自动收敛是否影响历史”） |
| 环境 | 生产 DB 快照 |
| 预期 | 已删除设备的 OPEN 告警由正常生命周期收敛，历史保留 |
| 实际 | `camera_offline` 17 条（16 恢复 + 1 条 OPEN，subject 已删除），`record_gap` 37 条全部恢复；本轮未改动任何告警行 |
| 状态 | OBSERVING（等下一次真实删除设备时验证自动收敛路径） |
| 残留 | 并发删除/ID 复用/查询失败三种边界仍未测 |

### KJ-R17-005 CI 仍为账户级禁用

| 字段 | 内容 |
|---|---|
| 环境 | GitHub `lebond2021/kanjia` |
| 观察窗口 | 2026-12-12 12:3x +0800 单次确认 |
| 证据 | `actions/runs` total_count 0；三个 workflow 均 active；`actions/permissions` → `{"enabled":true,"allowed_actions":"all"}`；Round 16 的 `gh workflow run ci --ref main` → `HTTP 422: Actions has been disabled for this user.` |
| 状态 | **BLOCKED** |
| 说明 | 可能是平台侧控制状态，普通设置无法自行恢复；不猜原因、不换账号绕过、不重复触发 |
| 下一步 | 所有者向 GitHub Support 提交工单（文本见主报告 §九），恢复后对 `2d76fba` 触发并记录 run URL |

---

## 二、继承的历史问题（仍在册）

| ID | 标题 | 状态 | 本轮动作 |
|---|---|---|---|
| KJ-R16-001 | 录像音轨按段重定基 | CODE_FIXED / LAB_VERIFIED | 加锚点判定与告警（KJ-R17-001） |
| KJ-R16-002 | A/V 同步合成夹具 | PARTIAL | 离线 1 ms 保持；RTSP 端无共同基准，端到端 NOT_RUN |
| KJ-R16-004 | 预览 425 → 503 | PROD_VERIFIED | 真实请求补齐（KJ-R17-003） |
| KJ-R16-017 | 直播徽标误报 | RELEASED/DEPLOYED | 未改动 |
| KJ-R16-018 | 浏览器断线恢复 | NOT_RUN | 未做 |
| KJ-R15-001 | 播放会话被 15 s 上限回收 | OBSERVING | 未改动；本轮未出现新的用户侧投诉 |
| KJ-R14-003 | 跨段导出音轨只跟第一段 | OPEN | 未验证 |
| KJ-R13-001 | `/api/preview` 404 语义 | FIXED（v0.36.15/16） | 已并入 KJ-R16-004 |
| KJ-R09-002 | 孤儿离线告警进当前摘要 | FIXED（v0.36.16） | 见 KJ-R17-004 |
| KJ-R07-009 | record_gap 误报（45 s 门限 vs 105 s 窗口） | FIXED | 未回退 |
| KJ-R07-001 | HEVC 首帧解码 | FIXED | 未回退 |
| 共享转码 | 默认关闭、门禁未完成 | DEFERRED | 未启用 |
| 主辅码流 | 未实现 | DEFERRED | 未实现（P2，本轮未排到） |
| AI 队列 | 推理积压观测 | OBSERVING | 无新增证据 |
| LastSegmentEnd | 语义未定 | DEFERRED | 无证据前不改 |

---

## 三、证据等级分布（本轮）

| 等级 | 条目 |
|---|---|
| 生产确认 | KJ-R17-003（预览四态）、KJ-R17-002（覆盖与开放段） |
| 复现确认 | KJ-R17-001（单测复现） |
| 源码确认 | KJ-UI-R17-001/002/003（改动本身） |
| 未验证 | KJ-R16-002 端到端、KJ-R14-003、KJ-R16-018 |

---

## 四、本轮修正的旧结论

| # | 旧结论 | 修正 |
|---|---|---|
| C1 | Round 16 称三镜头覆盖数字相同 | 逐镜头计算后为 57,263.4 / 57,266.4 / 57,273.8 s，空洞构成也不同 |
| C2 | Round 16 把 +614/−313 ms 并列当作 A/V 偏移 | 那是两次不同连接的轨道起点差，不能相减 |
| C3 | Round 16 把 KJ-R16-001 残留偏移归因给源 | 归因不成立，改为只记录实测值 |
| C4 | Round 16 将米家 A/V 同步标为 N/A | 改为 NOT_RUN |
| C5 | Round 16 清理段写保留 `.17/.16` | 实际保留 `.18 + .17`，已核实 |
| C6 | Round 16 ZIP 索引 18 张尺寸错误 | 本轮尺寸从 PNG 读，DPR 取浏览器值 |
| C7 | Round 16 工单文本“所有仓库都失败” | 删除该表述 |

---

## 五、ID → 证据索引

| ID | 证据路径 |
|---|---|
| KJ-R17-001 | `internal/recorder/audio_anchor_test.go`；`runs/r17/` 门禁输出 |
| KJ-R17-002 | `runs/r17/coverage-24h.json`、`coverage-v03618.json`、`runs/r17/open_seg.sh` |
| KJ-R17-003 | `runs/r17/preview-http.json`、`runs/r17/prod-preview.json` |
| KJ-R17-004 | 生产 DB 快照告警表（只读） |
| KJ-R17-005 | 主报告 §9.1 的 gh 命令与输出 |
| KJ-UI-R17-001/002/003 | 交付 ZIP：`production/after/**`、`interaction-states/**`、`laboratory/**` |
