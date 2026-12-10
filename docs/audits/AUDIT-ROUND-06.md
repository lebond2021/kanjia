# Round 06 审计报告 — 录像完整性、消费者隔离、索引一致性与发布工程

审计对象：`https://github.com/lebond2021/kanjia`，tag `v0.36.3`（commit `496176b`）
审计时间：2026-12-10，Asia/Shanghai
方法：源码阅读 + 只读生产取证 + 隔离环境故障注入 + 修复前后对照测试。生产上未做任何破坏性操作。

## 1. 结论

本轮确认 **4 个真实缺陷**（1 个会影响真实录像，2 个影响测量与发布工程，1 个是报告结论错误），全部已修复或已给出可执行修正；**3 项外部质疑被证伪或无法复现**；**7 项未验证**，逐条列在第 5 节。

| 编号 | 严重度 | 一句话 | 状态 |
|---|---|---|---|
| KJ-R06-001 | P1 | 普通观看者可以让整台摄像头重连，中断该摄像头所有镜头的录像 | 已修复（v0.36.3）|
| KJ-R06-002 | P2 | 重连计时用"录像字节停止增长"猜断流，把 6.3 秒报成 0.02 秒 | 已修复（v0.36.3）|
| KJ-R06-003 | P2 | `docker/entrypoint.sh` 丢弃参数，`docker run <image> -version` 会启动守护进程并创建空库 | 已修复（`0a66e25`，未随 v0.36.3 镜像发布）|
| KJ-R06-004 | P1（文档）| Round-05 报告"3276 条索引指向缺失文件"是统计口径错误，真实缺失为 0 | 已更正（本报告 §4）|
| KJ-R06-005 | P3 | `check_secrets.py` 把"缺少 docker CLI"当成 finding，导致容器内门禁误判失败 | 已修复（记 SKIP，不记 PASS）|

## 2. 逐项说明

### KJ-R06-001 观看者可以重启摄像头（P1）

- **现象**：v0.36.2 的 `KeyframeAfter`（30 秒）看门狗对**所有**订阅者生效。任意一个观看者落在 GOP 中间、队列满丢帧后进入 `behind`，30 秒内没有关键帧就触发上游会话重启，该摄像头所有镜头一起断流。
- **定位**：`internal/hub/hub.go` 的 `starvedKeyframe()`（无类型过滤）+ `internal/runtime/{live,hls,rtsp,webrtc}.go` 均调用 `Subscribe`。
- **根因**：Hub 只有一种订阅者类型，看门狗无法区分"必须持续收帧的消费者"与"可随时放弃的消费者"。
- **修复**：`Kind` 类型（`KindRecord` / `KindViewer`）、`SubscribeViewer`、`starvedKeyframe` 只统计录像类；四个观看调用点切换。
- **验证**：`internal/hub/consumer_kind_test.go` 8 个用例；去掉过滤后 `TestViewerStarvationNeverRestartsTheCamera` 失败（`upstream opened 2 times, want 1`），恢复后通过。
- **残余风险**：观看者仍消耗 CPU（生产实测 6 个实时转码进程，见 ROUND-06-REPORT §2.4），本轮未隔离 CPU/IO。

### KJ-R06-002 断流测量口径错误（P2）

- **现象**：Round-04 的重连脚本以"`kanjia_recorder_bytes` 是否停止增长"判断断流。该计数器只在**分段闭合**时变化（默认 300 秒），于是 20 次重连报出 `stopped_s` 0.02–0.03 秒、`recover_s` 0.05–0.56 秒。
- **根因**：用"业务落盘量"代替"媒体到达"。
- **修复**：Hub 按会话代次记录上一代最后一帧、本代会话建立、本代第一帧，输出 `media recovered gen=… down_ms=… first_frame_ms=…`。
- **验证**：本地 20 次重连，`down_ms` 566–620、`first_frame_ms` 5711–5874，合计 ≈6.3 秒；同一批数据在旧口径下几乎为 0。
- **残余风险**：`first_frame_ms` 依赖上游首帧延迟，米家与 RTSP 不可比；报告分开写。

### KJ-R06-003 入口脚本丢弃参数（P2）

