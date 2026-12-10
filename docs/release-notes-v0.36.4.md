# v0.36.4 — 掉队的观看者从缓存恢复，开 GOP 起播不再花屏

发布日期：2026-12-10
构建 commit：`7eb47cc`
上一版本：v0.36.3（`496176b`）

本轮没有新功能。两个修复都来自生产日志与本地可复现实验：一个是"看画面的人卡住以后永远黑屏"，一个是"点开实时预览，第一秒是花的"。另外补齐了把 FFmpeg 进程从日志里对上号的能力，并把本地测试容器的资源上限真正落到 `docker run` 参数上。

## 一、观看者掉队后从缓存 GOP 恢复（KJ-R07-001，P1）

**现象**：v0.36.3 修好了"观看者不能重启摄像头"，但代价是观看者掉队后只能等下一个关键帧。米家摄像头只在会话建立时发一个 IDR，之后可能几小时都不再发。于是浏览器端表现为：画面卡住 → 播放器自动重连 → 重连后又卡住，服务端 `kanjia_hub_viewers_stalled` 长期大于 0，而录像一切正常。

**根因**：`internal/hub/hub.go` 里 `behind` 标记只在关键帧到达时清除。录像消费者有关键帧看门狗兜底（30 s 无关键帧就重连上游），观看者没有——因为观看者不允许触发上游重连。

**修复**：新增 `Options.ViewerReseedAfter`（默认 2 s）。观看者掉队超过这个时间，Hub 把缓存 GOP（每个镜头 16 MiB 环形缓冲）重放进该订阅者的队列，等价于播放器重连后拿到的东西；**完全不碰摄像头会话**，所以不会造成录像缺口。若缓存的 GOP 装不进该订阅者的队列，则直接断开这个订阅者，让播放器重连并从同一份缓存重新播种——半个 GOP 比一次重连更糟。

同时新增 `FirstKeyMS`：本代会话从建立到产出**可解码关键帧**的耗时。之前的 `first_frame_ms` 只说明"有字节到达"，而开 GOP 流可以先送帧、后送可解码的关键帧。

## 二、开 GOP HEVC 实时转码从 CRA 起播（KJ-R07-002，P2）

**现象**：生产 6 小时窗口内 `[hevc] Could not find ref with POC n` 出现 24 次，全部来自实时预览会话；用户侧就是"点开先花一秒"。

**根因**：`media.Classify` 把 CRA/BLA 也判为关键帧——这对录像是对的（CRA 是合法随机接入点）。但解码器从 CRA 接入时，紧随其后的 RASL 前导图像引用了接入点之前的帧，解码器拿不到，于是报 `Could not find ref` 并输出错误图像，直到下一个 IDR。

**修复**：`internal/media/nal.go` 新增 `IsOpenGOPStart`（仅 H.265 的 CRA/BLA）与 `IsRASL`（NAL 8/9）；`internal/runtime/live.go` 在起播点之后丢弃 RASL 前导图像，包括缓冲区里已经攒着的那批帧，以及掉帧后重新对齐关键帧时的同一状态。

第一次只改了循环、没改缓冲区，实验立刻显示还有 4 次 POC 错误；两处都改后为 0。

**本地 A/B**（`runs/r07/live_poc.py`，开 GOP HEVC 合成流，10 秒观看窗口）：

| 版本 | POC 错误 | 10 秒内送达字节 |
|---|---|---|
| v0.36.3 | 4 | 1,441,792 |
| v0.36.4 | 0 | 4,063,232 |

## 三、FFmpeg 进程可从日志归属（KJ-R07-006，P2）

v0.36.3 的生产上能看到 9 个 FFmpeg 进程，但日志里没有任何一行能说明它们是谁。现在实时路径会记录会话开始与结束：

```
live: session start camera=… lens=… codec=h264 rate=… height=… preset=… lane=…
live: session end   camera=… lens=… reason=client_closed dur_ms=…
```

加上已有的 `media keyframe`、`media recovered`（`down_ms` / `first_frame_ms` / `first_key_ms`）与 `viewer recovered from the cached GOP`，一次播放的完整生命周期都能从日志里还原，不需要进容器 `docker top`。

## 四、部署校验与本地资源治理

`scripts/deploy_guard.py`：

- `pre` 增加**逐镜头**检查：每个 `record=1` 的镜头最近一次分段的时间与文件是否存在，避免"全站最新分段正常，某个镜头已经停录"。
- `pre` 记录上一镜像的完整 ID 与二进制 SHA256，并检查回滚镜像是否仍在本地。
- `post` 增加二进制 SHA256 与 `-version` 的交叉核对。

`scripts/testing/medialab.py`：

