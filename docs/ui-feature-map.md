# Kanjia 功能地图（UI ↔ 后端）

> 这份清单回答一个问题：**已经做出来的能力，用户到底能不能在界面上用到。**
> 每轮开发后更新；截图编号对应 `runs/rNN/ui/` 下的实际截图（不入库，按需打包交付）。

- 维护方式：新增/修改功能时同时改这张表，不允许只改代码。
- 状态词表见 §1，验证等级见 §2，缺失与重复入口见 §9。
- 本版对应：`v0.36.22`（`d971b18`），前端 8 个路由 + 分享页；截图见 `runs/r19/KANJIA-UI-ROUND-19-v0.36.21.zip`（生产 BEFORE v0.36.20 / AFTER v0.36.21 各 53 张，交互态 5 张，LAB 12 张）

## 1. 状态词表

| 状态 | 含义 |
| --- | --- |
| 可用 | 后端完整、界面有入口、本轮实际点通过 |
| 入口缺失 | 后端可用，但界面上找不到正常路径 |
| UI 不完整 | 有入口，但缺少必要状态（加载/失败/空/恢复）或关键操作 |
| 仅内部 | 自动机制，不需要用户操作 |
| 仅高级 | 只通过配置文件、环境变量或 API 使用，属设计选择 |
| 实验 | 代码存在、默认关闭，未达上线条件 |
| 未实现 | 后端也没有 |
| 待设计 | 需要产品决策，本轮不擅自加页面 |

## 2. 验证等级

| 等级 | 含义 |
| --- | --- |
| E2E | 本轮用真实 Chrome 实际点击并观察结果 |
| API | 本轮调用过接口并核对返回，界面未点 |
| 静态 | 只读了代码，未运行 |
| 未验证 | 没测 |

## 3. 导航与页面

| 一级导航 | 路由 | 页面职责 | 主要角色 |
| --- | --- | --- | --- |
| 概览 | `#/overview` | 今天的健康状态、存储余量、最近的动静 | 所有人 |
| 实时 | `#/live` | 低延迟直播，单画面/宫格/全屏 | 所有人 |
| 回放 | `#/playback` | 按日期与时间轴找录像、导出 | 所有人 |
| 多镜头 | `#/sync` | 多路同屏对时回看 | 所有人 |
| 事件 | `#/events` | 事件列表、切片、检测明细 | 所有人 |
| 相机 | `#/cameras` | 设备与镜头配置、PTZ、检测开关 | 管理员 |
| 运维 | `#/ops` | 审计日志、磁盘 | 管理员 |
| 设置 | `#/settings?sec=…` | 13 个分区（见 §5） | 管理员 |
| 分享页 | `/share.html?t=…` | 只读看板，无需登录 | 被分享者 |

## 4. 逐页功能

### 4.1 概览 `#/overview`

| 功能 | 后端 | 状态 | 入口 | 验证 | 截图 |
| --- | --- | --- | --- | --- | --- |
| 健康统计卡片（相机/事件/占用/余量/时长） | `GET /api/stats`、`/api/system/disks` | 可用 | 卡片可点，跳到对应页 | E2E | `desktop/overview.png` |
| 24 小时活动柱状图 | `GET /api/events/stats` | 可用 | 卡片内 | E2E | 同上 |
| 存储面板（容量/已用/保留/每镜头占用） | `/api/system/disks`、`/api/recordings/lenses` | 可用 | 卡片内「调整」跳设置 | E2E | 同上 |
| 系统状态（小米凭据/AI/运动/RTSP/磁盘/会话） | `/api/status` | 可用 | 卡片内 | E2E | 同上 |
| 镜头状态表（在线/帧/丢帧/事件/录制） | `/api/cameras/health` | 可用 | 行可点进实时 | E2E | 同上 |
| 停录/离线横幅 | `/api/alerts?open=1` | 可用（本轮新增） | 横幅 → 设置→维护 | E2E | `desktop/overview-record-gap.png` |
| 最近事件 | `/api/events?limit=…` | 可用 | 点进事件详情 | E2E | `desktop/overview.png` |

