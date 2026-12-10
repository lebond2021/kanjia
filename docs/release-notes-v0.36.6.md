# v0.36.5 — 告警对上硬盘，事故按整段算，观看者不再把解码器倒回去

发布：2026-12-10 · commit `451ba09` · 上一版 v0.36.4

这一版修的是 Round 08 在生产上确认的四件事，全部有修复前后的对照证据。

## 一、录像还在写，告警却在喊停录（P1，KJ-R07-009）

**现象**：16:07 录像已经恢复，16:19–16:27 仍连续 6 轮、每轮 3 个镜头报 `record_gap`，文案里的“最后一段结束于 16:03:37”比数据库里已有的分段晚了 24 分钟。

**根因**：判断是否在录像时只看“最后一段**已关闭**分段的结束时间”。分段长 300 秒，正在写的这一段在关闭前不会进索引，所以只要一段没写完，告警就按上一段的结束时间算，越算越旧。

**修复**：
- Recorder 记录每次成功写入的时间（`last_write_ms`），健康接口与指标 `kanjia_recorder_last_write_age_seconds` 一并暴露。
- 告警判断改为：**正在写就不报**（写入时间在 90 秒内），否则才按索引里的结束时间判断缺口。
- 分段结束时间“往回跳”的读取被忽略并记日志（`alerts: segment end went backwards`），避免一次异常读把告警状态带回去。
- 恢复需要连续两个评估周期都健康才解除，抖动不会产生第二条告警。
- 读数据库失败时明确记日志并跳过，不再把“读不到”当成“已恢复”。

**验证**：`TestOpenSegmentWriteSuppressesTheGapAlert` 等 4 个测试；把“正在写”的判断临时改成永远为假，该测试立刻失败并打出错误的告警文案；恢复后通过。

## 二、媒体恢复了，录像没恢复：两次计时差 3 倍（P1，KJ-R07-003）

**现象**：生产日志写 `media recovered … down_ms=71184`（71 秒），而数据库里两个镜头的实际录像缺口是 221.6 秒和 232.1 秒。

**根因**：每次会话建立时都会把“上一帧时间”重置为**本次会话开始时间**。于是“连上了但一帧媒体都没有”的失败会话，会把下一代的计时起点推到它自己开始的那一刻；六次失败重连因此只算出 71 秒。此外录像还需要一个关键帧才能开新段，所以“媒体恢复”和“录像恢复”本来就不是同一时刻。

**修复**：Hub 增加**事故级**计时——第一次断流时记下最后一帧的真实时间，直到真正收到新会话的第一帧才算结束，中间的重试不覆盖起点。新字段 `outage_ms` 同时出现在日志、`/api/cameras/health` 与 `kanjia_hub_outage_ms`；`down_ms` 保留，语义是“最后一段跳”。

**验证**：`TestOutageCoversEveryAttemptThatDeliveredNothing`（断言 `outage_ms` 明显大于 `down_ms`）、`TestOutageStartsAtTheLastRealFrame`；把起点临时改回旧逻辑，第一个测试立刻失败。

## 三、观看者掉队后，Hub 把缓存 GOP 倒灌给正在跑的解码器（P1，新发现）

**现象**：v0.36.4 的“从缓存恢复观看者”在长 GOP 的 HEVC 流上不生效，反而让解码器报 `Duplicate POC in a sequence` 与 `Could not find ref with POC`。

**根因**：恢复的做法是把缓存的 GOP 重新灌进订阅者队列——对浏览器（会自己重建解码器）没问题，对**已经在跑的 ffmpeg** 就是把时间倒回去，解码器无法接受。

**修复**：订阅者增加“不许倒带”属性；所有把帧交给 ffmpeg 的消费路径（实时预览、HLS、WHEP、RTSP 转发）改用 `SubscribeViewerNoReseed`，掉队后等下一个关键帧，播放器自己重连。录像路径不受影响（它本来就不是 viewer）。

**验证**：`TestNoReseedViewerIsNotRewound` / `TestReseedViewerIsStillRewound`；实验室 10 秒开 GOP 的 HEVC 流上，修复前每个会话 4 条 `Duplicate POC`，修复后连续 3 个会话 0 条。

