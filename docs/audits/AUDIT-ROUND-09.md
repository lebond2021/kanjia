# Round 09 审计登记册

- 对应报告：`docs/audits/ROUND-09-REPORT.md`
- 版本：v0.36.7（commit `7ee1d0e`），已部署
- 观察窗口：2026-12-10 20:57 — 22:40 CST（Asia/Shanghai）
- 证据等级：生产确认 / 复现确认 / 源码推断 / 可疑现象 / 未验证

字段固定：ID、标题、来源、环境、观察窗口、频次、预期、实际、业务影响、严重度、证据等级、证据、根因、状态、修复或建议、验收标准。

---

## 一、本轮新发现

### KJ-R09-001 — 开 GOP 起播固定产生 4 条 POC 错误

- 来源：本地媒体实验（20 次有界起播）+ 逐帧 NAL 诊断
- 环境：`kanjia:r09d`（v0.36.7-rc），2 路合成流，HEVC 1280x720，`keyint=250`（10 秒），`open-gop=1`
- 观察窗口：2026-12-10 21:44 — 22:08 CST
- 频次：**20/20 次会话，每次 4 条**，无例外
- 预期：新解码器从随机接入点起播，画面第一帧即可用，解码器不报错
- 实际：`[hevc] Could not find ref with POC 18/16/20/22`，随后 4 帧无可显示画面，约 0.16 秒后恢复正常
- 业务影响：每次点开实时画面有约 0.16 秒花屏/黑帧；不影响录像、不影响 AI、不影响回放
- 严重度：P2
- 证据等级：复现确认
- 证据：`runs/r09/media-boundary.json`（20 次样本汇总，`poc_errors_total=84`）；容器日志 `live: open GOP start, dropping leading pictures … nals=4 pre_join_frames=19` 与 `live: trace frame … nals=0`（TRAIL_N）成对出现；`runs/r09/trace2.json`
- 根因：合成流在 CRA 之后的前导图像被打成 **TRAIL_N（HEVC NAL type 0）**，不是 RASL（type 8）。`raslFilter` 按 NAL 类型过滤，因此看不到它们；解码器按 POC 找不到参考帧。附带发现：起播缓冲区里"关键帧之前"的帧会解除过滤器武装，本轮已修（`joinFrames`）
- 状态：OPEN（根因清楚，修复未做）
- 修复建议：解析 SPS `log2_max_pic_order_cnt_lsb_minus4` 与 slice header 的 `slice_pic_order_cnt_lsb`，在开 GOP 起播后丢弃 POC 小于 CRA 的图像，直到出现 POC 大于 CRA 的图像。不要按 NAL 类型猜
- 验收标准：同一实验室配置下 20 次起播样本 `poc_errors_total = 0`，且每个会话都有画面推进（字节 > 0 且首帧时间 < 1 秒）

### KJ-R09-002 — 已删除摄像头的 `camera_offline` 告警永久 OPEN

- 来源：生产巡检（数据库副本）
- 环境：生产 v0.36.6 → v0.36.7
- 观察窗口：数据库副本 `runs/r09/kanjia-r09.db`（2026-12-10 20:57 CST）
- 频次：1 条（id=16），`count=63`
- 预期：摄像头被删除后，它的告警应被收尾（resolve）或随摄像头一起消失
- 实际：`alerts` 里存在 `kind=camera_offline`、`subject=806888cf6fd24e07`、`resolved_ms=0` 的记录，而当前 3 台摄像头里没有这个 id
- 业务影响：告警面板永久显示一条离线；不影响录像与播放
- 严重度：P3
- 证据等级：生产确认
- 证据：`runs/r09/db-report.txt`（当前摄像头 3 台；该告警 `resolved_ms=0`）
- 根因：`checkAlerts` 只遍历当前存在的摄像头，删除摄像头时没有对应的收尾路径
- 状态：OPEN
- 修复建议：删除摄像头时把它的未解决告警一并 resolve，并写一条审计；或让巡检按 `alerts.subject` 反查摄像头是否存在，缺失时收尾。两条都需要所有者确认"历史告警是否保留"
- 验收标准：删除一台测试摄像头后，它的未解决告警在 1 分钟内变为 resolved，且 `alerts` 行不被物理删除

### KJ-R09-003 — AI 解码与录像共用 `KindRecord` 消费者路径

