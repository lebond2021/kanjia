# Kanjia NVR Round 04 审计报告：媒体管线与录像可靠性

面向外部复审。本文只记录**以源码和可复现证据核实过**的问题：确认的缺陷、被判为不成立的怀疑、仍然无法在本环境验证的部分。每一条给出定位（文件:函数或行）、复现方式、判定依据；没有证据的猜测一律标注为“未确认”。

- 基线：`f9911af`（v0.35.1）+ 未提交工作区，`git describe` = `v0.35.1-dirty`
- 方法：源码静态审读 → 本地媒体实验室复现 → 最小修复 → 回归测试 → 前后对比
- 实验室：`ffmpeg lavfi → MediaMTX 1.11.3 → Kanjia`，容器内网；**不接触任何真实设备或生产环境**
- 原始数据：`docs/audits/round-04/*.csv`、`docs/audits/round-04/media-callchain.md`、`docs/audits/round-04/model-identity-audit.md`
- 主报告：`docs/audits/ROUND-04-REPORT.md`（16 节，含门禁表与双轨结论）

## 1. 审计范围与结论

### 1.1 范围

| 域 | 覆盖内容 |
|---|---|
| 媒体链路 | `internal/source/*`、`internal/hub`、`internal/decode`、`internal/recorder`、`internal/runtime`（采集、共享、解码、落盘、时间戳） |
| 数据一致性 | 存储身份（B1）、模型身份（B2）、幂等与租约（B3）、取消语义（B4）、对账（B5） |
| 工程与安全 | 凭据扫描扩面、pre-commit 钩子、CI 门禁、发布资产 |
| 性能 | 1/4/8 路合成流基准、100 轮重连、30 分钟长跑 |

**不在范围**：真实米家设备、生产环境、真实人脸数据、正式发布动作（打标签/推送/部署）。

### 1.2 结论

| 项 | 数量 | 状态 |
|---|---|---|
| 确认缺陷 | 14 | 2 个 P0、8 个 P1、4 个 P2，**全部已修复并有验证** |
| 被证伪或部分成立的怀疑 | 6 | 记录为“已知差异/未实现/口径限制”，未按缺陷处理 |
| 无法在本环境验证 | 7 | 见 §4，不得当作已通过 |
| 发布结论 | — | **NO-GO**：阻塞在生产侧（凭据轮换、真机、带载、长跑），不在代码侧 |

分级口径：**P0** = 录像/数据实际不可用或不可信；**P1** = 数据一致性、可观测性或并发正确性缺陷，会在特定条件下产生错误结果；**P2** = 语义缺失或工程隐患，不直接产生错误数据。

## 2. 发现清单

### 2.1 KJ-R04-001（P0）RTSP 摄像头录像永远无法开始

- **现象**：摄像头在线、AI 有事件、`/metrics` 里 `recorder_segments_total` 有增长，但 `data/recordings` 下一个文件也没有；日志每 2 秒一条 `recorder write failed … no parameter sets in keyframe`。
- **定位**：`internal/source/rtspsource/rtspsource.go`（ffmpeg 参数）、`internal/media/nal.go` `ParamSets`、`internal/recorder/recorder.go` `open`。
- **根因链**（逐级验证）：
  1. `recorder.open` 调 `media.ParamSets(f.Codec, f.Data)`，找不到 SPS/PPS 就拒绝开段；
  2. `ParamSets` 只在**访问单元内部**按 Annex-B 起始码找 NAL 7/8；
  3. 源端用 `-c:v copy -f h264`：RTSP 的 SPS/PPS 在 SDP 里，ffmpeg 把它放进 extradata，而 **raw h264/hevc muxer 不写 extradata**；
  4. 实测一段 1617 个 NAL 的抓包，直方图 `{1:1584, 5:33}`，**SPS 0、PPS 0**；同一路加 `-bsf:v dump_extra=freq=keyframe` 后 `SPS 2、PPS 2`。