### 4.2 实时 `#/live`

| 功能 | 后端 | 状态 | 入口 | 验证 | 截图 |
| --- | --- | --- | --- | --- | --- |
| 宫格/单画面切换 | `GET /api/live/{lens}` | 可用 | 卡片点击、键盘 1–9 | E2E | `desktop/live-grid.png` |
| 画质档位与低带宽通道 | 同上（`codec`/`rate` 参数） | 可用 | 播放器控制栏 | E2E | 同上 |
| 声音开关 | 同上 | 可用 | 控制栏 | E2E | 同上 |
| 全屏 | 浏览器全屏 API | 可用 | 控制栏 | E2E | — |
| 后台播放指示与「停止」 | `streams.js` 池 | 可用 | 顶部条 | E2E | `desktop/live-grid.png` |
| WebRTC 优先 | `GET /api/webrtc/…` | 可用 | 镜头设置里选择 | 静态 | — |
| 播放器状态文案（连接中/重连/无画面） | 客户端 | UI 不完整 | 控制栏上方 | E2E | `desktop/live-camera-reconnecting.png`（本轮补拍） |

### 4.3 回放 `#/playback`

| 功能 | 后端 | 状态 | 入口 | 验证 | 截图 |
| --- | --- | --- | --- | --- | --- |
| 选日期 + 镜头 | `GET /api/recordings/days`、`/segments` | 可用 | 左侧栏 | E2E | `desktop/playback.png` |
| 时间轴拖动定位、缺口显示 | 同上 | 可用 | 时间轴 | E2E | 同上 |
| 跨分段连续播放 | `GET /api/recordings/stream` | 可用 | 自动 | E2E | 同上 |
| 倍速（0.5–16×） | 客户端 | 可用 | 控制栏 | E2E | 同上 |
| 逐帧/±10 秒/上下一段 | 客户端 | 可用 | 控制栏 | E2E | 同上 |
| 截图 | 客户端 canvas | 可用 | 控制栏 | E2E | — |
| 导出计划 → 下载 | `POST /api/export/plan`、`GET /api/export` | 可用 | 控制栏「导出」 | E2E | `desktop/playback-export.png` |
| 导出进度/取消 | — | UI 不完整 | — | E2E | 见 KJ-UI-R12-018（未修） |

### 4.4 多镜头 `#/sync`

| 功能 | 后端 | 状态 | 入口 | 验证 | 截图 |
| --- | --- | --- | --- | --- | --- |
| 多路同屏对时回看 | `GET /api/recordings/stream` ×N | 可用 | 勾选镜头 + 时间 | E2E | `desktop/sync.png` |

### 4.5 事件 `#/events`

| 功能 | 后端 | 状态 | 入口 | 验证 | 截图 |
| --- | --- | --- | --- | --- | --- |
| 列表/筛选（类型/镜头/时间） | `GET /api/events` | 可用 | 工具栏 | E2E | `desktop/events.png` |
| 事件详情（切片、检测框、关联录像） | `GET /api/events/{id}` | 可用 | 点卡片 | E2E | `desktop/events-detail.png` |
| 批量选择与删除 | `POST /api/events/bulk` | 可用 | 勾选 | API | — |
| 实时推送新事件 | `GET /api/events/stream`（SSE） | 入口缺失 | 目前只有手动「刷新」 | API | 见 KJ-UI-R12-019 |

### 4.6 相机 `#/cameras`

