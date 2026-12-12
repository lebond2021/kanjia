# 统一问题登记册 — Round 19

规则：ID 一旦分配不再改动；状态取 `OPEN / PARTIAL / CODE_FIXED / LAB_VERIFIED / RELEASED / DEPLOYED / PROD_VERIFIED / DISPROVED / BLOCKED / NOT_RUN / NOT_APPLICABLE / OBSERVING / DEFERRED`。**代码修好不等于发布，发布不等于部署，部署不等于生产验收**；每一项都要写清环境、版本、窗口与真实断言。

## 零、ID 映射更正（只更正，不重新编号）

| ID | 历史含义（R14–R17 主报告用法） | 说明 |
|---|---|---|
| `KJ-R14-001` | 回放页窄屏横向溢出 | 与录像时间轴无关 |
| `KJ-R14-002` | RTSP 录像时长膨胀（61 s 变 106 s） | R15 起由 `internal/recorder` 修复 |
| `KJ-R14-003` | 跨分片导出音频跟随首片 | 至今 OPEN |
| `KJ-UI-R14-003` | 后台播放浮条遮挡内容 | R15 移入页头 |
| `KJ-R16-001` | 音频被独立重基（每片偏移 1.3–2.5 s） | R17 改为锚定视频原点 |
| `KJ-R16-002` | 同步测试夹具 | 离线 1 ms |
| `KJ-R16-017` | 直播徽标说谎 | R18 用帧推进修正 |
| `KJ-R16-018` | 浏览器恢复 E2E | 至今 NOT_RUN |
| `KJ-R15-001` | 观看者被 15 s 上限回收（服务端超时） | **不是**录像覆盖问题；R17 索引曾误用此 ID 标注覆盖尾部，本轮更正 |
| `KJ-UI-R13-006` | 相机卡片过大 / 预览占满 | R17 索引曾误用它标注"更多"菜单，本轮更正 |
| `KJ-R09-002` | 已删除设备的离线告警未关闭 | 本轮用真实数据确认已关闭 |

R18 报告中"总览里的离线告警来自已删除相机"的结论是错的：告警 16 已 `resolved_note='subject_deleted'`，当前可见的是**真实离线设备** `27cb7f857b8750e1`（告警 55，count 863）。

## 一、本轮新增

### KJ-R18-001 — 没有音轨的 RTSP 源完全不出画面

| 字段 | 内容 |
|---|---|
| 发现来源 | R18 实验室浏览器恢复测试（`runs/r18/live_probe.py`） |
| 环境 | LAB，`kanjia:v0.36.19`/`v0.36.20`，两路纯视频 RTSP 合成源 |
| 观察窗口 | 2026-12-12 22:5x–23:0x +0800，三次独立复现，每次 12 s |
| 频次 | 100 %（纯视频源） |
| 预期 | 没有音轨的源照常出画面 |
| 实际 | `videoWidth 0 / readyState 0` 持续；日志 `rtsp: audio present … codec=opus`、`live: session start … audio=true`，随后 `[opus] Error parsing the packet header` 刷屏并 `signal: killed` |
| 业务影响 | 所有纯视频 RTSP 摄像头无法实时观看 |
| 严重度 | P1 |
| 证据等级 | 复现确认（LAB）+ 真实命令对照 |
| 根因 | `-map 0:a:0?` 只表示音频可选；只要存在 `-f ogg pipe:3`，ffmpeg 会按默认流选择把**视频**编码成 theora 写入该管道，应用当 Opus 解析，会话在首帧前退出 |
| 修复 | `internal/source/rtspsource/rtspsource.go`：`ffmpegArgs(codec, hasAudio)`，无音轨直接 `-an`；音频输出加 `-vn`；探测失败但编码已知时保留音频请求并记日志 |
| 验收 | 无音轨源：`readyState 4`、10 s 帧增量 243/240；有音轨源：仍产出 Opus 音轨 |
| 状态 | **CODE_FIXED / LAB_VERIFIED / RELEASED / DEPLOYED**；生产侧无 RTSP 设备，不做生产 RTSP 验收 |

### KJ-R18-004 — 备份轮转删除全部自动备份