- **修复**：抽出 `ffmpegArgs(codec media.Codec) []string`，在 `-f <muxer>` 前插入 `-bsf:v dump_extra=freq=keyframe`，保持 `-c:v copy` 不变（不解码、不转码）。
- **验证**：`TestArgsPutParameterSetsBeforeEveryKeyframe`、`TestArgsPickTheMuxerThatMatchesTheCodec`、`TestArgsUseTheConfiguredTransport`；实验室 40 秒 A/B —— 修前 `segments_after_40s=0, parameter_set_errors=18`，修后 `segments_after_40s=1`，首段 `ffprobe` = `h264,1280,720 / opus / 35.499367`。
- **残余风险**：只验证了 RTSP；MIoT/MISS 的上游是否也走 raw muxer 未测（它们的参数集由库层给出，见 §4）。

### 2.2 KJ-R04-002（P0）H.264 镜头永不出帧

- **现象**：同一台 NVR，HEVC 镜头有移动事件，H.264 镜头 9 分钟内 `kanjia_motion_frames_total = 0`，而 hub 已投递 10912 帧、录像分段已产生 9 个。
- **定位**：`internal/decode/decode.go` `run`。
- **根因**：解码器硬编码 `-f hevc -i pipe:0`。ffmpeg 的 hevc 解复用器**不会拒绝** H.264 字节，它会把数据吞掉、不产出图像，于是提取器零帧且无报错；而 `cmd.Stderr` 写入的 `tailWriter` 从未被读取，唯一日志是 `decode: ffmpeg exited, restarting`。
- **附带发现**：解码器在**任何访问单元到达之前**就启动 ffmpeg，配合 `-fflags nobuffer`（关闭探测缓冲），ffmpeg 可能卡在 `Cannot determine format of input stream 0:0 after EOF`。探测矩阵：`plain → 11520000 字节`、`nobuffer → 0`、`explode → 11520000`、`nobuffer+explode → 0`。这解释了“解码器进程活着但永远不出帧”的第二种表现。
- **修复**：新增 `first(ctx)` 先取首个访问单元，用 `media.Sniff` 选 `h264`/`hevc` 解复用器；把首包先写进管道再排空队列（避免从 GOP 中间开始解）；`Wait()` 失败时把 stderr 尾行带进错误。
- **验证**：`TestExtractorDecodesH264`、`TestExtractorDecodesHEVC`（把解复用器改回固定 `hevc`，H.264 用例 25 秒后失败）；实验室 90 秒 A/B —— 修前两路 0 帧 / 0 事件 / 0 段，修后 H.264 158 帧 3 事件 1 段、HEVC 160 帧 3 事件 1 段；120 秒复跑 220 / 218 帧。
- **残余风险**：只覆盖 H.264/H.265；其他编码（如 MJPEG）仍会走默认分支，行为等同修复前。

### 2.3 KJ-R04-003（P1）任一路重连会切断全站录像

- **定位**：`internal/recorder/recorder.go` `Manager.Reset`、`internal/runtime/runtime.go` `consume`。
- **根因**：`consume` 收到任意摄像头的 `ev.Reset` 就调 `r.rec.Reset()`，而 `Reset()` 会关闭**所有**摄像头的当前分段。一路网络抖动 → 全站录像被切成碎片。
- **修复**：新增 `Manager.ResetLens(lens string)`，只关该镜头；`consume` 改为按 `c.lenses` 逐个重置。
- **验证**：`TestResetLensLeavesOtherCamerasAlone`；把实现临时改回 `m.Reset()`，测试报 `closed segments = [camB#1 camA#1], want only camA#1`。

### 2.4 KJ-R04-004（P1）录制器无锁却被并发调用

- **定位**：`internal/recorder/recorder.go`。
- **根因**：类型注释自称 “not safe for concurrent producers”，但调用方至少有四处：采集泵 `Write`、HTTP `NoteMotion`/`SetLens`、回扫 `OpenSegment`、重连 `Reset`。
- **修复**：`Recorder` 增加 `mu`；`Write`/`SetMode`/`NoteMotion`/`Stats` 加锁；`Close` 变成 `closeLocked` 的加锁包装；`OpenSegment` 通过新的 `Segment()` 取快照；`SetLens` 在管理器锁外关闭。
- **验证**：全量 `-race`（store 111.8 s、runtime 22.1 s、httpapi 54.3 s、hub 2.0 s）无 DATA RACE。
- **说明**：加锁把 `OnSegment`（一次 SQLite 插入）留在锁内，是刻意的取舍——“文件已关”与“行已写”对每个调用方是一步；代价是写库慢时采集泵会被拖住，已在 §16.3 记为债务。