| 功能 | 后端 | 状态 | 入口 | 验证 | 截图 |
| --- | --- | --- | --- | --- | --- |
| 设备与镜头列表 | `GET /api/cameras` | 可用 | 页面 | E2E | `desktop/cameras.png` |
| 新增/编辑/删除 | `POST/PUT/DELETE /api/cameras` | 可用 | 卡片菜单 | E2E | `desktop/cameras-edit.png` |
| 每镜头检测/录像/画质覆盖 | `PUT /api/cameras/{id}` | 可用 | 编辑弹窗 | E2E | 同上 |
| PTZ（方向、预设、变焦） | `/api/ptz/*` | 可用 | 双镜头卡片 | E2E | — |
| 米家设备导入/扫码登录 | `/api/xiaomi/*` | 可用 | 添加设备 | E2E | `desktop/settings-xiaomi.png` |
| 摄像头内嵌预览 | `GET /api/live/{lens}` | 可用 | 卡片内 | E2E | `desktop/cameras.png` |

### 4.7 运维 `#/ops`

| 功能 | 后端 | 状态 | 入口 | 验证 | 截图 |
| --- | --- | --- | --- | --- | --- |
| 审计日志 | `GET /api/audit` | 可用 | 标签页 | E2E | `desktop/ops-audit.png` |
| 磁盘与挂载 | `GET /api/system/disks` | 可用 | 标签页 | E2E | `desktop/ops-disks.png` |
| 媒体健康（每镜头写入/关键帧/观看者） | `GET /api/cameras/health` | 入口缺失 | 只有概览摘要 | API | 见 KJ-UI-R12-020 |

### 4.8 设置 `#/settings`

| 分区 | 关键能力 | 后端 | 状态 | 验证 | 截图 |
| --- | --- | --- | --- | --- | --- |
| 录像与存储 | 分段时长、保留、存储路径、音频开关 | `/api/config` | 可用 | E2E | `desktop/settings-rec.png` |
| 运动检测 | 灵敏度、排除区、实时分数 | `/api/motion/*` | 可用 | E2E | `desktop/settings-motion.png` |
| 计划与保留 | 时间段计划、动静模式 | `/api/schedules` | 可用 | E2E | `desktop/settings-plan.png` |
| AI 检测 | 模型、阈值、类别 | `/api/ai/*` | 可用 | E2E | `desktop/settings-ai.png` |
| 人脸识别 | 人物库、候选确认、回扫、模型身份 | `/api/faces/*` | 可用 | E2E | `desktop/settings-face.png` |
| 播放与码流 | 档位、WebRTC、共享转码（默认关） | `/api/config` | 可用 | E2E | `desktop/settings-stream.png` |
| RTSP 取流 | 对外 RTSP 端口与鉴权 | `/api/rtsp/*` | 可用 | E2E | `desktop/settings-rtsp.png` |
| 通知与 MQTT | ntfy/Telegram/MQTT、密钥 | `/api/hooks/*` | 可用 | E2E | `desktop/settings-hook.png` |
| 共享与接入 | 只读看板链接 | `/api/share/*` | 可用 | E2E | `desktop/settings-share.png` |
| 备份与诊断 | 备份/恢复/对账/切片补齐/巡检/**告警**/日志 | `/api/backup/*`、`/api/alerts`、`/api/logs` | 可用（本轮把告警提到首位并补历史） | E2E | `desktop/settings-maint.png` |
| 小米账号 | 登录态、设备同步 | `/api/xiaomi/*` | 可用 | E2E | `desktop/settings-xiaomi.png` |
| 账号与安全 | 改密码、API 密钥 | `/api/auth/*`、`/api/keys` | 可用 | E2E | `desktop/settings-acct.png` |
| 关于 | 版本、构建、更新检查 | `/api/version`、`/api/health` | 可用 | E2E | `desktop/settings-about.png` |

### 4.9 分享页 `/share.html`

| 功能 | 后端 | 状态 | 入口 | 验证 | 截图 |
| --- | --- | --- | --- | --- | --- |
| 只读看板（token 链接） | `GET /api/share/{token}` | 可用 | 设置→共享与接入生成 | API | — |

## 5. 已实现但界面上没有入口的接口