- 来源：源码审计（brief §九）
- 环境：v0.36.7 源码
- 观察窗口：静态 + 生产日志（84 分钟）
- 频次：生产 2 次 `queue full`（均自愈）
- 预期：AI 跟不上时只影响 AI，不影响录像
- 实际：AI 与录像同属 `KindRecord`，AI 进入 `behind` 会满足 `starvedKeyframe` 的条件，从而让整台摄像头上游重连
- 业务影响：AI 长时间跟不上时，录像会出现一次重连级缺口（约 1–5 秒）；本轮未观测到该组合
- 严重度：P2
- 证据等级：源码推断
- 证据：`internal/runtime/runtime.go:530` 单点 `Subscribe`；`internal/hub/hub.go` `starvedKeyframe` 只筛 `KindRecord`
- 根因：消费者分类只有两种（录制 / 观看），AI 被归入录制
- 状态：OPEN
- 修复建议：新增 `KindAI`，AI 掉队时只丢自己的帧（与观看者同级的自愈），不参与录像级看门狗
- 验收标准：构造 AI 解码阻塞 60 秒，录像分段不出现 >2 秒的缺口，且 `forcing reconnect` 计数不增加

---

## 二、历史问题状态变化

| ID | 上一状态 | 本状态 | 依据 |
|---|---|---|---|
| KJ-R07-001（观看者可能永久等关键帧） | FIXED（v0.36.6） | **FIXED（本轮补全）** | v0.36.6 只做到"不倒带"，本轮补上服务端期限与关闭；见 ROUND-09 §七 |
| KJ-R07-003（事故计时被失败重试覆盖） | FIXED（v0.36.5/6） | FIXED | `outage_ms` 语义保持；本轮补 `dial_ms/lived_ms/frames/retry_in` 逐次计时 |
| KJ-R07-004（PTZ 能力查询 6.25 秒后 500） | FIXED | FIXED | 5 秒上限 + 错误分类；本轮补 `*url.Error` 包装识别测试（`TestPTZTimeoutIsRecognisedThroughAURLWrapping`） |
| KJ-R07-005（每个观看者一个 x264） | OPEN | OPEN（有量化） | 1/2/3 观看者 CPU 62.3/107.8/149.3%，线性增长 |
| KJ-R07-007（访问日志含客户端 IP） | DISPROVED（运维数据） | DISPROVED | 维持：4xx/5xx 才记 query 且脱敏，属运维数据 |
| KJ-R07-009（陈旧 `record_gap` 时间戳） | FIXED | **FIXED + 新增实时门限** | 本轮把检测从"索引 15 分钟"改为"视频帧 45 秒"；陈旧读取的根因仍未定，见 §三 |
| KJ-R07-010（`nice` 警告） | FIXED（v0.36.6） | FIXED | `docker run … -version` 无警告 |
| KJ-R07-011（v0.36.0 tag 缺 `docker/`） | OPEN（登记） | OPEN | 不动已发布 tag；v0.36.1 起已含 |
| KJ-R08-001（开 GOP 残余 POC） | OPEN | **合并进 KJ-R09-001** | 本轮把它从"偶发"变成"确定"，根因查清 |
| KJ-R08-002（游离容器） | FIXED（已清理） | **FIXED + 防回归** | `deploy_guard.py` 新增游离实例检查，生产实跑 PASS |
| KJ-R06-003（entrypoint 不透传参数） | FIXED | FIXED | v0.36.6 起 `-version` 只输出版本 |

---

## 三、仍 OPEN 且本轮无新证据

- **陈旧索引读取（KJ-R07-009 的根因部分）**：已排除"读了另一个库"（只有一个 DB 路径）与"`created_at` 语义误解"（逐行核对 end+1s）；`settleSegmentEnd` 只保留更大值，不会制造更小值。没有证据支持 WAL 陈旧快照。维持 OPEN，等待下一次自然复现时抓 `LastSegmentEnd` 的即时返回与 `segments` 的最大值。
- **KJ-R07-005 共享转码**：本轮只做配对实验，原型未做。
- **KJ-R07-011 tag 内容差异**：按规则不移动已发布 tag，通过后续补丁版本携带。

---

## 四、被证伪或本轮推翻的说法

| 说法 | 结论 | 依据 |
|---|---|---|
| "上一轮的 RASL 过滤已经解决开 GOP 起播" | 证伪 | 20/20 次仍有 4 条 POC；过滤日志证明已武装，但前导图像是 TRAIL_N |
| "起播缓冲区里的帧对解码器无害" | 证伪 | 它们让过滤器解除武装；已修 |
| "`docker top` 可以用来数每个观看者的编码器进程" | 证伪（方法问题） | 命令行被截断，取到 0/2；进程数不能作为证据，改用 CPU 斜率 |
| "生产 84 分钟里观看者掉队过" | 证伪 | `viewers_expired`、`viewer recovered`、`starved` 全为 0；该路径没有自然样本 |
| "`record_gap` 在 16:03 事故中完全没报" | 证伪（Round 07 已记） | 有 18 条，时间戳陈旧 |