- **现象**：`docker run --rm kanjia:v0.36.3 -version` 不打印版本，而是输出 `msg=starting … config=/data/config.yaml`、`wrote default config`、`first administrator created`、`storage: identity recorded … overlay`，随后开始监听 :8600。
- **定位**：`docker/entrypoint.sh` 最后一行 `exec … /opt/kanjia/kanjiad -config "$CONFIG"`，完全没有 `"$@"`。
- **根因**：写 entrypoint 时只考虑 compose 场景（无参数），忘了 CLI 透传；而 runbook 的版本检查恰好用 `--entrypoint /opt/kanjia/kanjiad` 绕过了入口脚本，缺陷被掩盖。
- **修复**：有参数时 `exec … /opt/kanjia/kanjiad "$@"`；无参数保持 `-config "$CONFIG"`。验证：`docker run --rm <image> -version` → `kanjia v0.36.3-fix (496176b)`，不再启动服务。
- **残余风险**：修复在 tag 之后（`0a66e25`），v0.36.3 的分发镜像仍带此缺陷；应对方式是使用 `--entrypoint /opt/kanjia/kanjiad`（runbook 已这样写）。不移动已发布 tag。

### KJ-R06-004 "3276 条缺失索引"是统计错误（P1，文档级）

- **原结论**：Round-05 报告"单镜头 3412 行 / 3276 条指向缺失文件（96%）"。
- **复算**：按镜头逐一比对（索引行 vs 该镜头目录下的文件），三个应录像镜头为 3329/3330、3308/3309、3391/3392，**缺失 0**，多出的 3 个是正在写的分段；抽样 2400 个文件全部存在；`quick_check` ok。
- **根因**：用"多天窗口的索引行"除以"单天目录的文件数"，两个集合不同。
- **处理**：不执行任何删除；Round-05 的该结论作废，以 ROUND-06-REPORT §4.1 为准；索引先行删除顺序（v0.36.1）保留作为预防。
- **教训**：对账的分母与分子必须是同一范围（同一镜头、同一时间窗、同一存储根）。

### KJ-R06-005 凭据扫描把缺工具当失败（P3）

- **现象**：`scripts/check_secrets.py --all` 在没有 docker CLI 的环境里返回 1，理由行是 `docker: unavailable (the image sweep did not run)`，门禁因此报 FAIL。
- **根因**：`scan_docker()` 用"返回一条 finding"表达"没能扫"。
- **修复**：`main()` 把以 `docker: unavailable` 开头的条目归入 `skipped`，打印 `SKIP` 行，退出码不受其影响；仍然不会记 PASS（`no findings` 的措辞改为包含 `docker images skipped`）。
- **验证**：容器内 `--all` → `SKIP docker: unavailable` + `6178 item(s) scanned (… docker images skipped …), no findings`，退出 0；主机（有 docker）→ `6180 item(s) scanned (… docker images …), no findings`。

## 3. 被证伪或无法复现的质疑

| 质疑 | 结论 | 依据 |
|---|---|---|
| 生产存在 3276 条指向缺失文件的索引（Round-05 结论）| **证伪** | 只读对账 10028 行 / 10031 文件 / 缺失 0 |
| 观看者在实验室里会被饿死到 `behind` | **未复现** | 1 KB/s 拉 45 秒，`viewers_stalled` 全程 0；ffmpeg 与 socket 缓冲吃掉了数据量 |
| v0.36.3 让 CPU 从 26.7% 涨到 61%（回归）| **不能成立** | 两次采样口径不同（2 小时 vs 5–14 分钟），且 ffmpeg 进程构成不同（3 vs 9）；无同版本对照，故既不能宣称回归也不能宣称改善 |
| 录像与 AI 共享订阅者路径导致"观众拖垮录像" | **部分成立** | 共享路径确实存在，但"拖垮"的具体机制是重连（已修），CPU 竞争仍在（未修） |
| `KeyframeAfter` 会对正常 GOP 摄像头频繁误触发 | **未观察到** | v0.36.2 生产 2 小时 0 次触发；v0.36.3 观察 14 分钟 0 次；样本不足，仍需长跑 |

## 4. 未验证清单（按风险排序）