| 接口 | 能力 | 判断 | 处理 |
| --- | --- | --- | --- |
| `GET /api/cameras/health` | 每镜头写入/关键帧/观看者/掉线时长 | 运维需要，但概览只用了摘要 | 建议并入运维页做「媒体」标签（KJ-UI-R12-020，已修） |
| `GET /api/timeline` | 事件+录像合并时间线 | 回放页自己算，接口无人用 | 观察；重复实现，登记不删 |
| `GET /api/faces/clusters` | 未命名人脸聚类 | 人脸流程里有候选确认，聚类视图未做 | 待设计 |
| `GET /api/schedules/now` | 当前生效的计划 | 界面用整表推断 | 可并入相机详情 |
| `GET /api/events/stats` | 事件统计 | 概览已用（柱状图） | 已用，移出本表 |
| `GET /api/events/stream` | SSE 实时事件 | 事件页只有手动刷新 | 本轮接入（KJ-UI-R12-019，已修） |
| `GET /api/webrtc/viewers` | 当前 WebRTC 观看者 | 诊断用 | 并入运维媒体标签 |
| `POST /api/faces/files/reconcile` | 人脸文件与索引对账 | 维护动作 | 并入设置→备份与诊断 |
| `POST /api/faces/scan/pause\|resume\|cancel` | 回扫控制 | 界面用动态模板调用 | 已用，移出本表 |

## 6. 重复入口与冗余信息

| 现象 | 位置 | 建议 |
| --- | --- | --- |
| 同一镜头的「占用/段数/最新」在概览、设置→录像、设置→备份三处各画一遍 | 概览存储面板、`settings.js` 录像表、巡检表 | 保留概览 + 巡检，设置里的表改为「只读摘要 + 跳转」 |
| 「调整」按钮与侧栏导航都能进存储设置 | 概览存储面板 | 保留（就近入口合理） |
| 相机卡片内嵌实时画面，与实时页同源 | `cameras.js` | 保留（用于对焦/PTZ），但限制为单画面并按需加载 |
| 运维页只有审计与磁盘两个标签，媒体诊断散落在概览 | `ops.js` | 合并为「审计 / 磁盘 / 媒体」三标签 |

## 7. 移动端

| 页面 | 状态 | 说明 |
| --- | --- | --- |
| 概览 | 可用 | 首屏即录像健康表；320 px 仍有 12 px 溢出（KJ-UI-R13-014） |
| 实时 | 可用 | 单列宫格；徽标按解码状态 |
| 回放 | 可用 | 主控 + 「更多」；时间轴与播放键同屏 |
| 事件 | 可用（待收口） | 卡片列表；筛选仍占首屏（KJ-UI-R13-011） |
| 相机 | 可用 | 紧凑卡片；缩略图限高，不再默认起播放器 |
| 设置 | 可用 | 五组标题 + 分区列表；表格只在容器内横向滚动 |
| 运维 | 可用 | 三个标签：审计日志 / 媒体状态 / 磁盘 |
| 导航 | 5 + 更多 | 底部：概览/实时/回放/事件/更多；其余进「更多」面板 |

## 8. Round 13 实际修改

