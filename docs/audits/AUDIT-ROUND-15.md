# Round 15 统一问题登记册

- 轮次：Round 15（v0.36.15 / `73c4dec`，2026-12-11 20:41:55 CST 部署）
- 观察窗口：开工前 2026-12-11 18:11:30–20:12:44 CST（2 小时 1 分，v0.36.14 容器）；部署后 20:41:55–21:0x CST
- 字段：ID / 标题 / 发现来源 / 环境 / 观察窗口 / 频次 / 预期 / 实际 / 业务影响 / 严重度 / 证据等级 / 证据 / 根因 / 状态 / 修复 / 验收标准

状态词表：OPEN、PARTIAL、CODE_FIXED、LAB_VERIFIED、RELEASED、DEPLOYED、PROD_VERIFIED、DISPROVED、BLOCKED、NOT_RUN、NOT_APPLICABLE。
**“FIXED”只表示代码与测试到位，不等于生产已验证**；本轮所有修复都另外标了 RELEASED / DEPLOYED。

---

## 一、本轮新登记

### KJ-R15-001 后台标签页被 15 秒停流界限收掉

- 发现来源：本轮生产巡检（2 小时窗口日志聚合）
- 环境：生产 v0.36.14，3 台米家相机 / 5 路镜头
- 观察窗口：2026-12-11 18:11:30–20:12:44 CST
- 频次：22 次 `live: viewer stalled, closing the stream`，对应 44 条 `reason=starved`
- 预期：后台标签页不再解码时，服务端应收掉会话、释放 ffmpeg 与上游订阅
- 实际：确实收掉了，且是在送出 167 MB / 224 MB / 252 MB 之后才收；客户端回到前台会显示「重连中」并重新起播
- 业务影响：无数据损失；用户会看到一次重连（1–2 秒）
- 严重度：P3
- 证据等级：生产确认
- 证据：`runs/r15/prod_warn.sh` 输出中的 22 条 WARN，`bytes` 字段列表见报告 §一
- 根因：`internal/runtime/live.go` 的 `liveStallBound = 15s` 按“连续 15 秒没有写成功”判定停流；浏览器在后台暂停解码，写入随之停滞
- 状态：OBSERVING（设计如此，不是缺陷）
- 修复：无（本轮不改行为）
- 验收标准：若下一轮要改，需给出“后台标签页恢复后无需重连”的方案，并证明不会让死连接长期占用编码器

### KJ-R15-002 GitHub Actions 账号级不可用

- 发现来源：发布流程（要求提供真实 CI 运行链接）
- 环境：公开仓库 `lebond2021/kanjia`
- 观察窗口：2026-12-11 19:20 CST
- 频次：持续
- 预期：`gh workflow run ci --ref main` 触发一次 CI，拿到 run URL 与 job 结果
- 实际：`HTTP 422: Actions has been disabled for this user.`；`gh api …/actions/runs` 的 `total_count` 为 0；三个工作流状态都是 `active`，仓库公开，`actions/permissions` 为 `enabled=true, allowed_actions=all`
- 业务影响：发布资产只能本地构建后手工上传，`release.yml` 从未执行，CI 门禁无法作为证据
- 严重度：P2
- 证据等级：生产确认（命令原文）
- 证据：`docs/releases/v0.36.15.json` 的 `ci.evidence` 四条命令与报错原文；`docs/release-process.md` §4.5.2
- 根因：GitHub 账号侧的 Actions 开关被关闭，不是仓库配置问题
- 状态：BLOCKED
- 修复：仓库侧无解，需所有者在账号设置中恢复 Actions
- 验收标准：`gh workflow run ci --ref main` 返回 0 并给出 run URL，`release.yml` 至少成功跑过一次

### KJ-R15-003 合成推流器音频每分钟缺约 7.6 秒