1. **2 小时 / 24 小时 / 跨天长跑**：v0.36.3 只运行了十几分钟 → INCOMPLETE。判据：`media recovered` 的 `down_ms` 分布、`record_gap` 次数、RSS/pids 趋势。
2. **观看者并发与录像的相互影响**（生产无受控加压，且不应加压）。
3. **米家设备真实的 GOP/IDR 行为**：本次只统计到"v0.36.2 生产 0 次触发"，没有逐设备确认关键帧间隔。
4. **`KeyframeAfter` 误触发率**：需要 ≥24 小时的自然重连样本。
5. **主辅码流**：未实现，未测。
6. **生产 API 层面的新字段**（`/api/cameras/health` 的 `viewers`/`down_ms`）：生产管理员口令未知，未做鉴权访问，只有日志与数据库证据。
7. **`govulncheck`**：本轮未跑（依赖未变），按周期留到下一轮。

## 5. 复现与复核命令

```bash
# 1) 消费者类型隔离（去掉过滤应当失败）
go test -count=1 -run TestViewerStarvationNeverRestartsTheCamera ./internal/hub/
# 2) 真实媒体路径（需要 ffmpeg）
go test -count=1 -run 'TestExtractorDecodes|TestFrameAt' ./internal/decode/ ./internal/runtime/
# 3) 全量 + race
go test -count=1 -p 4 ./...
go test -race -count=1 ./internal/hub/ ./internal/recorder/ ./internal/runtime/ ./internal/store/ ./internal/httpapi/
# 4) 门禁脚本（缺工具记 SKIP）
python3 scripts/check_encoding.py && python3 scripts/check_secrets.py --all && python3 scripts/check_js_syntax.py
# 5) 部署前后检查（读 KANJIA_HOST/USER/SSH_PASS 环境变量）
python3 scripts/deploy_guard.py pre  --baseline /tmp/baseline.json --backup
python3 scripts/deploy_guard.py post --expect-version v0.36.3 --baseline /tmp/baseline.json
# 6) 只读索引对账（不写库）
kjcover -db <data_dir>/data/kanjia.db -lens '<camera>#1' -hours 24
```

## 6. 数字 → 证据索引

| 数字 | 来源文件 |
|---|---|
| 10028 行 / 10031 文件 / 0 缺失 | `runs/r06/index-reconcile-dry.json`、`runs/r06/prod-lens.json` |
| 20/20 重连恢复，`down_ms` 566–620，`first_frame_ms` 5.7 s | `runs/r06/reconnect-20.csv` + 容器日志 `media recovered` |
| 584 PASS / 0 FAIL / 6 SKIP | `runs/r06/test-verbose.log` |
| 6/6 真实媒体测试通过 | `runs/r06/media_tests.sh` 输出（ffmpeg 5.1.9）|
| pre 11 PASS / post 16 PASS | `runs/r06/deploy-baseline-0363.json` + 控制台输出 |
| 二进制 20,749,328 B / sha256 `a2cb8d97…` | `runs/r06/assets/` |
| 镜像 tar 214,054,765 B / sha256 `475bf39d…` | `runs/r06/assets/kanjia-v0.36.3.tar.gz.sha256` |
| 生产 9 ffmpeg / pids 482 / CPU 61% | `runs/r06/prod_sample.sh` 6 次采样 |

## 7. 下一个审计者应当先看什么

1. `docs/audits/ROUND-06-REPORT.md` §2.4 与 §8-T1：9 个 ffmpeg 中 6 个实时转码的归属未查清，这是 CPU 与录像竞争的唯一直接证据。
2. `internal/hub/hub.go` 的 `Kind` 与 `starvedKeyframe`：确认"录像类仍受保护、观看类不再重启上游"的边界没有把录像误降级。
3. `docker/entrypoint.sh` 与镜像构建链：v0.36.3 的分发镜像仍带参数丢弃缺陷，下一个版本必须带上 `0a66e25`。
4. Round-05 报告的 §"3276 条缺失"：已被证伪，任何后续引用都必须以 ROUND-06-REPORT §4 为准。
5. 长跑：只有自然运行十几分钟的证据，任何"稳定"结论都还不成立。