| 问题 | 修改 | 截图 |
| --- | --- | --- |
| KJ-UI-R13-001 手机 549 px 宽 | 表格最小宽度只作用于 `.table-wrap`，窄屏隐藏次要列 | `ui-production-after/mobile/settings.png` |
| KJ-UI-R13-002 浮层遮挡底部导航 | 浮层到底部右侧，手机上移到标签栏上方 | `ui-production-after/mobile/live-grid.png` |
| KJ-UI-R13-003 相机页一个播放器占满屏 | 缩略图 `max-height:200px`、`grid-3` 用 `auto-fill` | `ui-production-after/desktop/cameras.png` |
| KJ-UI-R13-004 关于页版本 `[object Object]` | 读 `version.Info` 的 `version`/`commit`；运行时长改小时+分 | `ui-production-after/desktop/settings-about.png` |
| KJ-UI-R13-005 控制栏挤掉时间轴 | 主控常驻 + 低频进「更多」；手机默认收起 | `ui-production-after/desktop/playback.png`、`ui-states/desktop/playback-more-open.png` |
| KJ-UI-R13-006 0×0 黑画面显示「直播」 | 徽标按 `videoWidth`/`readyState` 推导五种状态 | `ui-lab-after2/mobile/live-grid.png` |
| KJ-UI-R13-007 底部 8 个入口 | 5 个主入口 + 「更多」面板，路由不变 | `ui-production-after/mobile/overview.png`、`ui-states/mobile/more-sheet.png` |
| KJ-UI-R13-009 概览六张卡片 | 3 张卡片 + 录像健康表上移 + 系统状态下沉 | `ui-production-after/desktop/overview.png` |
| KJ-UI-R13-010 设置说「即时保存」 | 文案改成「点该区右下角保存」；13 分区按五组加标题 | `ui-production-after/desktop/settings-rec.png` |
| KJ-UI-R13-012 导出无进度无取消 | 弹窗写范围/段数/大小；导出中显示已接收并可取消 | `ui-states/desktop/export-plan.png`、`export-progress.png` |
| KJ-R12-003 空音轨 | `recorder.Options.AudioFor` 按来源决定是否声明音轨 | — |
| KJ-UI-R13-015 回放 320 px 溢出 | `.pb*{min-width:0}`、日期条自滚动（`2f49e11`，待发布） | `ui-lab-after2` + `runs/r13/narrow_check.py` |

## 9. 缺失与待设计

| 项 | 状态 | 说明 |
| --- | --- | --- |
| 事件页手机筛选收口 | 待设计（011） | 常用筛选留首屏，其余进统一入口并显示已选条件 |
| 相机管理紧凑化 | 已做（Round 17） | 设备行 + 按需详情；设备增删改的真实操作待 LAB 验证 |
| 多镜头并入回放模式 | 已做（Round 17） | 两页共用单镜头/多镜头切换；一级入口按“先立后破”暂留 |
| 概览/多镜头 320 px 12 px | OPEN（014） | 已定位到卡片宽度，根因未定 |
| RTSP 音频接入 | 未实现（KJ-R12-002） | 取流带 `-an`；设置页已注明只取画面 |
| 主辅码流 | 未实现 | 独立专项，下一轮以后 |
| 共享转码开关 | 实验（默认关） | 设置→播放与码流可见；共享音频端到端未验证 |
| 告警当前/历史 | 可用 | 概览摘要 + 运维待收口；设置→维护保留通知配置 |
| 31 处硬编码颜色 | OPEN（013） | 时间轴画布必要，其余随视觉收口增量处理 |
| 移动端原生手势 | 待设计 | 不擅自加 |

## 10. 截图索引

完整索引见 `runs/r12/ui/screenshot-index.json`；总览图见 `runs/r12/ui/overview-*.png`。
截图不入库，按需打包（`runs/r12/ui-<版本>.zip`），对外交付前统一脱敏。

## 本轮新增号码（与 AUDIT-ROUND-12 对齐）

| ID | 问题 | 状态 |
|---|---|---|
| KJ-UI-R12-014 | /api/preview 一直 401（缓存击穿参数与令牌同名） | 已修 |
| KJ-UI-R12-015 | 新账号首次登录后处处 403，没有改密表单 | 已修 |
| KJ-UI-R12-016 | 告警卡埋在维护页第 5 位 | 已修 |
| KJ-UI-R12-017 | 告警历史（已恢复）无入口 | 已修 |
| KJ-UI-R12-018 | 导出没有进度与取消 | 未修 |
| KJ-UI-R12-019 | 事件页只能手动刷新 | 已修（SSE） |
| KJ-UI-R12-020 | 媒体健康没有入口 | 已修（运维·媒体状态） |

## Round 14 变更（生产 v0.36.14）