- 发现来源：音画同步判据准备
- 环境：实验室 `medialab.py` 合成 RTSP 推流（`--audio`）
- 观察窗口：2026-12-11 19:4x CST
- 频次：每个 60 秒分段都出现
- 预期：60 秒录像里音频跨度 ≈ 视频跨度
- 实际：拉同一路 RTSP 65 秒得到 2 771 个 Opus 包，包时长 2 769 × 20 ms + 1 × 6.5 ms，而包时间轴到 63.0 秒——中间有约 7.6 秒没有音频包；录像里音频轨因此在 51.96 秒结束
- 业务影响：仅实验室；生产米家链路 39 段抽样音频跨度 298.5–308.3 秒对视频 300–313 秒
- 严重度：P3
- 证据等级：复现确认
- 证据：`runs/r15/ts_probe.py` 输出、`runs/r15/prod-av-before.csv`
- 根因：合成推流命令用 `-shortest` 配合 `sine` 音频源，音频按实时速率产生但视频是文件循环，两者节奏不匹配
- 状态：NOT_RUN（判据无法在实验室成立）
- 修复：无（属于夹具限制，不是产品缺陷）
- 验收标准：夹具能连续供音频（例如 `-re -f lavfi -i sine` 与视频同源），之后重跑 ≤200 ms 判据

---

## 二、历史 ID 状态

| ID | 标题 | 上轮状态 | 本轮状态 | 依据 |
| --- | --- | --- | --- | --- |
| KJ-R14-001 | 录像分段声明时长与墙钟不符（RTSP） | OPEN | **FIXED / RELEASED / DEPLOYED** | 插桩 `sum_dur_ms 106 560 → 60 587`（墙钟 60 694）；原子级 `last_tfdt 9 607 626 → 5 498 449`；测试 `TestBurstyFramesKeepTheirRealDuration`、`TestDuplicateTimestampAddsNoTime`；`73c4dec` |
| KJ-R14-002 | RTSP 音频丢包导致音轨提前结束 | OPEN | **FIXED / RELEASED / DEPLOYED** | 缓冲 64 → 512 包、视频独立 goroutine、丢包计数与 WARN；60 秒段音频包 2 588 → 2 598（受夹具空洞限制） |
| KJ-R14-003 | 后台播放胶囊压住页面内容 | OPEN | **FIXED / RELEASED / DEPLOYED** | 胶囊移入 `#pillHost`；390 px 实测重叠面积 0 px²、`elementFromPoint` 命中胶囊 |
| KJ-R13-001 | `/api/preview` 对“还没有画面”返回 404 | OPEN | **FIXED / RELEASED / DEPLOYED** | `ErrPreviewNotReady` + 425 + `Retry-After: 1`；单测三种情况；实测 200 / 404 语义正确 |
| KJ-R12-002 | RTSP 摄像头无法带音频 | OPEN | **FIXED / RELEASED / DEPLOYED** | Round 14 的 `Options.AudioFor` + `cameras.audio` 持久化；本轮复核仍在位 |
| KJ-R09-002 | 已删除相机留下未关闭告警 | OPEN（历史数据） | OPEN（历史数据，未动） | 生产仍有 1 条 `camera_offline` id=16，属删除相机；按红线不做 SQL 手术 |
| KJ-UI-R14-002 | 手机概览镜头健康表不可读 | FIXED（LAB） | **DEPLOYED / PROD_VERIFIED** | 生产 AFTER 截图 390 px 两行卡片 |
| KJ-UI-R14-003 | 后台播放胶囊遮挡 | FIXED（LAB） | **DEPLOYED / PROD_VERIFIED** | 生产 AFTER 截图顶栏胶囊 |
| KJ-UI-R13-004 | 设置-关于显示 `[object Object]` | FIXED | 沿用（未复测） | 本轮未改该处 |

---

## 三、本轮更正的旧结论