## 四、开 GOP 起播的前导图像（KJ-R07 修复的边界补齐）

v0.36.4 起播时丢弃 RASL 前导图像，但只在“会话第一帧”和“跳帧后重新对齐”两处生效。缓存恢复会在会话中间重新给一个 CRA，那里的前导图像照样漏过去。

**修复**：抽成 `raslFilter`，**任何**开 GOP 随机接入点都会重新武装，丢弃其后的 RASL/RADL，直到出现只引用本 GOP 的帧。丢弃始终安全：前导图像不被后续帧引用。

**验证**：`internal/runtime/rasl_filter_test.go` 三个用例（含“重放 GOP 后重新武装”）。实验室 10 秒开 GOP：起播会话 0 条 POC 错误；早期有一次会话仍出现 4 条，原因尚未定论，已登记为待查（见下）。

## 五、PTZ 能力查询 6 秒后 500（P2，KJ-R07-004）

**现象**：`GET /api/ptz/{lens}` 等 6.25 秒后返回 500，设备返回 `miotspec code -3`。

**修复**：能力查询加 5 秒超时；设备错误码、鉴权失败、超时分别映射为 `502 ptz_unavailable` / `400 xiaomi_auth` / `504 ptz_timeout`，错误文案不再带原始属性 dump；`miotspec` 新增 `ErrDeviceCode` 便于分类。

**验证**：`internal/httpapi/ptz_error_test.go` 四例。

## 六、接口与指标变化（兼容）

新增（只增不改）：

- `GET /api/cameras/health` 字段：`outage_ms`（事故级断流）、`last_write_ms`（最近一次成功写入）。
- 指标：`kanjia_hub_outage_ms`、`kanjia_recorder_last_write_age_seconds`。

## 七、升级说明

- 无数据库结构变更，无迁移。旧版本可直接读新库（本版只加内存字段与日志字段）。
- 建议仍按 runbook：`scripts/deploy_guard.py pre --baseline … --backup` → 切 `KANJIA_TAG` → `docker compose up -d --no-build` → `deploy_guard.py post`。
- 回滚：`KANJIA_TAG=v0.36.4`。v0.36.4 镜像仍在生产主机上。

## 八、已知限制（本版未做）

- 长 GOP 流上，掉队的观看者现在要等下一个关键帧（最长一个 GOP）。生产米家摄像头 GOP 约 2 秒，实验室 10 秒；浏览器播放器自身会重连。没有关键帧请求机制，协议不支持。
- 每个观看者仍然是一个独立的 x264 转码进程（KJ-R07-005）。共享编码未做，需要负载证据。
- 实验室 10 秒开 GOP 上偶发的 4 条 POC 告警仍未定论，登记为 KJ-R08-001 待查。
- 录像覆盖率按索引计算，正在写的分段不计入；`cmd/kjcover` 的输出里 `indexed + gaps == window` 可对账。

## 九、资产

| 项 | 值 |
|---|---|
| 源码 | commit `451ba09`，tag `v0.36.5` |
| 二进制 | `kanjiad-linux-amd64`，20,769,840 B，sha256 `4c25dad9e4ad50c832e5cfc6a8feb79afa6792e7b0dea70024796f020f864e67` |
| 镜像 | `kanjia:v0.36.5`（本地构建，生产以 `docker load` 导入） |
| 上一版 | v0.36.4（回滚目标） |

镜像未推送镜像仓库：当前 GitHub 凭据没有 `write:packages` 权限，生产升级走 `docker save` → 上传 → `docker load`。

## ?????? v0.36.5 ?? v0.36.6

v0.36.5 ??????????commit `451ba09`???? sha256 `4c25dad9?`???????????????????????`nice` ??? `CAP_SYS_NICE` ?**???????? 0**??????????????????????????????? `nice: cannot set niceness: Permission denied`?KJ-R07-010????????????????????? v0.36.6 ??????????????????????????

v0.36.5 ?????? Release ?????????? tag?
