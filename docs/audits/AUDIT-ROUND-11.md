# Round 11 统一问题登记册

登记范围：本轮生产巡检、源码审计、实验室实验与测试中发现的**全部**问题，含已修、未修、被证伪的历史根因假设、未验证项与未执行检查。
字段固定为：ID / 标题 / 来源 / 环境 / 观察窗口 / 频次 / 预期 / 实际 / 业务影响 / 严重度 / 证据等级 / 证据 / 根因 / 状态 / 修复或建议 / 验收标准。
脱敏说明：真实口令、Token、内网地址、主机名、人脸数据一律不出现；日志片段只保留时间、字段与匿名镜头 ID。

---

## 一、本轮新登记

### KJ-R11-001 普通播放路径没有服务端下界（P1，FIXED）

- **来源**：源码审计 + 实验室复现。
- **环境**：`kanjia:r11e`（v0.36.9-dev），端口 18670，HEVC 1280x720，20 秒 GOP。
- **观察窗口**：2026-12-11 08:40–09:20。
- **频次**：每次冻结观看者进程必现。
- **预期**：观看者停止读取超过 15 秒，服务端结束该响应。
- **实际**：响应保持打开、字节 0，40 秒仍未关闭；`live: session end` 只有在冻结解除后才出现（`dur_ms=40333`）。
- **业务影响**：无头消费者（ffmpeg / RTSP / HLS 转发 / 第三方播放器）永久黑屏且占用连接；浏览器靠自身看门狗掩盖。
- **严重度**：P1。
- **证据等级**：复现确认。
- **证据**：`runs/r11/freeze-ordinary.json`（修复前 `server_closed false`）、`runs/r11/freeze-after2.json`（`closed_at_s 16.13`）；日志 `live: viewer stalled, closing the stream waited=15s bytes=0` 跟随 `session end reason=starved`；代码位置 `internal/runtime/live.go` 的 `videoSink` 与关键帧跳过分支。
- **根因**：`videoSink` 自己吸收背压并跳到下一个关键帧，hub 端看不到丢弃，`behindSince` 永不置位，`ViewerKeyframeWait` 无从触发。
- **状态**：FIXED（v0.36.9）。
- **修复**：`liveStallBound = 15s` + 关键帧写入 `context.WithTimeout` + 两条分支先 `cancel()`。
- **验收标准**：冻结观看者后 ≤20 秒内响应结束且 `reason=starved`；解除冻结后客户端重连能起播；录像与其他观看者不受影响。（本轮实测 16.13 秒，重连与录像均正常）

### KJ-R11-002 共享播放路径 `io.Copy` 无界（P1，FIXED）

- **来源**：源码审计 + 单元测试。
- **环境**：同 KJ-R11-001，开启 `--shared`。
- **观察窗口**：09:00–09:25。
- **频次**：慢消费者必现。
- **预期**：慢观看者被关闭，其他观看者继续。
- **实际**：`io.Copy` 一直阻塞，协程与连接不被 reclaim。
- **业务影响**：一个慢客户端可长期占用 goroutine 与 fd；无上限黑屏。
- **严重度**：P1。
- **证据等级**：复现确认（单元级）+ 生产者退出实验室。
- **证据**：`internal/runtime/live_shared_stall_test.go` 三个用例；`runs/r11/kill-shared.json`（两观看者 0.22 s 内 EOF，新观看者 1.25 s 起播，pid 302→400）。
- **根因**：无写超时、无字节预算。
- **状态**：FIXED（v0.36.9）。
- **修复**：`copyBoundedWithin`（32 KB 分块 + 15 秒界）+ `deadlineWriter`。
- **验收标准**：慢观看者在 15–20 秒内以 `errWriteStalled` 结束；其他观看者与录像不受影响；新观看者 3 秒内起播。
- **残余风险**：socket 级阻塞在回环环境里被内核缓冲吸收（9–12 MB），实验室无法用它复现，只能用杀死生产者与单元测试证明。

### KJ-R11-003 共享生产者失败时先释放等待者再失败客户端（P2，FIXED）