---

## 五、未验证项（按风险排序）

1. **观看者 `starved` → 客户端重连的端到端链路**：只有单元测试，没有无头消费者（ffmpeg）实测。风险：真实播放器若不重连，黑屏仍在。
2. **45 秒实时门限的真实延迟**：生产没有自然停录样本，105 秒是算术上限，不是实测。
3. **米家摄像头"一个会话只发一次 IDR"**：来自源码注释与 Round 07 观察，没有逐设备验证。
4. **AI 掉队触发上游重连的实际影响**：源码推断，未构造。
5. **真实录像可播放性抽样**：本轮 NOT RUN（资源预算）。
6. **浏览器播放**：本轮 NOT RUN；上一轮结论（真实 Chrome，`readyState 4`，`currentTime` 推进）仍然成立但未复验。
7. **24 小时同实例运行**：最长 82 分钟，INCOMPLETE。

---

## 六、复现命令

```bash
# 全量门禁（容器内）
docker run --rm -v "$PWD:/src" -w /src -v kanjia-gomod:/go/pkg/mod \
  -v kanjia-gocache:/root/.cache/go-build -e CGO_ENABLED=1 -e GOFLAGS=-mod=mod \
  golang:1.26-bookworm sh -c "go build ./... && go vet ./... && go test -count=1 -p 4 ./..."

# 观看者有界关闭
go test -count=1 -run 'TestAViewer|TestTheBound|TestThePumpCloses' ./internal/hub/

# 短停录告警
go test -count=1 -run 'TestAShortStop|TestAudioOnly|TestMotionLensIsNot' ./internal/runtime/

# 起播缓冲丢弃
go test -count=1 -run 'TestJoinFrames|TestRASL' ./internal/runtime/

# 重连退避与抖动
go test -count=1 -run 'TestStableSession|TestJitter' ./internal/source/misssource/

# 实验室（开 GOP，10 秒关键帧）
py -3 scripts/testing/medialab.py up --streams 2 --image kanjia:v0.36.7 --port 18650 --open-gop --gop 250
docker exec kj-nvr sh -c "touch /tmp/live-trace"   # 逐帧 NAL 诊断（默认关闭）
py -3 runs/r09/boundary_samples.py --port 18650 --cam <hevc 镜头> --samples 20 --seconds 6

# 并发观看者成本
py -3 runs/r09/viewer_pairs.py 18650 <hevc 镜头> 18 runs/r09/viewer-pairs.json

# 部署守卫
py -3 scripts/deploy_guard.py pre --baseline runs/r09/deploy-baseline-0367.json --backup
py -3 scripts/deploy_guard.py post --expect-version v0.36.7 --baseline runs/r09/deploy-baseline-0367.json
```

---

## 七、数字与证据索引

| 数字 | 出处 |
|---|---|
| 20/20 次会话、每次 4 条 POC | `runs/r09/media-boundary.json` |
| 1/2/3 观看者 CPU 62.28 / 107.75 / 149.30% | `runs/r09/viewer-pairs.json` |
| 生产 82 分钟 0 ERROR、4 次会话、2 次 queue full | `runs/r09/db-report.txt` + 容器日志窗口 |
| 数据库副本 11,812,864 字节、quick_check ok | `runs/r09/kanjia-r09.db` |
| 部署前 13 项、后置 20 项 PASS | `runs/r09/deploy-baseline-0367.json` + 守卫输出 |
| 二进制 20,782,160 字节 / `ef4c3dcf…` | `runs/r09/assets/kanjiad-linux-amd64.sha256` |
| 镜像归档 214,069,717 字节 / `a96615a5…` | 部署脚本输出与远端 `sha256sum` |

---

## 八、下一轮审计应重点看

1. **POC 过滤是否真的落地**，以及落地后 20 次样本是否归零（KJ-R09-001）。
2. **`starved` 路径是否有生产样本**：`kanjia_hub_viewers_expired` 若长期为 0，说明这条路径要么不需要、要么没被触发，两种都要说清楚。
3. **45 秒门限的误报率**：生产连续录像镜头在弱网下的正常写入间隔是多少，会不会被 45 秒门限误伤。
4. **AI 与录像的耦合**是否按建议拆开，以及拆分后 `queue full` 是否还影响录像。
5. **部署守卫的游离实例检查**是否覆盖"镜像名不含 kanjia 但确实在跑 kanjiad"的情况（当前靠命令行匹配，可能漏掉改名镜像）。
