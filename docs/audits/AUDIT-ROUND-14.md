# 统一问题登记册 — Round 14

字段：ID、标题、发现来源、环境、观察窗口、频次、预期、实际、业务影响、严重度、证据等级、证据、根因、状态、修复或建议、验收标准。
历史问题沿用原 ID；本轮新增 `KJ-R14-NNN` / `KJ-UI-R14-NNN`。状态：OPEN / INVESTIGATING / FIXED / OBSERVING / DEFERRED / DISPROVED / NOT VERIFIED。

## 一、本轮新增

### KJ-R14-001 — 回放页在窄屏横向溢出（P2，FIXED）

- 来源：外部复审 + 生产 BEFORE 截图
- 环境：生产 v0.36.11，1440/1024/390/320 视口
- 观察窗口：2026-12-11 15:00–15:20 CST
- 频次：稳定复现（每次截图）
- 预期：页面宽度等于视口宽度
- 实际：390 视口页面 562 px（溢出 172 px），320 视口溢出 242 px；`document.scrollWidth` 549
- 业务影响：手机回放页需要横向拖动才能看到时间轴，操作可发现性下降
- 严重度：P2
- 证据等级：生产确认（脚本测量 `overflow_px`）
- 证据：`runs/r14/ui-before/screenshot-index.json`、`runs/r14/pb-overflow-390.json`
- 根因：`.pb` 的 `1fr` 最小尺寸取内容 min-content；镜头条 `flex:0 0 auto` + `white-space:nowrap`，其 min-content（三路镜头 520 px）把整页撑开
- 状态：FIXED（`728998b` → `6d94246` → `d917a77`）
- 修复：`.pb` 单列 + `.pb-side>section>div` 可横向滚动 + `.view/.pb-main/.pb-player{min-width:0}` + `.pctl{flex-wrap:wrap}`
- 验收标准：生产 320/390 的 `scrollWidth == innerWidth`；已达成（`runs/r14/pb-overflow-390.json` 为修复前，修复后脚本输出 `doc 320 / 390`）

### KJ-R14-002 — RTSP 录像时间轴声明偏长、音轨只有视频轨一半（P2，OPEN）

- 来源：本轮 RTSP 音频验收时的副产物
- 环境：实验室 `kanjia:r14c`，RTSP H.264/HEVC 合成流（27/22 fps 实际帧率）
- 观察窗口：2026-12-11 17:00–17:40 CST
- 频次：每段必现
- 预期：60 秒分段声明约 60 秒，音轨覆盖整段
- 实际：声明 101–110 秒（1300 帧、PTS 0..106.8），相邻分段起始相差 61 秒；音轨覆盖 0..47–54 秒
- 业务影响：播放器显示的分段时长偏长，跨段定位与导出时长估算偏移；录像本身未丢帧
- 严重度：P2
- 证据等级：复现确认（实验室），生产 Xiaomi 路径对照正常
- 证据：`runs/r14/audio-verify5.json`、`runs/r14/prod_packets.sh` 输出
- 根因：未确认。现象指向 RTSP 源侧帧时间戳推进慢于到达时间；录制器在小米路径上正确
- 状态：OPEN
- 建议：让 RTSP 源按到达时间单调推进时间戳，或改用 ffmpeg 输出的 PTS；20 次采样验收
- 验收标准：60 秒分段的 `format.duration` 与墙钟差 < 3 秒，且音轨跨度与视频轨差 < 2 秒

### KJ-R14-003 — 跨段导出的音轨取决于当天第一段（P3，OPEN）

- 来源：本轮导出验收
- 环境：实验室，v0.36.12-dev
- 预期：导出文件保留音轨
- 实际：当天第一段是「重启边界无音轨」段时，导出只有 `h264`
- 严重度：P3
- 证据等级：复现确认
- 证据：`runs/r14/downloads/kanjia-be08b05c24bda91b-1-20261211-0000-0000.mp4`（已删除，ffprobe 结果记录在报告）
- 根因：`-f concat -c copy` 的流选择取决于第一段
- 状态：OPEN（音频能力持久化后新发生的情况已消除，历史日期仍受影响）
- 建议：导出前用第一段探测音轨，必要时在列表前插入占位或改 `-map 0:a?`

### KJ-UI-R14-001 … 005

见 `docs/audits/UI-UX-ROUND-14.md` 的收口表；对应关系：

| 外部条目 | 登记册 ID |
|---|---|
| 手机回放横向溢出 | KJ-R14-001（后端无关，UI 侧同号） |
| 概览信息顺序 | KJ-UI-R14-002 |
| 悬浮条压内容 | KJ-UI-R14-003 |
| 多镜头第 4 块黑屏无说明 | KJ-UI-R14-004 |
| 截图脱敏不足 | KJ-UI-R14-005 |
| 手机事件页首屏全是筛选 | KJ-UI-R13-011（沿用） |
| 320 概览/多镜头 12 px | KJ-UI-R13-014（沿用） |