| 字段 | 内容 |
|---|---|
| 发现来源 | R18 清理阶段，清理脚本执行后备份目录为空 |
| 环境 | 生产 `/vol5/1000/kanjia/backups` |
| 观察窗口 | 2026-12-12 23:5x +0800 |
| 频次 | 1 次（脚本每次执行必然发生） |
| 预期 | 保留最近两份 |
| 实际 | 三份全部删除；已用 `VACUUM INTO` 紧急重建一份 |
| 业务影响 | 升级前还原点丢失（`kanjia-20261212-234354.db` 已确认无授权副本，记为不可用） |
| 严重度 | P0（数据安全） |
| 证据等级 | 生产确认 |
| 根因 | `case " $KEEP " in *" $f "*)` 用空格匹配换行分隔的 `KEEP`，永不命中；另有通配删除 `rm -f /tmp/v0362*.tar.gz` |
| 修复 | 旧脚本就地退役（`exit 1` 存根保留证据）；新增 `scripts/tools/rotate_backups.py`（dry-run 默认、动态保护集、逐条删除、删前删后双校验、创建原子落位）+ 18 个回归用例 |
| 验收 | 18 用例全通过，含原始事故输入；生产 dry-run 报 2 份全保护、无删除；一次真实创建成功并写入 `index.json` |
| 状态 | **CODE_FIXED / LAB_VERIFIED**；生产执行了 dry-run 与创建，未做"删空再恢复"式验证（明令禁止） |

### KJ-UI-R19-001 — 实时画面只能放 4 路，且用「4/6」混报

| 字段 | 内容 |
|---|---|
| 发现来源 | 所有者产品要求 + R18 生产截图（`4/6`） |
| 环境 | 生产 v0.36.20（5 设备 / 6 逻辑镜头，3 路录像） |
| 预期 | 每个启用的逻辑镜头都可被选中观看，与录像/计划/事件/AI 开关无关；布局随镜头数扩展 |
| 实际 | 固定 1/2/4 布局，`4/6` 既不是选中数也不是槽位数 |
| 业务影响 | 6 路镜头无法一屏看全；两路无法观看 |
| 严重度 | P1（产品能力） |
| 证据等级 | 生产确认 + LAB 复现 |
| 修复 | `live.js` + `app.css`：自动布局 1/2/4/6/9/16、手动指定、分页、按相机分组的镜头选择器、`只看正在录像` 过滤、选择与布局持久化（丢弃失效 id）、工具条改说「N 路已选 · 本页 M 路」 |
| 验收 | LAB：六镜头布局全对、6/6 真实播放、分页无重复遗漏、手机 overflow 0；生产：6 槽位 5 路在播（第 6 路真实离线）、选择器 6 行 5 组、分页 2 页 |
| 状态 | **CODE_FIXED / LAB_VERIFIED / RELEASED / DEPLOYED / PROD_VERIFIED（5/6）** |

### KJ-UI-R19-002 — 六路播放时页面自身接口请求排队

| 字段 | 内容 |
|---|---|
| 发现来源 | LAB 六路测试后在同一页面执行 `fetch('/api/health')` |
| 环境 | LAB `kanjia:r19`，真实 Chrome，6 路合成 RTSP |
| 观察窗口 | 2026-12-13 00:5x +0800 |
| 预期 | 页面自身接口请求照常完成 |
| 实际 | 同页 `fetch` 4 s 后 abort；同刻 Python 直连 2–26 ms 返回；`/index.html` 2 ms；`--no-proxy-server` 相同；到应用端口 established 连接恒为 6 |
| 业务影响 | 六路播放期间页面内的状态刷新可能失败或延迟（服务端未阻塞） |
| 严重度 | P1 |
| 证据等级 | 复现确认（LAB） |
| 根因（候选） | 浏览器 per-origin HTTP/1.1 连接预算被媒体流占满 |
| 修复 | 未修；方向为媒体独立 origin/端口或多路复用传输 |
| 状态 | **OPEN**（本轮只定位） |

### KJ-R19-001 — 无（保留编号，未使用）

## 二、历史问题状态表（继承）

