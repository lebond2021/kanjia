# 性能与语言选型

这份记录回答两个问题：为什么没改用 Rust，以及一帧画面到底花在什么地方。

## 为什么不重写 Rust

统计的是提交 `df8ceae` 那一版：

| 维度 | 现状 |
| --- | --- |
| 后端 | Go 24.0k 行，97 条路由，43 个 handler 文件，199 个测试 |
| 前端 | 15 个 ES module / 5.8k 行 JS + 600 行 CSS，零依赖、无构建 |
| 依赖 | `modernc.org/sqlite`、`onnxruntime_go`、`go2rtc` 的三个包、`paho.mqtt`、`yaml.v3`、`x/crypto` |
| FFI 面 | 只有 `internal/miotlib`（564 行，95 处 `C.`/`unsafe`，dlsym 函数表 + 3 个 C→Go 回调） |

结论：

- **后端**技术上可行，但没有收益。三个真实痛点（小米 C 库 SIGSEGV、SQLite 单写者、退出时序）都不是 Go 造成的——换成 Rust 一样要面对同一套 cgo 等价物、同一套 `SQLITE_BUSY` 语义、同一套「后台 goroutine 还没停就关库」的时序。
- **前端**不要用 Rust。现在是 15 个原生 ES module、零依赖、改完刷新即生效；上 WASM 只会让首屏更大、调试更远。
- 真要拆，只有一个子系统值得单独用 Rust 写（多路解码+推理的调度层），代价是 3–5 周和两套工具链，收益是内存安全边际，不是性能。

所以选了「留在 Go，把浪费掉的地方砍掉」。

## 测量方法

服务端自测（NAS 本机 loopback，排除网络）：

```sh
KANJIA_BASE=http://127.0.0.1:8600 KANJIA_PASS_FILE=/tmp/kj_pass \
  python3 scripts/_perf.py --label before --skip-live
```

CPU 用 `/proc/<pid>/stat` 的 utime+stime 差值算，20 秒一采、取 3 分钟窗口（`scripts/_cpu_sample.sh`），比 `ps` 的「开机至今平均值」可信。

| 接口 | 中位耗时 |
| --- | --- |
| `/api/system/info` | 1.1 ms |
| `/api/detections?bucket=5m` | 4.3 ms |
| `/api/events?limit=50` | 8.2 ms |
| `/api/preview?lens=…` | 16.0 ms |

**接口本来就不慢**，所以优化目标只能是 CPU 和内存，不是响应时间。

## 做了什么

`internal/runtime/ai.go` 的采样循环以前是「每帧先跑 YOLO，再判断这帧有没有变化」——夜里一间空屋子，三路镜头照样每秒 6 次前向推理，跑完把结果全丢掉。

现在反过来：

1. `motionLoop` 先算 8×8 格亮度差，得到「哪些格子变了」的位图（排除区已扣除）；
2. `offer(f, moved, gated)` 把位图和「运动检测是否在跑」一起交给 AI 循环；
3. `skipInference()` 判断 `gated && moved == 0` 时**直接跳过前向**，只累加 `skipped_still`；
4. 有变化才推理，推理结果还要落在变化过的格子上（`gateMoved`），再过固定目标抑制（`staticFilter`）。

`gated` 这一位很关键：运动检测被关掉时 `moved` 恒为 0，若照旧跳过推理，AI 会被一起关掉。所以「运动关闭」= 不门控 = 每帧都推理。

计数暴露在 `/api/ai/status` 的 `skipped_still`，设置页 AI 分区里显示成「N 帧静止跳过推理」，用来区分「没事件」和「没推理」。

## 数字

同一台 N100、三路 1080p、AI 与人脸都开、夜里画面静止：

| | 改动前 | 改动后 |
| --- | --- | --- |
| CPU（单核占比） | 76.3% | **11.0%** |
| RSS | 349 MB | **247 MB** |
| 推理次数 | 2 帧/秒 × 3 路 | 静止时为 0 |

白天有人车走动时会高于 11%，但那时本来也该推理。RSS 的下降有一部分来自重启，所以别把它当成纯收益；CPU 那个是同一采样方法下的前后对比。

## 还没做

- **帧缓冲池化**：每帧 960×960×3 = 2.7 MB，2 fps × 3 路仍是每秒 16 MB 的新分配。改成 `sync.Pool` 要连带解决多消费者（运动、AI、直播）的引用计数，风险高于收益，先放着。
- **HLS 窗口收敛**、**预览 JPEG 缓存**：只有在同时开很多路直播时才值得做。
- **运动检测降采样**：现在已经是 160×90 的灰度图，再降意义不大。

## 一个环境坑

Windows 客户端拉 NAS 上的页面只有 **~50 KB/s**（107 KB 的 `settings.js` 要 2 秒），而 NAS 本机 loopback 同样的请求 10 ms、ping RTT 0.3 ms 且 0% 丢包。这是链路上的 MTU/MSS 问题（大包被丢、小包正常），不是服务端慢——排查性能前先确认自己不是在一条坏链路上测。