| 页面 | 功能 | 变化 | 状态 |
|---|---|---|---|
| 概览 | 录像健康 | 提到首屏，作为唯一录像判断入口；采样帧/丢帧下沉到运维 | 可用（E2E） |
| 概览 | 系统状态 | 收进折叠区，附版本与运行时长 | 可用（E2E） |
| 事件 | 更多筛选 | 搜索/人物/镜头/状态折叠，摘要显示已设条件数 | 可用（E2E） |
| 事件 | 密度图 | 折叠，桌面默认展开 | 可用（E2E） |
| 多镜头 | 空态 | 无录像镜头显示「没有录像」 | 可用（E2E） |
| 回放 | 导出 | 浏览器原生下载，取消由下载栏接管 | 可用（API + LAB E2E） |
| 回放 | 窄屏布局 | 390/320 不再横向溢出，镜头条自身滚动 | 可用（生产实测 0 px） |
| 全局 | 后台播放提示条 | 预留高度，不再遮挡 | 可用（E2E） |
| 设置 | 音频开关 | 增加「RTSP 只取画面」说明；RTSP 音频已实现，说明改为能力相关 | 可用（LAB 验证） |

## Round 20 变更（v0.36.22）

| 功能 | 入口 | 前端入口 | 状态 | 截图 |
| --- | --- | --- | --- | --- |
| 实时墙有界降级：同页最多四路媒体，其余「等待资源」 | `/live` 工具栏布局与选择器 | `views/live.js` `MEDIA_BUDGET`、`syncStreams` | 已发布、已部署、生产确认（4 播 2 等待） | `production/after/desktop/live-grid.png` |
| 离开页面的镜头断开连接 | 切换布局/页签/单画面 | `views/live.js` `mountTiles` 清理非本页条目 | 已发布、已部署（单画面 `videos: 1`） | `production/after/desktop/live-grid.png` |
| 页内接口恢复可用 | 任意页面 | 同上（不再占满同源六条连接） | 已发布、已部署（60 s 超时 → 8.9–12.8 ms） | `production/after/desktop/overview.png` |
| 统一交付脱敏 | 交付包 | `scripts/tools/mask_shots.py` | 已用（50/53 行校验，`noop` 标注） | 全部 |

未变：布局 1/2/4/6/9/16、选择器、分页、相机紧凑列表、回放/同步切换、诊断开关。

## Round 19 变更（v0.36.21）

| 能力 | 后端 | 前端入口 | 状态 | 截图 |
| --- | --- | --- | --- | --- |
| 实时壁选择任意已启用镜头 | `/api/cameras`（含未录像镜头） | 实时页 → 选择镜头（按设备分组、双镜头分开、全选/清空、只看正在录像） | 可用 | after/desktop/live-grid、interaction-states/desktop-live-picker |
| 自动宫格 1/2/4/6/9/16 + 分页 | 无（纯前端布局） | 实时页 → 布局选择、页码箭头 | 可用 | after/desktop/live-6、interaction-states/desktop-live-page2 |
| 布局/已选镜头/页码记忆 | `localStorage: kanjia_live_layout|sel|page` | 刷新后自动恢复，丢弃已删除镜头 | 可用 | LAB wall-report.json |
| 每格状态说真话 | 帧进度与 `videoWidth` | 实时页标题（直播/缓冲/重连/离线） | 可用 | after/desktop/live-grid |
| 仪表数字收进诊断 | 同上 | 实时页 → 诊断开关 | 可用 | after/desktop/live-diag |
| 纯视频 RTSP 源能出画面 | `rtspsource.ffmpegArgs(codec, hasAudio)` | 无需用户操作 | 修复（KJ-R18-001） | LAB live-probe.json |
| 备份轮转不会删光 | `scripts/tools/rotate_backups.py` | 运维脚本，不进界面 | 修复（KJ-R18-004） | 16 条回归用例 |