| ID | 标题 | 状态 | 本轮证据 |
|---|---|---|---|
| `KJ-R14-002` | RTSP 录像时长膨胀 | 已修复（R15），本轮无回归 | 全量测试 31 包 ok；`recorder` 0.262 s |
| `KJ-R14-003` | 跨分片导出音频跟随首片 | OPEN | 本轮未验证，NOT_RUN |
| `KJ-R16-001` | 音频被独立重基 | 已修复（R17 锚定），本轮无回归 | 实验室 `recorder audio anchored off the video origin offset_ms=525` 证明锚点上报生效 |
| `KJ-R16-002` | 同步测试夹具 | LAB_VERIFIED（离线 1 ms），端到端仍 NOT_RUN | 未在本轮重跑 |
| `KJ-R16-017` | 直播徽标说谎 | 已修复（R18），本轮生产验证 | 生产六宫格中离线镜头显示未播放，无「直播」误标 |
| `KJ-R16-018` | 浏览器恢复 E2E | NOT_RUN | 本轮预算给了 KJ-R18-001 与实时画面 |
| `KJ-R09-002` | 已删除设备的离线告警 | **已关闭并核实** | 告警 16 `resolved_note='subject_deleted'`；当前 open 的只有真实离线设备告警 55 |
| `KJ-R15-001` | 观看者 15 s 回收 | OBSERVING | 生产整窗口 `viewer stalled` 0 次 |
| `KJ-UI-R13-006` | 相机卡片过大 | 已修复（R17 紧凑列表） | 生产 cameras 页 5 行紧凑列表 |
| `KJ-UI-R14-003` | 后台播放浮条遮挡 | 已修复（R15 移入页头） | AFTER 截图浮条在页头内 |
| `KJ-R18-002` | 相机列表两个录像结论 | 已修复（R18） | 生产 cameras 页显示「N 路已开启录像（M 路正在写入）」 |
| `KJ-R18-003` | 截图脱敏从未生效 | 已修复（R18 像素级遮罩） | 本轮 53 + 53 张全部 `verify=True spread=0` |

## 三、更正清单

| 编号 | 上一轮结论 | 更正 |
|---|---|---|
| C1 | R18「总览离线告警来自已删除相机」 | 错。告警 16 已关闭；当前 open 的是真实离线设备 `27cb7f857b8750e1`（告警 55） |
| C2 | R18 引用的 846 条 WARN | 属于**上一个容器**；本轮容器（`2026-12-11T15:44:53Z` 起）为 WARN 348 / ERROR 0 |
| C3 | R18「225 条断连是应用抖动」 | 225 + 45 + 45 条全部来自同一台不可达摄像头，非应用抖动 |
| C4 | R18 清理段「保留 .17/.16」 | 实际保留 `.18 + .17`；R19 再升级后为 `.21 + .20` |
| C5 | R19 发布说明「`.sha256` 86 B」 | 实为 85 B；已修正文档并 PATCH 发布正文 |

## 四、未验证清单

| 项 | 状态 | 原因 |
|---|---|---|
| RTSP 端到端音画同步（B/C/D 层） | NOT_RUN | 本轮预算用于 KJ-R18-001 与实时画面 |
| 浏览器恢复 E2E | NOT_RUN | 同上 |
| 导出浏览器取消 / 混合音频 | NOT_RUN | 未排期 |
| 共享转码慢消费者门禁 | NOT_RUN | 默认关闭，未验证 |
| 主辅码流原型 | NOT_RUN | 未动 |
| axe 无障碍扫描 | NOT_RUN | 未排期 |
| govulncheck | NOT_RUN | 无依赖/工具链变更；上轮 v1.11.0 无影响项 |
| 真实 GitHub Actions | BLOCKED | 账号级 HTTP 422，见主报告 §十五 |
| 生产 RTSP 验收 | NOT_APPLICABLE | 生产只有 Mi 源，本轮未添加任何 RTSP 设备 |

## 五、ID → 证据索引

| ID | 证据 |
|---|---|
| KJ-R18-001 | `runs/r19/kj-r18-001.sh`、`runs/r19/live-probe.json`、`runs/r19/live-probe.png`、`internal/source/rtspsource/args_test.go` |
| KJ-R18-004 | `scripts/tools/rotate_backups.py`、`scripts/tools/test_rotate_backups.py`、`runs/r19/prod_backup.sh` 输出、生产 `index.json` |
| KJ-UI-R19-001 | `runs/r19/wall-report.json`、`runs/r19/prod-wall.json`、`runs/r19/ui-production-after/interaction-states/*.png`、ZIP 索引 |
| KJ-UI-R19-002 | `runs/r19/pool_test.py`、`pool_threshold.py`、`pool_split.py`、`pool_endpoints.py`、`pool_server.py`、`pool_sockets.py` |
| KJ-R09-002 | `runs/r19/kanjia-r19.db`（真实副本）告警表查询 |
| 覆盖 | `runs/r19/coverage-24h.json`、`runs/r19/coverage-summary.txt` |
| 巡检 | `runs/r19/prod_probe.sh`、`prod_probe2.sh` 输出 |