| 编号 | 原结论 | 更正 | 证据 |
| --- | --- | --- | --- |
| C1 | Round 14 报告：部署后 10 分钟 17 条 WARN = 3 隐藏帧 + 9 客户端断开 + 2 预览 404 | 9 条客户端断开不在该窗口；实际 17 = 3 隐藏帧 + 2 预览 404 + **12 条 `Could not find ref`** | `docker logs --since 18:11:30 --until 18:21:30` 重数 |
| C2 | Round 12/13：`/api/preview` 404 是“预览偶发失败” | 是两种语义被混用：没有这一路（404）与还没有帧（应为 425） | 源码 + 单测 |
| C3 | Round 13：`-race` 门禁“本轮通过” | 那是指定包，不是全仓；本轮全仓 race 通过并记录耗时 | `runs/r15/gate.sh` |
| C4 | 生产 24 小时覆盖 96.5% | 本轮同一工具、同一口径为 99.8%（空洞多为部署重启与快照边界） | `runs/r15/coverage.txt` |

---

## 四、未验证 / 未跑

| 项 | 状态 | 原因 |
| --- | --- | --- |
| 音画同步 ≤200 ms（RTSP） | NOT_RUN | KJ-R15-003 夹具空洞 |
| 浏览器端恢复 E2E（普通/共享） | NOT_RUN | 本轮预算给了时间轴与界面，恢复链路仍引用 Round 12 证据 |
| 共享转码音频 E2E | NOT_RUN | 开关默认关闭，生产未启用 |
| 线上 CI | BLOCKED | KJ-R15-002 |
| axe 无障碍自动化 | NOT_RUN | 只做人工核对 |
| 云台 / 分享页 / 小米账号页截图 | NOT_RUN | 未改动，需额外凭据 |
| 生产长期稳定性（>24 小时） | NOT_RUN | 部署后仅观察约 20 分钟 |

---

## 五、复现命令

```bash
# 1) 时间轴（实验室，需插桩版本才看得到计数器；正式版用原子级复核）
py -3 runs/r15/moof_dump.py <container-path-of-segment.mp4>
py -3 runs/r15/ts_probe.py <container-path-of-segment.mp4>

# 2) 导出取消
py -3 runs/r15/export_cancel.py 18760 runs/r15/export-cancel.json

# 3) 预览语义
py -3 runs/r15/preview_semantics.py 18760 runs/r15/preview-semantics.json

# 4) 320 px 溢出与胶囊位置
py -3 runs/r15/overflow320.py
py -3 runs/r15/phone_check.py 18760

# 5) 生产巡检与 WARN 归因
py -3 runs/r12/pr.py run runs/r15/prod_warn.sh
py -3 runs/r12/pr.py run runs/r15/prod_warn_window.sh

# 6) 覆盖
docker run --rm -v "$PWD:/src" -w /src golang:1.26-bookworm sh /src/runs/r15/cover.sh
```

---

## 六、ID → 证据索引

| ID | 证据文件 |
| --- | --- |
| KJ-R14-001 | `runs/r15/moof_dump.py` 输出、`internal/recorder/timeline_test.go` |
| KJ-R14-002 | `internal/source/rtspsource/rtspsource.go`、`runs/r15/ts_probe.py` |
| KJ-R14-003 / KJ-UI-R14-003 | `runs/r15/phone-check.json`、ZIP `interaction-states/` |
| KJ-R13-001 | `internal/httpapi/preview_test.go`、`runs/r15/preview-semantics.json` |
| KJ-R15-001 | `runs/r15/prod_warn.sh` 输出 |
| KJ-R15-002 | `docs/releases/v0.36.15.json` 的 `ci` 段 |
| KJ-R15-003 | `runs/r15/prod-av-before.csv`、`runs/r15/ts_probe.py` |
| 覆盖 | `runs/r15/coverage.txt` |
| 清理 | `docs/audits/CLEANUP-ROUND-15.md`、`cleanup-manifest-round-15.json` |