- 每个容器带 `--cpus` / `--memory` / `--pids-limit`（RTSP 0.5 核 256 MiB、推流 0.75 核 512 MiB、NVR 2 核 3 GiB、探针 1 核 512 MiB），日志 `max-size=10m max-file=3`；两路合成流的合计上限 4.0 核 / 4.25 GiB，落在预算内。
- `bench` 输出 `<out>.summary.json`：采样覆盖、计划时长、以及 CPU / 内存 / 进程数 / FFmpeg 数 / 丢帧 / 首帧延迟的**峰值与均值**。此前只报均值，峰值缺失。
- 新增 `--open-gop`：HEVC 推流用 `open-gop=1`，让关键帧是 CRA，复现真实摄像头行为。

`AGENTS.md` 新增第四节"主动生产巡检与问题登记"：每轮开工前与部署后都必须主动巡检，巡检范围、证据要求、问题登记字段（`KJ-RXX-NNN`、严重度、证据等级、状态、验收标准）固定下来。

## 五、生产观察（本轮巡检发现，未在本版本修复）

- **一台摄像头静默停录 3.7 分钟**：16:03:37 起两个镜头都没有新分段，16:07:18 恢复，实际缺口 221.6 s / 232.1 s；同期 `record_gap` 告警 **0 条**。上游是 `no frames, forcing reconnect stall=10s` 连续 6 次、`hub: upstream stalled` 重连 6 次（attempt 4→9），最终 `media recovered down_ms=71184`。录像本身没有损坏，但"停了将近四分钟而没有任何告警"是真实问题。
- **PTZ 接口 500**：`/api/ptz/<camera>#1` 与 `#2` 各一次，6.2 秒后返回 500，错误是 `miotspec: code -3`。设备侧拒绝，接口把等待时间拖到了 6 秒。
- 详细登记见 `docs/audits/AUDIT-ROUND-07.md`。

## 六、升级注意

- 无数据库迁移，无配置项变更。`ViewerReseedAfter` 有默认值，老配置不需要改。
- 升级会重启一次容器，按既有流程：`deploy_guard.py pre` → `.env` 改 `KANJIA_TAG` → `docker compose up -d --no-build` → `deploy_guard.py post`。
- 回滚：把 `KANJIA_TAG` 改回 `v0.36.3` 并 `up -d`。v0.36.3 的镜像仍在生产本地。

## 七、测试

- `go build ./...`、`go vet ./...`、`go test -count=1 -p 4 ./...`：30 个包全部 ok。
- `-race`：`internal/hub` 6.099 s、`internal/media` 1.020 s、`internal/runtime` 20.744 s，无数据竞争。
- 新增单元测试：`internal/hub/reseed_test.go`（观看者从缓存 GOP 恢复、GOP 装不下时断开、录像消费者不受影响）、`internal/hub/first_key_test.go`（关键帧耗时的三种情形）、`internal/media/rasl_test.go`（CRA 识别、RASL 识别、参数集不被误判）。
- 编码 734 文件 0 问题；凭据扫描 6285 项 0 命中；前端 JS 20 文件 0 问题。

## 八、已知限制

- 观看者恢复只解决了"等不到关键帧"，没有解决"每个观看者一个独立 x264 转码进程"（KJ-R07-005）。生产上 6 个实时转码对应 6 个观看会话，均为真实活跃消费者，本轮没有强行合并。
- `down_ms + first_frame_ms` 是媒体到达时间间隔，不等于录像缺口；两者之间的差额来自录制侧的分段关闭与重开，报告里分开记。
- 主辅码流仍未实现：`role` 字段写入后无人读取，实际质量取 `min(lens.Quality)`。
- 本地合成流的重连恢复时间（≈6.3 s）与生产米家摄像头（本次 71 s）不可比，样本量分别为 20 与 2。

## 九、资产

| 项目 | 值 |
|---|---|
| 源码 commit | `7eb47cc` |
| tag | `v0.36.4` |
| Release | https://github.com/lebond2021/kanjia/releases/tag/v0.36.4 |
| 二进制 | `kanjiad-linux-amd64`，20,761,616 B |
| 二进制 SHA256 | `9091cca704168c6975149bc1a43c187f9f371fccd9af51dcd3c6b54bd448d7fe` |
| `-version` | `kanjia v0.36.4 (7eb47cc) linux/amd64 go1.26.12` |
| 镜像 | 由同一 commit 用 `--build-arg VERSION=v0.36.4 --build-arg COMMIT=7eb47cc` 构建，ID 与 tar SHA256 见 `docs/audits/ROUND-07-REPORT.md` |
| Registry digest | N/A（当前 GitHub token 无 `write:packages`，不推送镜像仓库） |