### 2.5 KJ-R04-005（P1）刷盘失败被记成正常分段

- **定位**：`internal/recorder/recorder.go` `finish`。
- **根因**：`Sync`/`Close` 的错误被折叠进 `Reason`，而 `Reason` 只表达“为什么关段”（rotate/idle/gap），于是磁盘写失败在库里看起来和正常轮转一样。
- **修复**：`SegmentInfo.Error` 单独记录（`sync: …` / `close: …`），`Reason` 保持原语义；新增 `segment_errors` 计数与警告日志；`segments` 表新增 `error` 列，`persistSegment` 写入。
- **验证**：`TestSegmentFlushFailureIsReported`（关闭底层文件后 `Close("rotate")`，断言 `Error` 含 `sync`、`Reason` 仍为 `rotate`、计数为 1）。

### 2.6 KJ-R04-006…009（P1/P2）模型身份的四连缺陷

详见子报告 `docs/audits/round-04/model-identity-audit.md`（209 行，含调用点与 SQL）。

| ID | 问题 | 修复 |
|---|---|---|
| 006 | 升级时把未知来源的旧特征直接盖上新指纹，状态显示“已确认” | 未确认时进入 `legacy` 状态，只匹配已确认向量；新增管理员接口 `POST /api/faces/model/adopt` 显式确认 |
| 007 | 指纹未知时 `KnownFaces` 退化为按名称匹配（`(? = '' OR f.model_fp = ?)` 恒真） | 未知身份只匹配 `model_fp = ''` 的向量，不再跨空间比较 |
| 008 | 登记时若维度相同就复用候选向量，再盖新指纹，持续制造“假指纹”行 | 一律重新提取特征 |
| 009 | 同名换模型后被隔离的特征，重建永远选不到（只按 `model` 过滤） | `FacesWithOtherModel` 增加 `OR model_fp <> ?` |

- **验证**：`TestUnknownIdentityMatchesOnlyUnverifiedVectors`、`TestLegacyStateKeepsMatchingUntilConfirmed`、`TestStaleFacesIncludeSameNameOtherFingerprint`、`TestFaceModelStateRoundTrips`。
- **未验证**：运行时分支（`registerFaceModelIdentity`、`AdoptFaceModelIdentity`）需要真实 ONNX 识别器，本环境没有模型文件。

### 2.7 KJ-R04-010（P1）存储身份在第一次写分段时才建立

- **定位**：`internal/runtime/storage_guard.go`（旧实现）。
- **根因**：基线只存在内存，且 `if r.storage.info == nil || path != root { adopt }`——重启后挂错盘，第一次写分段就会把错误磁盘**采纳**为可信；`rememberStorageRoot()` 又在解码成功后调用，于是“能解码”等于“重新认可”。
- **修复**：新增 `storage_identity` 表持久化 `source/fstype/mount_point`；启动时比对，不一致即拒写（`recorder` 的 `RootCheck` 直接拒绝开段）；设备号变化（重启后 major/minor 重排）视为同一卷；管理员可通过 `AdoptStorageVolume` 显式换卷。
- **验证**：`TestStorageGuardSurvivesARestart`、`TestStorageGuardIgnoresRenumberedDevices`、`TestStorageGuardRecordsTheFirstVolume`、`TestMovedVolumeClassifiesAsMountMissing`、`TestParseMountInfoPicksTheLongestMountPoint`；`TestRootCheckBlocksASegmentOnAnotherDisk`。

### 2.8 KJ-R04-011（P2）hub 上游会话不受 Runtime 生命周期约束

- **定位**：`internal/hub/hub.go` `startLocked`。
- **根因**：会话 ctx 是 `context.Background()`，关停只能等最后一个订阅者 `Close()`；一个泄漏的订阅者会让 `hub.Close()` 的 `wg.Wait()` 吃满超时。
- **修复**：`Options.Ctx`，由 Runtime 传入 `r.ctx`；nil 时保持旧行为。
- **验证**：`go test ./internal/hub/ ./internal/runtime/` 通过（1.0 s / 8.5 s）。