- **来源**：`go test -race ./internal/livetx`。
- **环境**：golang:1.26-bookworm，`-race -count=1`。
- **观察窗口**：2026-12-11 09:36。
- **频次**：竞争窗口内偶发（本轮 1 次 FAIL）。
- **预期**：生产者启动失败时，等待 `Audio(ctx)` 的客户端立即拿到错误。
- **实际**：部分客户端读到 `audio=false, err=nil`，误报"视频-only"。
- **业务影响**：观看者会被告知"没有声音"，实际是编码器根本没起来（诊断信息错误）。
- **严重度**：P2。
- **证据等级**：复现确认（`-race`）。
- **证据**：`livetx_test.go:477: audio question succeeded for an encoder that never started`；`runs/r11/race.txt`。
- **根因**：`producer.run()` 里 `close(p.spawned)` 早于 `p.stop(err)`。
- **状态**：FIXED。
- **修复**：失败路径先 `stop()` 再 `close(spawned)`，并加注释说明顺序不可交换。
- **验收标准**：`-race` 连续运行 3 次无该 FAIL；新增用例语义不变。

### KJ-R11-004 启动日志谎称共享转码 "video only"（P3，FIXED）

- **来源**：源码审计。
- **证据等级**：源码推断。
- **预期**：日志描述实际能力。
- **实际**：音频已经承载，日志仍写 "prototype, video only"。
- **严重度**：P3。
- **状态**：FIXED。
- **修复**：`live: shared transcode enabled` + `audio` 与 `hint` 字段。

### KJ-R11-005 自测探针把自己的命令行算成 ffmpeg 进程（P2 证据质量，FIXED 方法）

- **来源**：本轮生产巡检自查。
- **环境**：生产容器（镜像内无 `ps`），`/proc/<pid>/cmdline` 扫描。
- **观察窗口**：2026-12-11 08:05。
- **频次**：只要探针命令行里出现 `ffmpeg` 字样就必现。
- **预期**：计数只统计真实 ffmpeg 进程。
- **实际**：扫描器自身被计入，报出 `ffmpeg=4 x264=1`，真实是 3 个动作解码器、0 个观看转码。
- **业务影响**：无业务影响，但会让"观看者数量 / 资源结论"整体偏高——Round 10 的"10 个 ffmpeg、7 个 libx264"就是这样来的。
- **严重度**：P2（证据质量）。
- **证据等级**：生产确认。
- **证据**：`/proc/34,36,37` 全为 `-err_detect explode … -vf fps=2,scale=960:960`；`/proc/8913` 为扫描器脚本本身。
- **根因**：匹配串出现在自己的脚本里。
- **状态**：FIXED（方法）。
- **修复**：只统计"第一 argv == ffmpeg"的进程，并排除 `$$`。
- **验收标准**：无观看者时计数为 3；开 1/2/3 个观看者分别为 4/5/6。

### KJ-R11-006 共享转码单观看者比独立更贵（P2，OPEN）

- **来源**：冷/热分离测量。
- **环境**：`kanjia:r11e`，HEVC 1280x720，20 秒 GOP。
- **观察窗口**：09:15–09:40。
- **频次**：稳定态每格一次采样。
- **预期**：单观看者共享不明显回退。
- **实际**：1 观看者 67.84% vs 独立 56.03%（+21.1%）；2 观看者 76.14% vs 72.02%（+5.7%）；3 观看者 59.26% vs 164.98%（−64.1%，x264 数 1 vs 3）。
- **业务影响**：单用户场景启用共享只会更费 CPU。
- **严重度**：P2。
- **证据等级**：复现确认（单次采样，噪声 ±20 点）。
- **证据**：`runs/r11/coldwarm-shared.json`、`runs/r11/coldwarm-independent.json`。
- **根因（假设，未证实）**：fan-out 拷贝 + mux + 初始化段广播的固定成本大于单个 x264 的边际成本；**未做**分解实验。
- **状态**：OPEN。
- **建议**：按观看者数量决定路径（≥2 才共享），或查清固定成本。
- **验收标准**：单观看者稳定态 ≤ 独立路径 +5%，且 3 观看者仍 ≥30% 收益。