已知未修：6 路同时播放会占满页面同源 HTTP/1.1 连接（KJ-UI-R19-002），页面内 `fetch` 会等不到响应，服务端本身正常；修法是将媒体放到独立源或多路复用传输。

## Round 18 变更（v0.36.20）

| 功能 | 后端 / API | 前端入口 | 状态 | 截图 |
|---|---|---|---|---|
| 相机列表只报一个录像状态 | `GET /api/cameras/health`（`last_video_ms`） | 相机页摘要 + 镜头 chip | 已发布 / 已部署 | `production/after/desktop/cameras.png` |
| 状态未知 | 同上（健康接口失败） | 相机页 | 已发布 | 索引 `state=health-unavailable` |
| 截图脱敏（工程能力） | — | 采集脚本 | 已修复 | 索引 `mask_verify` 字段 |
| B 层录制时间轴验收 | `internal/recorder` | — | 测试通过 | `runs/r18/blayer/` |

## Round 17 变更（v0.36.19）

本轮做减法与合流：相机页从大卡片改成紧凑设备行，实时页技术计数下沉，回放与多镜头共用一套模式切换。

| 功能 | 后端 | 界面入口 | 状态 | 等级 | 说明 |
| --- | --- | --- | --- | --- | --- |
| 紧凑设备行 | `GET /api/cameras`、`/api/cameras/health` | 相机页默认视图 | 可用 | E2E（LAB）+ 生产截图 | 每行：缩略图、名称+连接徽标、`型号 · N 镜头 · M 路在录像`、每路录像健康标签、启用/查看/编辑/展开/删除 |
| 设备详情按需展开 | 同上 | 行内「展开」 | 可用 | E2E（LAB 可见性判定） | 折叠时镜头开关不可见；展开后出现镜头级配置、相机级运动/AI、诊断折叠区 |
| 录像健康标签 | `/api/cameras/health` 的 `last_video_ms` | 每路镜头 chip | 可用 | E2E | 已停用 / 未录像 / 等待画面 / 录像中（≤45 s）/ 停写 |
| 缩略图懒加载 | `GET /api/preview?lens=…` | 行首 72×54（手机 56×42） | 可用 | 静态 | 取首个启用镜头；失败回退图标；不做多路实时转码 |
| 实时页诊断开关 | 无（前端） | 实时页工具栏「诊断」 | 可用 | E2E（LAB 开/关两态 + 生产截图） | 订阅/字节/丢帧/协议默认隐藏，`localStorage` 记忆，关闭时清空 |
| 回放/多镜头模式切换 | 无（前端路由） | 两页页头分段控件 | 可用 | E2E（LAB 双向跳转）+ 生产截图 | `#/playback?day=` ↔ `#/sync?day=`，深链接与书签不变 |
| 音轨锚点判定 | `internal/recorder` | 无（自动） | 仅内部 | 单测 | 5 s → 30 s 窗口；段末记录 `offset_ms`，只报告不修正 |
| 覆盖率逐镜头 | `cmd/kjcover` | 无（运维工具） | 仅高级 | API | 每镜头分别给出计入秒数、短空洞、部署重启、索引滞后 |
| 设备增删改真实操作 | 既有接口 | 相机页 | 待验证 | 未验证 | 生产只读；LAB 写入流程未走 |
| 事件详情抽屉 | 无新增 | 事件页 | 待设计 | 未验证 | 现为弹层，返回保留筛选/滚动未做 |
| 可访问性扫描 | 无 | 全站 | 未实现 | 未验证 | 本轮未装 axe |

## Round 16 变更（v0.36.18）

本轮只做“界面不再替系统说谎”这一类，减法与收拢登记为下轮。