## 二、历史问题状态

| ID | 标题 | 上一状态 | 本轮状态 | 依据 |
|---|---|---|---|---|
| KJ-R12-002 | RTSP 摄像头声音永远进不了录像 | OPEN | **FIXED** | `2733340`，LAB 实测 `opus` 音轨非静音 |
| KJ-R12-003 | 无音源时仍声明空音轨 | OPEN | **FIXED** | 能力持久化 + `AudioFor`，`cameras.audio=0` 不再声明 |
| KJ-R13-001 | `GET /api/preview` 偶发 404 | OPEN | OPEN | 生产日志 2 次，未复现；本轮未改 |
| KJ-R13-002 | 镜像 ID 跨守护进程不同 | DISPROVED | DISPROVED | 本轮再次确认（v0.36.14 本地 `f20bdd10…` vs 生产 `0d28c10a…`） |
| KJ-R09-002 | 已删摄像头的孤儿告警 | FIXED | FIXED | 生产仍有 1 条历史 OPEN 行，按红线不动 |
| KJ-R07-001 | 观看者无服务端上界 | FIXED | FIXED | 生产 40 分钟窗口 `viewer stalled=0`（无慢客户端） |
| KJ-R07-009 | 停录告警 | FIXED | FIXED | 生产 `record_gap=0`（无停录） |

## 三、本轮 DISPROVED

- **D1「RTSP 时间轴偏长是录制器缺陷」**：生产小米路径 300 秒分段声明 304.7 秒（66–80 ms 间隔），录制器正确；偏长只在 RTSP 源出现。
- **D2「`/api/preview` 404 是前端缓存参数冲突」**：Round 13 的 `t=`/`ts=` 冲突修好后仍出现 2 次 404，属另一个原因（未复现）。
- **D3「导出走原生下载即可零成本」**：`<a download>` 在 `await` 之后点击会被 Chrome 拦截（Playwright 180 秒无 download 事件），必须用 iframe 导航；已改。
- **D4「窄屏溢出只需 `.pb` 改单列」**：生产三路镜头仍溢出 159/229 px，需要镜头条自身可滚动。
- **D5「本地清掉 docker build cache 就能省 30 GB」**：29.93 GB 构建缓存与其他项目共享，不可归属，保留并记录。

## 四、NOT VERIFIED / NOT RUN

- 导出取消端到端（浏览器取消 → 服务端停止写入 → 临时文件清理）：NOT RUN
- 生产 2 GB 导出下载：NOT RUN（实验室已做 2.14 GB）
- 共享转码音频/慢客户端/权限门禁：NOT RUN（生产未启用共享转码）
- govulncheck：NOT RUN
- 线上 CI：BLOCKED（无运行记录）
- 200% 文字缩放、24×24 触控目标全页扫描：INCOMPLETE（抽样）
- PTZ / 分享页 / 小米账号截图：BLOCKED（需真实设备或第三方账号）

## 五、复现命令

```bash
# 回放页溢出（生产，需管理员口令环境变量）
py -3 runs/r14/pb_overflow.py http://HOST:8600 390

# 生产 AFTER 截图（85 张）
py -3 runs/r14/run_shots.py http://HOST:8600 runs/r14/ui-after PRODUCTION_AFTER

# RTSP 音频（实验室）
py -3 scripts/testing/medialab.py up --streams 2 --image kanjia:IMAGE --port 18750 --audio
py -3 runs/r14/audio_verify.py kj-nvr runs/r14/audio.json

# 生产包时间戳对照（只读）
py -3 runs/r12/pr.py run runs/r14/prod_packets.sh
```

## 六、编号 → 证据索引

| ID | 证据文件 |
|---|---|
| KJ-R14-001 | `runs/r14/ui-before/screenshot-index.json`、`runs/r14/ui-after2/screenshot-index.json`、`runs/r14/pb-overflow-390.json` |
| KJ-R14-002 | `runs/r14/audio-verify5.json`、`runs/r14/audio-verify4.json` |
| KJ-R14-003 | 报告第六节 + `runs/r14/export_check.py` 输出 |
| KJ-UI-R14-002/003/004 | `runs/r14/ui-after2/desktop/overview.png`、`mobile/overview.png`、`desktop/sync.png` |
| KJ-UI-R13-011 | `runs/r14/ui-after2/mobile/events.png`、`runs/r14/dom_check.py` 输出 |
| KJ-R12-002/003 | `runs/r14/audio-verify5.json`、`runs/lab/state.json`（仅实验室口令，未入库） |