### KJ-R11-007 共享路径音频未端到端验证（P2，NOT VERIFIED）

- **来源**：本轮实现。
- **预期**：带音频的请求在共享路径上音画同步。
- **实际**：合成流无音轨（`audio=false` 是真话）；真实米家流有音频但生产 7 小时内没有观看者。
- **严重度**：P2。
- **证据等级**：未验证。
- **证据**：`internal/livetx` 4 个音频用例 PASS；真实 Chrome 播放 PASS（无声）。
- **状态**：NOT VERIFIED。
- **验收标准**：真实米家流 + 共享开启，播放器报告有音轨且音画偏差 <100 ms，录像画质不变。

### KJ-R11-008 record_gap 端到端未验收（P1 验收缺口，NOT RUN）

- **来源**：brief §九 D1。
- **环境**：生产 v0.36.8，7 小时窗口。
- **预期**：在线但视频停写 ⇒ 45–105 秒内 `record_gap` 报警并在恢复后 resolve。
- **实际**：7 小时内 `record_gap 0`、`alerts: record gap 0`（没有误报，也没有机会检验）。
- **业务影响**：真实停录是否会被及时告警，仍无生产级证据。
- **严重度**：P1（验收）。
- **证据等级**：单元级。
- **证据**：`internal/runtime/alerts_live_test.go` 三个用例；Round 10 的 80.2 秒实测是 `camera_offline`，不是 `record_gap`。
- **状态**：NOT RUN（理由：无安全注入缝；生产注入属禁止项；`recStatsOverride` 是测试钩子，不能带到生产可达路径）。
- **建议**：给测试构建加 `-test-hook record-stall`，或用测试专用 adapter，把实验做完整。

### KJ-R11-009 历史 `camera_offline` id=16 仍为 OPEN（P3，DEFERRED）

- **来源**：生产库只读查询。
- **证据**：`alerts` 表 `id=16 kind=camera_offline subject=806888cf6fd24e07 first=1796350599340 last=1796352699527 count=63`，该镜头已被删除。
- **状态**：DEFERRED（生产数据未经清理授权，不擅自改动）。
- **备注**：未来删除路径已在 Round 10 修复（`subject_deleted`）。**不再把它当新缺陷反复登记。**

---

## 二、继承问题的状态变化

| ID | 上轮状态 | 本轮状态 | 依据 |
| --- | --- | --- | --- |
| KJ-R07-001（观看者掉队黑屏） | 服务端有界（单元级） | **FIXED（实验室端到端）** | KJ-R11-001/002；冻结进程 16.13 秒关闭；真实 Chrome 重连起播未完成，故浏览器侧仍为 PARTIAL |
| KJ-R07-005（每观看者一个 x264） | OPEN | **OPEN（已有可控方案，默认关闭）** | 共享路径 3 观看者 −64.1%，单观看者 +21% |
| KJ-R07-009（`LastSegmentEnd` 陈旧读取） | OPEN | **OPEN** | 本轮未自然复现；7 小时窗口内 `record_gap 0` |
| KJ-R09-001（HEVC POC） | OPEN（INCOMPLETE） | **INCOMPLETE** | 未取得新 A/B；生产 7 小时 0 条但无观看者 |
| KJ-R09-002（删除镜头的历史告警） | FIXED（未来路径） | **FIXED（未来路径）+ id=16 DEFERRED** | 见 KJ-R11-009 |
| KJ-R09-003（AI 与录像耦合） | DISPROVED | **DISPROVED（回归用例未写）** | 复审已撤销 `KindAI` 要求 |
| KJ-R10-001（长 GOP 首帧宽限不可达） | FIXED | **FIXED（生产 7 小时无重连）** | `delivered` 标志；生产 `forcing reconnect 0` |
| KJ-R10-002（`-fflags nobuffer`） | FIXED | **FIXED** | 生产 7 小时 `Could not find ref 0` |
| KJ-R10-003（DTS 非单调） | OPEN（P3） | **FIXED（探针）/ DISPROVED（产品）** | 12 段实测 + `-c copy` 0 警告 |