### 2.9 KJ-R04-012（P2）没有“取消”语义

- **定位**：`internal/runtime/face_scan.go`（旧实现）、`internal/store/face_scan_tasks.go`。
- **根因**：只有 pause/resume；用户取消与进程退出都表现为 `pending`，恢复后又会跑。
- **修复**：`CancelFaceScanTasks` 把待办置为 `failed` + `last_reason=cancelled` 并清空认领；`RetryFailedFaceScanTasks` 在“重试全部”时排除 `cancelled`；HTTP `POST /api/faces/scan/cancel`；审计日志 `faces.scan_cancel`。
- **验证**：`TestCancelledRowsStayCancelled`（取消后不可认领、恢复不复活、“全部重试”不复活、显式重试才回来）、`TestFaceScanCancelReportsWhatItDropped`、`TestFaceScanNeedsWriteAccess`（viewer 403、只读 key 403）。

### 2.10 KJ-R04-013（P2）pre-commit 钩子从未启用

- **定位**：`.githooks/pre-commit`、git 本地配置。
- **根因**：`git config --get core.hooksPath` 为空，钩子文件存在但从不执行。
- **修复**：设置 `core.hooksPath=.githooks`；`check_secrets.py --hook` 自检；钩子改为逐个候选解释器**实际试跑**（`python3` / `py -3` / `python`），因为 Windows 的 `py` 必须带 `-3`，`command -v` 通过不代表能跑。
- **验证**：在仓库根暂存一个含 `password = "…"` 的探针文件，`git hook run pre-commit` → **exit 1**，输出 `1 finding(s) in staged files … assigned-secret`；随后取消暂存并删除探针。

### 2.11 KJ-R04-014（P2）脚本硬编码初始化口令

- **定位**：`runs/r03/soak.py:30`。
- **根因**：一次性脚本把实验室初始化口令写成了字面量；`runs/` 虽被 gitignore，但仍在工作区与产物里。
- **修复**：改为 `os.environ.get("KANJIA_INITIAL_PASSWORD")` 或随机生成；`check_secrets.py --assets` 覆盖 `runs/` 与 `dist/`。
- **验证**：`check_secrets.py --all` → 6112 项、0 命中。

## 3. 被证伪或部分成立的怀疑

| # | 怀疑 | 判定 | 依据 |
|---|---|---|---|
| 1 | 米家 MISS 与 RTSP 一样共享一路会话 | **不成立** | RTSP/MIoT 是一摄像头一条会话（`runtime.go:522` + `hub.go:325-346`）；MISS 是每通道一条客户端连接（`misssource.go:143-149`）。协议差异，不是缺陷 |
| 2 | 主辅码流可按消费者选择 | **不成立** | `Role` 字段写了但没人读，实际清晰度是 `min(lens.Quality)` 全通道广播（`runtime.go:428-429`）。属功能未实现 |
| 3 | 重连会污染时间戳，导致录像错位 | **不成立** | PTS 一律取到达时间，录像侧自维护 `dts` 累加器，重连以 `Close("gap")` 收尾（`recorder.go:364-368`），不会把两段拼成一个坏文件 |
| 4 | 慢订阅者会拖垮录像 | **部分成立** | 录像确实走同一订阅者路径（`runtime.go:609`），但队列满时丢帧跳到下一关键帧、不阻塞发布者（`hub.go:597-624`）：不会拖垮别人，但**会自己丢帧** |
| 5 | 模型指纹能解决模型替换问题 | **部分成立** | 能识别“文件内容变了”，但升级路径曾在未知来源时直接盖章（KJ-R04-006）；指纹本身不重算旧特征 |
| 6 | CI 的凭据扫描能防住泄漏 | **部分成立** | 防的是“提交里带口令”，防不住已经进入历史的凭据；历史里两条记录仍需先轮换口令再谈清理 |

## 4. 未验证 / 无法在本环境验证