| 功能 | 后端 | 界面入口 | 状态 | 等级 | 说明 |
| --- | --- | --- | --- | --- | --- |
| 实时徽标 | `getVideoPlaybackQuality` + `currentTime`（前端） | 实时页每格左上角 | 可用 | E2E | 必须有新帧或 `currentTime` 前进 >50 ms 才显示「直播」；否则「缓冲中」/「重连中」 |
| 实时页脚尺寸 | 同上 | 每格页脚 | 可用 | E2E | 尺寸与徽标读同一元素，不再出现「直播 + 0×0」 |
| 预览未就绪 | `GET /api/preview` 503 + `Retry-After: 1` + `preview_not_ready` | 设置 → 检测区域 / 规则预览 | 可用 | API | 前端有界重试 3 次（800/1600/2400 ms） |
| 预览镜头不存在 | 404 | 同上 | 可用 | API | 文案「这个镜头已经不存在，刷新页面再看」 |
| 预览登录过期 | 401 | 同上 | 可用 | API | 文案「登录已过期，请重新登录」，不重试 |
| 孤儿告警收尾 | `sweepOrphanAlerts`，`resolved_note=subject_deleted` | 概览横幅 / 告警页 | 可用 | API | 主体已删除的离线/断录告警在启动时自动结案，历史保留 |
| 录像覆盖判读 | `cmd/kjcover -snapshot-at / -restart-at` | 无（运维工具） | 仅高级 | API | 区分未知尾段、索引滞后、部署重启与真实空洞 |
| 音频落在画面时间轴 | `internal/recorder` 共享时钟判定 | 无（自动） | 仅内部 | E2E | 修复每段 1.3–2.5 s 固定偏移的成因 |
| 同步测试素材 | `medialab.py --sync` | 无（测试） | 仅内部 | E2E | 5 s 周期白角闪 + 2 kHz 短音，离线 1 ms |
| 相机管理减法 | 无新增 | 相机页 | 待设计 | 静态 | 巨卡与长滚动仍在，下轮做紧凑列表 + 按需详情 |
| 回放/多镜头合并 | 无新增 | `#/playback` 与 `#/sync` | 待设计 | 静态 | 保留独立页与深链接，模式选择下轮并入回放 |
| 事件详情抽屉 | 无新增 | 事件页 | 待设计 | 静态 | 现为弹层，返回保留筛选/滚动未做 |
| 可访问性扫描 | 无 | 全站 | 未实现 | 未验证 | 本轮未装 axe，未做 200% 缩放与触控目标实测 |

## Round 15 变更（生产 v0.36.15）

| 页面 | 功能 | 变化 | 状态 |
|---|---|---|---|
| 概览 | 镜头健康（手机 ≤560 px） | 5 列表格改为每路两行卡片：名称/摄像头；连接 + 录像；24 小时事件列在手机上隐藏 | 可用（生产 AFTER 截图，390 px） |
| 顶栏 | 后台播放胶囊 | 从页面底部固定条移到顶栏 `#pillHost`，不再压住控件、事件列表与相机卡片 | 可用（生产 AFTER + 命中测试：重叠 0 px²） |
| 顶栏（≤400 px） | 品牌与右侧信息 | 分两行，320 px 下整页不再横移 | 可用（实验室 8 个路由 `scrollWidth-clientWidth` 全为 0） |
| 设置 → 运动检测 | 预览 | 服务端 425（还没有帧）时 1.2 秒后重试两次，仍失败才提示「没有画面」 | 可用（单测三种语义 + 生产实测 200/404） |

后端配套（界面不新增入口，但改变界面显示的内容）：

| 能力 | 变化 | 界面体现 |
|---|---|---|
| RTSP 录像时间轴 | 每帧按实测间隔写时长，60 秒段不再变成 107 秒 | 回放时长、导出时长、覆盖统计恢复真实 |
| RTSP 音轨 | 声音缓冲 64 → 512 包、视频独立读取，丢包计数并告警 | 设置页音频说明与真实能力一致 |
| `/api/preview` | 区分「还没有帧」（425 + `Retry-After`）与「没有这一路」（404） | 设置页预览不再把空窗期当失败 |
