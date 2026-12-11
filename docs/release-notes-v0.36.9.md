# v0.36.9 — 两条实时通路都有了下界；共享编码器带上声音

2026-12-11

本版把 Round 11 的三件事落地：观看者端到端恢复（服务端必须有下界）、共享转码能带音频并说真话、以及一轮把"探针错误当成产品缺陷"的纠正。

## 一、普通播放：掉队观看者终于会结束

**问题**：`GET /api/live/{lens}` 的 ffmpeg 观看者停止读取时，服务端不会结束。`internal/runtime/live.go` 的 `videoSink` 自己吸收背压并跳到下一个关键帧，hub 因此看不到任何丢弃，`ViewerKeyframeWait` 永远等不到 `behind`。表现是 HTTP 响应一直开着、字节为 0，客户端只能靠自己的看门狗重连；无头消费者没有看门狗，就是永久黑屏。

**修复**：`liveStallBound = 15s`。非关键帧在"上一次成功写入"之后超过 15 秒仍在到达，以及关键帧写入带 15 秒超时（`context.DeadlineExceeded`），都会记 `live: viewer stalled, closing the stream` 并以 `reason=starved` 结束。两条分支都先 `cancel()`，否则延迟的 `cmd.Wait()` 会等一个不读数据的 ffmpeg，响应照样留着。

**实测**：冻结观看者自己的 ffmpeg（`kill -STOP`），`closed_at_s 16.13`；修复前 40 秒仍未关闭。

## 二、共享播放：一个观看者卡住不再无限等

**问题**：共享路径用 `io.Copy` 直接把编码器输出写到响应，慢的观看者会让整条 goroutine 永远停在那里。

**修复**：`copyBoundedWithin(ctx, dst, src, 15s)`，32 KB 分块、每块在 goroutine 里写，超时返回 `errWriteStalled`；`handlers_live.go` 另外加了 `deadlineWriter`（每写一次设一次写超时）。

**实测**：杀死共享编码器（`kill -9`），两个观看者在 0.22 秒内同时收到 EOF 且字节数一致（184205），新观看者由新生产者（pid 400，原 302）在 1.25 秒内起播。

## 三、共享编码器带音频

`livetx.Spawn` 现在返回 `(io.ReadCloser, bool, error)`——第二个返回值是"这个编码器真的带音频"，不是"观看者要了音频"。`Client.Audio(ctx)` 在首字节之前把这个事实告诉 `liveShared`，日志 `X-Live-Audio` 因此是真的。带音频时 ffmpeg 参数为 `-map 0:v:0 -map 1:a:0 -c:a aac -b:a 64k -ar 48000 -ac 1`，音频从 `pipe:3`（ogg）喂入；没有音频则 `-an`。

启动日志不再说"prototype, video only"。

## 四、录像时间戳：KJ-R10-003 是探针的问题，不是录像的问题

12 个分段（升级前后各 6 个，覆盖三个镜头）：`dts_dup=0`、`dts_back=0`、`pts_lt_dts=0`、`decoded_frames_60=60`、`decode_rc=0`。

`-f null` 会按 `r_frame_rate=20/1` 选输出时间基，而实际帧按到达时间戳约 14.88 fps 到达，重缩放时 DTS 相撞——警告数随文件在 0–694 之间跳动，就是这个原因。同一文件用 `-c copy -video_track_timescale 90000 -f mp4` 导出：**0 警告**。

结论：录像器与导出器没有缺陷；Round 10 报告里的"4/6 段有 DTS 警告"应为 3/6（表格本身是对的，正文写错了）。检测方法从此用 `-c copy` 或 `framemd5`，不再用 `-f null`。

## 五、共享转码仍然默认关闭

冷/热分离测量（同一镜像、同一输入、1280x720、20 秒 GOP，`docker stats` 6 次采样）：

| 观看者 | 独立稳定态 CPU | 共享稳定态 CPU | x264 生产者（独立/共享） |
| --- | ---: | ---: | --- |
| 1 | 56.03% | 67.84% | 1 / 1 |
| 2 | 72.02% | 76.14% | 2 / 1 |
| 3 | 164.98% | 59.26% | 3 / 1 |

三观看者共享一个编码器确实成立（x264 恒为 1），三观看者稳定态省约 64%。但单观看者共享比独立更贵（+21%），两观看者基本打平（+5.7%），且这台机器上两次共享测量之间 CPU 波动可达 20 个点。**因此 `stream.shared_transcode` 默认仍为 `false`**，只有三观看者以上的收益是被反复证实过的。

## 六、门禁

- `go build ./...`、`go vet ./...` 通过。
- `go test -count=1 -p 4 ./...`：31 个包全绿，0 FAIL。
- `go test -race ./internal/livetx ./internal/hub ./internal/runtime`：通过（本版修掉了一个在 `-race` 下暴露的 `livetx` 顺序缺陷：生产者失败时需要先让客户端看到错误再释放等待者）。
- `check_encoding.py` 762 文件 0 问题；`check_js_syntax.py` 20 文件 0 问题；`check_secrets.py` 无发现。
- 真实 Chrome（`channel=chrome`）在共享路径下 `readyState 4`、`videoWidth 1280`、播放进度 2.90 → 6.92。

## 七、未做

- `record_gap` 的真实触发与解除仍未在端到端实验中完成，只能给单元级证据与 45–105 秒的名义窗口，本轮标记 NOT RUN。
- 主辅码流只做了设计核对，没有实现原型。
- 未做 24 小时长跑；生产已连续运行 7 小时无 ERROR，但这不等于长期稳定。

## 八、升级与回滚

```sh
docker load -i kanjia-v0.36.9.tar.gz
# .env: KANJIA_TAG=v0.36.9
docker compose up -d --no-build
```

回滚：`.env` 改回 `KANJIA_TAG=v0.36.8`，`docker compose up -d --no-build`。数据库无结构变更。