1. **真实米家设备**：MISS/MIoT 会话、云端鉴权、P2P 打洞全部未接触生产设备；所有“米家”结论来自源码。
2. **真实模型**：仓库不含 `.onnx`，实验室没有识别器；模型身份的运行时分支只有 store 层测试。
3. **带载下的实时性能**：配对负载（A0–D1）未做；1/4/8 路合成流只说明“这条路径通”，不代表真实摄像头码率分布。
4. **生产升级与回滚**：迁移与 `VACUUM INTO` 备份在隔离库验证过，生产未执行。
5. **2 小时 / 24 小时长跑**：只有 30 分钟（4 路，1794 s）；长时间泄漏未证明。
6. **重连循环**：100 轮中 55 轮测到完整两段，45 轮因采样间隔看不到“停止”——**测量口径限制**，不推算、不补齐。
7. **浏览器端**：E2E 覆盖的是 Round 03 的人脸设置页；媒体页与摄像头健康页没有浏览器级用例。

## 5. 给下一位审计者的复核清单

```bash
# 1) 编码与凭据（应 0 命中）
py -3 scripts/check_encoding.py
py -3 scripts/check_secrets.py --all

# 2) 全量门禁（容器内；缺 node/ffmpeg/docker 记 SKIP，不记 PASS）
docker run --rm -v "$PWD:/src" -w /src golang:1.26-bookworm sh scripts/gate.sh

# 3) 两个 P0 的回归
go test -run 'TestArgs|TestExtractorDecodes' ./internal/source/rtspsource/ ./internal/decode/
go test -run 'TestResetLens|TestSegmentFlush' ./internal/recorder/

# 4) 数据一致性
go test -run 'TestStorageGuard|TestMovedVolume|TestParseMountInfo' ./internal/runtime/
go test -run 'TestUnknownIdentity|TestLegacyState|TestStaleFaces' ./internal/store/
go test -run 'TestCancelledRowsStayCancelled' ./internal/store/
go test -run 'TestFaceScanCancel|TestFaceFilesReconcile' ./internal/httpapi/

# 5) 实验室复现（合成流，不需要真实设备）
py -3 scripts/testing/medialab.py up --streams 4 --port 18610
py -3 scripts/testing/medialab.py reconnect --cycles 20
py -3 scripts/testing/medialab.py down

# 6) 缺口报告
go run ./cmd/kjcover -db <db> -hours 6
```

复核时重点看四件事：

1. `rtspsource.go` 与 `decode.go` 的改动是否**最小**（有没有顺手改解码/转码语义）。
2. `recorder` 加锁后，`OnSegment` 在锁内是否可接受（写库慢会不会拖住采集）。
3. `KnownFaces` 在 `fp=''`、`legacy`、`changed` 三种状态下的语义是否与发布说明一致。
4. 报告里每个数字能否在 `docs/audits/round-04/*.csv` 找到对应行。

## 6. 数字索引

| 结论 | 出处 |
|---|---|
| RTSP 40 秒 A/B | `ROUND-04-REPORT.md` §10；原始脚本 `runs/r04/rtsp_ab.py`（未入库） |
| H.264/HEVC 90 秒与 120 秒 A/B | `ROUND-04-REPORT.md` §10 |
| 1/4/8 路基准 | `docs/audits/round-04/bench-{1,4,8}.csv` |
| 100 轮重连 | `docs/audits/round-04/reconnect.csv` |
| 30 分钟长跑 | `docs/audits/round-04/soak.csv` |
| 测试计数 551 PASS / 0 FAIL / 6 SKIP | `ROUND-04-REPORT.md` §16.2 |
| 镜像与二进制摘要 | `ROUND-04-REPORT.md` §16.4 |

## 7. 对下一轮的审计建议

1. **先审“录像优先”改造，再谈性能**：本轮只证明了录像会自己丢帧，没有改队列策略；下一轮若改，必须给出“实时画面不受影响”的对照数据。
2. **把 45/100 的测量盲区当问题审**：要求用事件时间戳（而非字节计数）重做重连检测，否则“恢复时间”始终只有一半样本。
3. **审真实设备只读观测**：MISS/MIoT 的所有结论仍是源码推断，需要一次只读的真机会话（不注入故障）来证实或推翻。
4. **审模型身份时要求端到端**：store 层测试不能证明运行时分支正确，必须有一份真实模型文件跑一次“换文件—隔离—确认”。
5. **发布门禁不要看本轮的门禁表**：本轮 12 项 BLOCKED/NOT RUN 是授权缺失，不是通过。