---

## 三、被证伪的假设

| 编号 | 假设 | 证伪方式 |
| --- | --- | --- |
| D1 | "录像 DTS 非单调，录像器时间戳有缺陷" | 12 段 `dts_dup/back/pts_lt_dts` 全 0；`-c copy` 导出 0 警告 |
| D2 | "开 GOP 必然产生固定 4 条 POC 错误" | 连续解码 0 条、从 CRA 起播 0 条；4 条来自断链（Round 10 结论，本轮沿用） |
| D3 | "Round 10 的 10 个 ffmpeg / 7 个 x264 是真实观看者数" | 探针把自身计入（KJ-R11-005）；真实为 3 + N |
| D4 | "共享转码必然省 CPU" | 单观看者 +21%、两观看者 +5.7% |
| D5 | "80.2 秒是 record_gap 的检测延迟" | 那条告警是 `camera_offline` |
| D6 | "冻结共享编码器可以模拟单观看者卡死" | 一个生产者服务所有观看者，冻结等于全体卡住；正确手段是杀死生产者或单元级 `stuckWriter` |

---

## 四、未验证 / 未执行

1. record_gap 端到端（KJ-R11-008）。
2. 浏览器视角的完整恢复链（看门狗 vs 服务端关闭的先后）。
3. 共享路径音频端到端（KJ-R11-007）。
4. 共享路径多用户权限与隐私遮罩实测。
5. MISS 低帧率（1/5/10/15 fps）稳定判据边界。
6. `TestWriteNeverBlocksOnAStuckDecoder`。
7. 桌面播放器（VLC/MPV）回放真实录像。
8. 真实 Chrome 回放整段录像与跨分段导出。
9. govulncheck、GitHub Actions 在线 CI。
10. 24 小时 / 跨天长跑（生产自然累计 7 h 8 m）。
11. 主辅码流原型。

---

## 五、复现命令

```sh
# 普通路径掉队（冻结观看者自己的 ffmpeg，15 秒界后响应结束）
py -3 runs/r11/freeze.py 18670 <labpw> 40 h264

# 共享生产者退出：两个观看者在 0.22 秒内同时 EOF，新观看者由新生产者起播
py -3 runs/r11/kill_shared.py 18670 <labpw> h264

# 冷/热对照（先跑 --shared，再重建实验室去掉 --shared 跑独立臂）
py -3 runs/r11/coldwarm.py 18670 <labpw> shared runs/r11/coldwarm-shared.json
py -3 runs/r11/coldwarm.py 18670 <labpw> independent runs/r11/coldwarm-independent.json

# 时间戳：正确做法是 -c copy，不是 -f null
ffmpeg -v warning -i SEGMENT.mp4 -c copy -video_track_timescale 90000 -f mp4 -y /dev/null

# 覆盖率（当前版本窗口）
go run ./cmd/kjcover -db runs/r11/kanjia-r11.db -from 2026-12-10T17:05:45Z -to 2026-12-11T01:51:46Z
```

---

## 六、编号 → 证据索引

| ID | 关键证据 |
| --- | --- |
| KJ-R11-001 | `runs/r11/freeze-after2.json`、`internal/runtime/live.go` 的 `liveStallBound` |
| KJ-R11-002 | `runs/r11/kill-shared.json`、`internal/runtime/live_shared_stall_test.go` |
| KJ-R11-003 | `runs/r11/race.txt`（修复前 FAIL 行）、`internal/livetx/livetx.go` 的 `run()` |
| KJ-R11-004 | `internal/runtime/runtime.go` 启动日志 |
| KJ-R11-005 | `/proc/34,36,37` vs `/proc/8913` 的 cmdline |
| KJ-R11-006 | `runs/r11/coldwarm-shared.json` / `-independent.json` |
| KJ-R11-007 | `internal/livetx/livetx_test.go` 音频用例、`runs/r11/browser-shared.json` |
| KJ-R11-008 | `internal/runtime/alerts_live_test.go` |
| KJ-R11-009 | `runs/r11/db-report.txt` |
