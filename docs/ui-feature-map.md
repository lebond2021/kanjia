# Kanjia 功能地图（UI ↔ 后端）

> 这份清单回答一个问题：**已经做出来的能力，用户到底能不能在界面上用到。**
> 每轮开发后更新；截图编号对应 `runs/rNN/ui/` 下的实际截图（不入库，按需打包交付）。

- 维护方式：新增/修改功能时同时改这张表，不允许只改代码。
- 状态词表见 §1，验证等级见 §2，缺失与重复入口见 §9。
- 本版对应：`v0.36.10-dev`，前端 8 个路由 + 分享页，139 个 HTTP 路由。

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
| 概览 | 可用 | 本轮修掉底部标签栏 8 项挤压 |
| 实时 | 可用 | 单列宫格 |
| 回放 | 可用 | 时间轴可拖，控制栏换行 |
| 事件 | 可用 | 卡片列表 |
| 相机 | 可用 | 表格加最小宽度后可横向滑动 |
| 设置 | 可用 | 分区列表，表单单列 |

## 8. 本轮实际修改

| 问题 | 修改 | 截图 |
| --- | --- | --- |
| KJ-UI-R12-001 登录失败说「登录已失效」 | `api.js` 区分「没带 token 的 401」与「会话过期」 | `desktop/login-failed.png` |
| KJ-UI-R12-003 系统状态值被截断 | `.hstat` 改为值独占一行 | `desktop/overview.png` |
| KJ-UI-R12-004 卡片说可点却不可点 | 六个统计卡片加跳转 | 同上 |
| KJ-UI-R12-005 导出弹窗时间显示 00:00:00 | 全天导出显示「全天 YYYY-MM-DD」 | `desktop/playback-export.png` |
| KJ-UI-R12-009 弹窗跨路由残留 | 路由切换时清掉弹窗 | — |
| KJ-UI-R12-010 移动端标签栏挤成两行 | 列数 7 → 8，正文底部留白加大 | `mobile/overview.png` |
| KJ-UI-R12-011 回放时间轴被舞台挤到屏幕外 | 舞台最大高度按视口计算 | `desktop/playback.png` |
| KJ-UI-R12-012 停录在概览看不见 | 概览新增停录/离线横幅 | `desktop/overview-record-gap.png` |
| KJ-UI-R12-013 移动端镜头表挤成竖条 | 窄屏给表格最小宽度 | `mobile/cameras.png` |
| KJ-UI-R12-016 告警埋在维护页第 5 张卡片 | 告警卡提到维护页首位，文案改成「45 秒没有写入画面」 | `desktop/settings-maint-record-gap.png` |
| KJ-UI-R12-017 告警历史无入口 | 告警卡加「全部（含已恢复）」范围切换，显示恢复时间 | 同上 |

## 9. 缺失与待设计

| 项 | 状态 | 说明 |
| --- | --- | --- |
| 事件页 SSE 实时刷新 | 本轮实现 | `EventSource('/api/events/stream?t=…')`，失败回退手动刷新 |
| 运维页「媒体」标签 | 本轮实现 | 复用 `/api/cameras/health`，不再新增页面 |
| 共享转码开关 | 实验（默认关） | 设置→播放与码流里可见，标注实验 |
| 主辅码流 | 未实现 | 本轮只做最小原型与设计说明 |
| 告警通知历史（谁在何时收到） | 待设计 | 需要外部决策 |
| 多用户与权限分级 | 未实现 | 目前单管理员 + 只读分享 |
| 移动端原生手势（捏合缩放等） | 待设计 | 不擅自加 |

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
