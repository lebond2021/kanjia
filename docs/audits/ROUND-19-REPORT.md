# Round 19 报告 — 实时画面按镜头铺开、没有音轨的摄像头能看、备份轮转再也不能删空

- 版本：**v0.36.21**（commit `8726ada`，tag 对象 `954b912e27c0f5672196086ca98fbcb41b42c55a`）
- 发布时间：2026-12-12 17:20:53Z（发布记录 id 479674700）
- 生产部署：**2026-12-13 01:25:16 +0800**（`KANJIA_TAG=v0.36.21`），pre-guard 13 PASS / 0 FAIL，post-guard 0 failure
- 报告撰写时间：2026-12-13 01:40 +0800
- 上一轮：v0.36.20（`278c92e`），生产 BEFORE 截图即取自该版本

## 一、结论

| 事项 | 结论 | 状态 |
|---|---|---|
| 实时画面只能放 4 路、`4/6` 混报选中数与槽位 | 自动布局 1/2/4/6/9/16、手动指定、分页、按相机分组的镜头选择器、选择与布局持久化；工具条改说「N 路已选 · 本页 M 路」 | RELEASED / DEPLOYED / PROD_VERIFIED |
| 没有音轨的 RTSP 源完全不出画面（KJ-R18-001） | 根因是 ffmpeg 在可选音频映射下仍建立第二个输出，把视频编码成 theora 送进 Ogg 管道，应用当 Opus 解析后整路会话在首帧前退出；现在无音轨源直接 `-an`，音频输出加 `-vn` | CODE_FIXED / LAB_VERIFIED / RELEASED / DEPLOYED |
| 备份轮转删除全部自动备份（KJ-R18-004） | 旧脚本以空格匹配换行分隔的 KEEP 列表，永远不命中；已就地退役该脚本，新工具 `scripts/tools/rotate_backups.py` 结构化保护集 + 逐条删除 + 删前删后双重校验，18 个用例含原始事故输入 | CODE_FIXED / LAB_VERIFIED（生产 dry-run 与一次真实创建） |
| 六路实时画面同时播放 | 生产：6 个槽位全部挂载，**5 路在播**，第 6 路是真实离线摄像头（`27cb7f857b8750e1#1`），界面不替它说「直播」 | PROD_VERIFIED（5/6，非 6/6） |
| 浏览器同源连接被媒体占满（KJ-UI-R19-002） | 六路播放时页面自身 `fetch('/api/health')` 4 s 超时，而同一时刻服务端 2–26 ms 应答；确认为浏览器 per-origin HTTP/1.1 连接预算问题，非服务端阻塞 | OPEN（本轮只定位） |
| RTSP 端到端音画同步 | 未做（B 层真实包测试与 C 层 SR 检查留待下一轮） | NOT_RUN |

一句话：**这一轮把「看得见」做实了两件事——想看几路就能选几路并真的播出来，没有声音的摄像头也能出画面；同时把上一轮差点造成不可恢复的备份脚本彻底换掉。**

## 二、基线与生产身份（部署前，只读）

| 项 | 值 |
|---|---|
| 仓库 | HEAD `54f4b38`，工作树干净，`## main...origin/main` |
| 生产容器 | `kanjia:v0.36.20`，`.Image` `sha256:87a4c605e2b4e62d46107a48e122bf0a32a235510fa05ae5c27ce5576596295c` |
| 生产版本 | `kanjia v0.36.20 (278c92e) linux/amd64 go1.26.12`，started `2026-12-12T15:44:53Z`，restarts 0，healthy |
| 镜像内二进制 | `sha256:d38e9d1cedfadc73a30099dd1ab66c06e62fe17e7d8998b10ea601d4fc971910` |
| 回滚镜像 | `kanjia:v0.36.19`（`0045b1070b8a441110e1f03e4280011cdff7742d54f73c99f0399cfc58589fd9`），`-version` → `kanjia v0.36.19 (2d76fba)` |
| 备份 | `kanjia-20261212-235715.db` 12,394,496 B，`integrity ok`；`config-20261210.yaml` 2,627 B |
| 磁盘 | `/vol5/1000` 195 G used / 735 G free |
| 本地 | `runs/` 666,653,574 B，C: 448.7 GB free，镜像 `kanjia:v0.36.20` + `v0.36.19` |

镜像 ID 跨守护进程不可直接比较：本地 `docker images` 对同一 tag 显示 `80a04e46cef6`（containerd 镜像存储，ID 为清单摘要），生产显示 `87a4c605…`（经典存储，ID 为配置摘要）。两者是不同摘要类别，本轮不据此判断"镜像不同"，身份仍以三件套为准：`-version` 输出 + 镜像内二进制 sha256 + 传输 tar 的 sha256。

## 三、备份安全门禁（KJ-R18-004）

### 3.1 事故根因（复核后确认）

`runs/r18/prod_cleanup.sh` 第 18–23 行：

```sh
KEEP=$(ls -1t kanjia-*.db | head -2)     # 换行分隔
case " $KEEP " in
  *" $f "*) keep ;;                      # 需要名字前后各有一个空格
  *) rm -f "$f" ;;                       # 永远走到这里
esac
```

`KEEP` 里两个文件名之间是换行而不是空格，模式永远不命中，于是**三个自动备份全部被删**。同一脚本末尾还有被本轮明令禁止的通配删除 `rm -f /tmp/v0362*.tar.gz`。

### 3.2 处置

1. `runs/r18/prod_cleanup.sh` 就地替换为退役存根：保留原逻辑作为证据，写明根因与禁止事项，直接 `exit 1`，删除路径不复存在。
2. 新增 `scripts/tools/rotate_backups.py`：
   - 默认 dry-run，`--apply` 才删除；`--keep`（默认 2）、`--min-valid`（默认等于 keep）、`--create --src --version --commit --purpose`。
   - 保护集 = 最新一份有效备份 + 每个版本各一份最新 + `pre-upgrade`/`rollback`/`manual`/`disaster-recovery` 用途的备份。
   - 任何一步失败（列目录、解析、排序、校验、权限）立即 `Refused` 并停止；保护集为空、候选与保护集相交、剩余有效份数不足，一律拒绝。
   - `--apply` 逐条删除，删前对每条候选再校验一次，首个失败即停，删完再整体复核，份数不足则报警。
   - `--create` 用 `vacuum into` 写 `.partial`，校验通过后 `os.replace` 原子落位，失败清理半成品；写 `index.json`（版本、commit、用途、时间、sha256、大小、cameras/segments）。
3. `scripts/tools/test_rotate_backups.py`：18 个用例，**全部通过**。含 `test_original_incident_input`（原始三个文件名，必须只删最旧一份）、零文件、单文件、多文件、含空格文件名、0 字节、损坏、缺表、符号链接、损坏索引、用途保护、份数不足、删除失败即停、重复执行稳定、创建后轮转、拒绝覆盖、源损坏不留残渣、创建失败即零删除。

### 3.3 生产执行（只读 + 一次创建）

```
valid backups: 1, keep=2, minimum=2
created kanjia-20261213-003442.db  12414976 B  cameras=5 segments=9696  purpose=pre-upgrade
sha256 c5ed8e46024c8aa19476f9bb933b684d982addf8ff54ace6c379f1b586fa6d97
index.json written
dry run after create: valid backups: 2, keep=2, minimum=2 -> nothing to delete
```

R18 删掉的升级前还原点 `kanjia-20261212-234354.db` 在授权范围内没有副本，**记为「不可用」**，不重建、不补时间戳、不假装它还在。

## 四、KJ-R18-001：没有音轨的 RTSP 源为什么完全不出画面

### 4.1 复现（同一实验室镜像与原始命令）

实验室 `medialab.py up --streams 2 --image kanjia:v0.36.20 --port 18780 --size 640x360`，两路发布端都是**纯视频**（`-f lavfi -i testsrc2 … -c:v libx264 … -f rtsp`）。把应用实际执行的 ffmpeg 命令原样搬进 `kj-nvr` 里跑（`runs/r19/kj-r18-001.sh`）：

- 独立 ffprobe 对 `rtsp://kj-rtsp:8554/cam1`：只有一个流 `Video: h264 (High), yuv420p, 640x360, 25 fps`，没有音频。
- 带音频请求时，ffmpeg 打印：

```
Codec AVOption b (set bitrate) ... has not been used for any stream
Stream #0:0 -> #1:0 (h264 (native) -> theora (libtheora))
Output #1, ogg, to 'pipe:3'
Stream #1:0: Video: theora, yuv420p, 640x360
```

- 对照：同一条命令加 `-an`（不建音频输出），`timeout` 124 秒内输出 **2,397,720 字节 H.264**。

### 4.2 根因

`-map 0:a:0?` 只是"音频可选"，**不代表 ffmpeg 不会建立第二个输出**：一旦 `-f ogg pipe:3` 存在，ffmpeg 会按默认流选择把**视频**编码成 theora 写进这个 Ogg 管道。应用把这路字节当 Opus 解析，报 `[opus] Error parsing the packet header`，会话在首帧之前被杀掉，浏览器端 `videoWidth 0 / readyState 0` 持续 12 秒（三次独立复现）。

### 4.3 修复

`internal/source/rtspsource/rtspsource.go`：

- 新增 `ffmpegArgs(codec media.Codec, hasAudio bool)`；探针判定没有音轨时直接 `-an`，不建音频输出（注释点名 KJ-R18-001 与 theora 回退）。
- 音频输出补 `-vn`，视频再也不可能进 Opus 管道。
- `Run` 在编码未知或需要音频时探测；探测失败但编码已知时记 `rtsp: probe failed, keeping the audio request` 并继续；确认无音轨记 `rtsp: source has no audio track … url_has_audio=false`。
- `internal/source/rtspsource/args_test.go` 增加 `TestArgsOmitTheAudioOutputWhenTheSourceHasNoAudio` 与 `TestArgsKeepVideoOutOfTheAudioPipe`。

### 4.4 验证

| 检查 | 结果 |
|---|---|
| 单元测试 | `go test -run Args ./internal/source/rtspsource` → ok |
| 实验室日志 | `rtsp: source has no audio track … url_has_audio=false`，随后 `rtsp: streaming … audio=true`，**无 `[opus] Error parsing the packet header`** |
| 真实浏览器 | `runs/r19/live-probe.json`：两块 `640×360`、`readyState 4`、10 秒内帧增量 243 / 240，`any_played: true` |

## 五、实时画面扩容（KJ-UI-R19-001）

### 5.1 设计

- 布局容量 `CAPS = [1,2,4,6,9,16]`，自动模式 `1→1, 2→2, 3–4→4, 5–6→6, 7–9→9, 10–16→16`；手动可指定任意一档；超过一屏分页。
- 镜头选择器：按相机分组、双镜头分别可选、`只看正在录像` 过滤（默认关）、全选/清空、稳定顺序、应用后重置到第 1 页；选择与布局写入 `localStorage`（`kanjia_live_sel` / `kanjia_live_layout` / `kanjia_live_page`），恢复时**丢弃已删除或不存在的镜头 id**。
- 工具条不再显示 `4/6`，改说「N 路已选 · 本页 M 路」或「单画面」；分页器只在 `pages() > 1` 时出现。
- 每块按稳定镜头 id + 会话代次绑定，不按数组下标；状态词保留 `等待连接 / 缓冲中 / 直播 / 已收到数据等待解码 / 连接中`，其中 `直播` 必须有真实帧推进（`frameMark`）。
- `record=false` 的镜头只为观看建立按需上游，不启动录像器、不改配置、不产生分片。

### 5.2 改动文件

`internal/web/dist/assets/js/views/live.js`（布局、选择器、分页、持久化）、`internal/web/dist/assets/css/app.css`（`.grid-live.n6/.n9/.n16`、`.pager`、选择器样式、手机断点）。`check_js_syntax.py` 20 文件 0 问题。

## 六、实验室验证（六路逻辑镜头）

- 六个镜头：4 路 `record=true`、2 路 `record=false`（`lab-5`/`lab-6`），源为两路合成 RTSP（h264 / hevc）。
- 布局扫描（`runs/r19/wall-report.json`）：

| 布局 | 槽位数 | 列数 | 实际播放 |
|---|---|---|---|
| 自动（6 路选中） | 6 | 3 | 6/6 |
| 1 | 1 | 1 | 1/1 |
| 2 | 2 | 2 | 2/2 |
| 4 | 4 | 2 | 4/4 |
| 6 | 6 | 3 | 6/6 |
| 9 | 6（只有 6 路选中） | 3 | 6/6 |
| 16 | 6（同上） | 4 | 6/6 |

- 分页：容量 4 时 `第 1/2 页`，4 + 2 路，无重复无遗漏。
- 播放真实性：每块 `640×360`，10 秒帧增量 248–250，不是"六个 `<video>` 标签"。
- 手机 375 宽：`overflow_px 0`。
- 持久化：关闭页面后在同一 context 新开页面，选择与布局仍在。

## 七、KJ-UI-R19-002：浏览器同源连接被媒体占满

| 测量 | 结果 |
|---|---|
| 播放中页面内 `fetch('/api/health')` | 4 s 后 abort |
| 同一时刻 Python 直连 `/api/health`、`/api/version`（带令牌）、`/api/cameras` | 2–26 ms 返回 |
| 同一页面内 `/index.html` | 2 ms |
| 绕过代理（`--no-proxy-server`） | 结果相同 |
| 到应用端口的 established 连接 | 单路与六路都是 6 条 |

结论：服务端没有被阻塞，是页面把浏览器 per-origin HTTP/1.1 的 6 条连接预算用满。修复方向（下一轮）：媒体走独立 origin/端口或复用多路传输；本轮只登记，不猜实现。

## 八、生产验证（v0.36.21）

`runs/r19/prod_wall.py` → `runs/r19/prod-wall.json`：

| 镜头（匿名） | 分辨率 | 10 s 帧增量 | 结果 |
|---|---|---|---|
| indoor | 864×480 | +103 | 播放 |
| yard | 640×360 | +200 | 播放 |
| yard2 | 640×360 | +200 | 播放 |
| 小院2-1 | 864×480 | +150 | 播放 |
| 小院3 | 848×480 | +149 | 播放 |
| `27cb7f857b8750e1#1` | — | — | **未播放（真实离线摄像头）** |

- 六宫格挂载 6 个槽位，**5 路在播**；第 6 路是持续离线的真实设备，界面显示未播放，没有替它说「直播」。
- 选择器：6 行 / 5 组 / 6 勾选。
- 分页：容量 4 时 `第 1/2 页`，第 2 页 1 路在播。
- 结论按实际写：**生产 6 个槽位、5 路在播**，不是 6/6；原因是被测摄像头确实离线，不是界面或调度缺陷。

## 九、生产巡检

### 9.1 日志窗口（必须带窗口与容器）

容器启动 `2026-12-11T15:44:53Z`（v0.36.20），统计到本轮巡检时：**ERROR 0、WARN 348、INFO 374**。上一轮报告里的 846 属于**前一个容器**，两个窗口不能混用。

| WARN 组 | 次数 | 归因 |
|---|---|---|
| `miss: lens disconnected` | 225 | 全部是 `27cb7f857b8750e1#1` |
| `upstream ended` | 45 | 同一镜头，`hub: upstream produced no frames`，`attempt=44/45` |
| `no frames since connect, forcing reconnect` | 45 | 同一镜头 |
| `decode: dropped concealment frames` | 3 | 启动期 HEVC |
| `decode: queue full` | 2 | 启动期 |
| HEVC `Could not find ref with POC N` | ~20 | 一次性，未复现 |

一个真实不可达的摄像头贡献了 315 条（225+45+45），其余是启动期噪声。这不是应用侧的抖动。

### 9.2 告警（真实 DB 副本，快照 `2026-12-13T01:20:50+0800`）

| 告警 | 事实 | 结论 |
|---|---|---|
| id 16 `camera_offline`（已删除相机 `806888cf6fd24e07`） | `resolved_ms=1797003030498`，`resolved_note='subject_deleted'` | **KJ-R09-002 真实关闭，已用真实数据核实** |
| id 55 `camera_offline` `27cb7f857b8750e1` | 仍 open，count 863 | 真实当前故障（设备离线），不是孤儿 |
| `record_gap` 37 条 | 每次部署触发，30 秒内自愈 | 部署重启，非录像故障 |

**更正 R18**：上一轮把总览里的离线告警归因为"已删除相机的孤儿告警"，这是错的——那条已关闭，当前可见的是真实离线设备。

### 9.3 覆盖（DB 副本 + 真实重启时间，按镜头）

24 小时窗口 `2026-12-11T17:20:50Z → 2026-12-12T17:20:50Z`，快照 `2026-12-12T17:20:50Z`，重启点 `2026-12-11T17:23:24Z`、`2026-12-12T15:44:51Z`：

| 镜头 | 判定窗口 | 索引覆盖 | 比例 | 未知 | 空洞 | ≥2 s 空洞 |
|---|---|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 86,400 s | 86,326.6 s | 99.92 % | 0 | 288（285 条 <2 s、2 条部署、1 条尾部） | 3.48 s、4.12 s 部署重启；37.19 s 尾部索引滞后 |
| `14e50f073c83a0d2#2` | 86,400 s | 86,322.4 s | 99.91 % | 0 | 288（同上） | 4.14 s、7.24 s 部署重启；37.13 s 尾部 |
| `4f83d53103567a43#1` | 86,400 s | 86,318.0 s | 99.91 % | 0 | 289（286 条 <2 s、2 条部署、1 条尾部） | 3.59 s、4.22 s 部署重启；48.03 s 尾部 |

- 逐镜头原始区间：`runs/r19/coverage-24h.json`；摘要：`runs/r19/coverage-summary.txt`。
- 285–286 条 <2 s 的"空洞"是分片边界的亚秒级舍入（0.02–0.27 s），不是停录；它们逐条列出、不合并、不计为故障。
- 尾部 37–48 s 是索引滞后（快照时正在写的分片尚未落库），归为 `index_lag`，**不计入覆盖**。
- 结论：24 小时内**没有 ≥2 s 的未解释空洞**。

### 9.4 业务量与资源

cameras 5 / lenses 6 / segments 9,696 / events 12,114 / persons 3；`record=1` 3 路、`enabled=1` 6 路；10 分钟内新增 9 个分片；磁盘 194 G used / 735 G free。

## 十、门禁

| 门禁 | 结果 |
|---|---|
| `go build ./...` | BUILD_OK |
| `go vet ./...` | VET_OK |
| `go test -count=1 -p 4 ./...` | 31 个包全部 ok，0 FAIL（httpapi 19.457 s、hub 9.875 s、runtime 10.040 s、store 8.327 s、recorder 0.262 s、rtspsource 0.017 s） |
| `go test -race ./internal/source/rtspsource ./internal/httpapi` | ok（1.035 s / 57.954 s） |
| `scripts/check_js_syntax.py` | 20 文件 0 问题 |
| `scripts/check_encoding.py` | 833 文件 0 问题 |
| `scripts/check_secrets.py --staged` | 无发现 |
| govulncheck | **NOT_RUN**（本轮无依赖/工具链变更；上轮 v1.11.0、DB 2026-12-10、0 影响代码） |
| 真实 GitHub Actions | **BLOCKED**（见 §十五） |

## 十一、发布与部署身份

| 对象 | 值 |
|---|---|
| commit | `8726ada9eda9d68db1b179214c27215a1bdc2f7b`（短 `8726ada`） |
| tag | `v0.36.21`，对象 `954b912e27c0f5672196086ca98fbcb41b42c55a` |
| 独立二进制 | `kanjiad-linux-amd64` 20,950,416 B，sha256 `732d4b4885060fed4e7e62c8630ef922e9785916cecbf1f7824342d28fbee08c`，`-version` → `kanjia v0.36.21 (8726ada) linux/amd64 go1.26.12` |
| `.sha256` 资产 | 85 B，sha256 `e42c470ad0204511b1885c2ea87465962bd67b5dd133d116cb4b903e2e06c7ea`（发布说明初稿误写 86 B，已修正并 PATCH 发布正文） |
| 镜像 | `kanjia:v0.36.21`，config id `sha256:a0a1595ac10f21d6f594a420cf87ede0ffe7854b6c25d28e46038b51756cd677` |
| 镜像内二进制 | sha256 `5f6dc27a6927a4bd65289bc602673d5465e31b60509f6cc5e42fd40167341737` |
| 镜像 tar | `runs/r19/assets/v0.36.21.tar.gz` 214,133,537 B，sha256 `6737ea35becf6831a0a3c10fa28a50e5f7ada8b123d5de1dfe354bf3a85d04a7` |
| 发布资产校验 | GitHub 侧 digest 与本地一致（`sha256:732d4b48…`、`sha256:e42c470a…`） |
| 部署 | pre 13 PASS / 0 FAIL（备份 `kanjia-20261213-012417.db`），切换 `20261213-012516`，post 0 failure |

独立二进制与镜像内二进制哈希不同：独立构建带 `build vcs=git` 元数据（`vcs.revision=8726ada…`），镜像内构建在无 `.git` 的上下文里 `go build -trimpath`，没有 VCS 标记；同一份源码、同一组 flag、同一工具链，差异只在这段元数据。四个对象（独立二进制、镜像内二进制、镜像 tar、镜像 config id）分别记录，不互相替代。

## 十二、截图与 ZIP

- BEFORE：生产 v0.36.20，53 张（`runs/r19/ui-production-before`）。
- AFTER：生产 v0.36.21，53 张（`runs/r19/ui-production-after`），每张 `overflow_px=0`，遮罩逐点校验 `verify=True spread=0`。
- 交互状态：`desktop-live-6`、`desktop-live-6-full`、`desktop-live-picker`、`desktop-live-page2`、`desktop-live-6-again`。
- 实验室：六路实时画面与纯视频探针截图，标 `LAB`，不冒充生产。
- ZIP：`runs/r19/KANJIA-UI-ROUND-19-v0.36.21.zip` **22,005,474 B**，sha256 `6c0d2344b32771c4e87d309f75fcb7bcbfc9fe47fbf7fa5d9858d71c2e83f517`，179 个成员、176 张图（106 原始 + 5 交互 + 12 实验室 + 53 前后对照），`problems []`。
- 每张图记录：来源、版本、commit、采集时间、DPR、PNG 实际尺寸、`scrollWidth/clientWidth/overflow_px`、状态、问题 ID、类型、sha256、字节数；派生图另记 `derived_from` 与 `generated_at`。
- 脱敏：媒体矩形在**保存后的像素**上涂不透明遮罩，再把镜头名/状态/OSD 等标签矩形贴回，逐点采样校验；`rtsp://`、IPv4、8+ 位十六进制、24+ 位 token、`/volN/...` 路径与设备/人物名替换为稳定化名。

## 十三、清理（三轮测量）

| 阶段 | 主机 `runs/` | 主机 C: 可用 | 生产镜像 | 生产备份 |
|---|---|---|---|---|
| BEFORE | 666,653,574 B | 448.7 GB | v0.36.20 + v0.36.19 | 1 份（235715） |
| PRE_CLEANUP | 3,088,810,688 B（本轮峰值） | 439.45 GB | 同上 | 2 份（235715、003442） |
| AFTER_CLEANUP | 666,640,591 B（首轮）/ 见 CLEANUP 文档 | 452.2 GB | v0.36.21 + v0.36.20 | 2 份（003442、012417） |

保护集**动态生成**：以运行容器的不可变 `.Image` 与所有容器引用为准，不写死 tag、不按"比当前低的最高版本"猜。删除逐条、按 ID/绝对路径，未使用 `docker system prune`、未使用通配删除。详细分类字节与保留理由见 `docs/audits/CLEANUP-ROUND-19.md`。

## 十四、未完成 / NOT_RUN / BLOCKED

| 项 | 状态 | 原因与下一步 |
|---|---|---|
| RTSP 端到端音画同步（B/C/D 层） | NOT_RUN | 本轮把预算给了产品缺陷与备份门禁；下一轮按 B→C→D 分层做，B 层直接喂真实包 |
| 浏览器导出取消 / 混合音频 | NOT_RUN | 依赖真实导出会话，未在本轮排期 |
| 共享转码门禁 | NOT_RUN | 默认关闭，未验证慢消费者背压 |
| 主辅码流最小原型 | NOT_RUN | 本轮未动，下一轮独立小块 |
| 浏览器恢复 E2E（前后台、慢读、源退出） | NOT_RUN | 同上 |
| axe 无障碍扫描 | NOT_RUN | 同上 |
| KJ-UI-R19-002 修复 | OPEN | 已定位为浏览器连接预算；方案（独立 origin/端口或多路复用）下一轮实现并验证 |
| 真实 CI | BLOCKED | 账号级 422，见 §十五 |

## 十五、GitHub Actions：BLOCKED 的现状与工单

本轮只做一次核对，不重复触发、不改 workflow、不猜原因：

```
gh workflow run ci --ref main   → HTTP 422: Actions has been disabled for this user.
gh api repos/lebond2021/kanjia/actions/runs?per_page=5 → total_count 0
gh workflow list --all          → ci / release / android 三个 workflow 均 active
gh api repos/lebond2021/kanjia/actions/permissions → enabled=true, allowed_actions=all
```

给所有者提交用的工单文本（不代提交、不索取口令）：

> 主题：Actions disabled for user — HTTP 422 when dispatching a workflow
> 仓库：`lebond2021/kanjia`（public）
> 现象：`gh workflow run ci --ref main` 返回 `HTTP 422: Actions has been disabled for this user.`；`/actions/runs` 总数 0；三个 workflow 均为 active；`/actions/permissions` 显示 `enabled=true, allowed_actions=all`。
> 请求：请人工核查该账号的 Actions 状态并在必要时恢复。附上上述四条命令的输出与时间。

## 十六、资源与下一轮建议

- 本轮本地峰值 `runs/` 3.09 GB（含实验室数据与镜像 tar），清理后回落到 <1 GiB 量级；C: 从 448.7 → 452.2 GB。
- 生产磁盘 194–195 G used / 734–735 G free，录像自然增长与清理分开统计。
- 下一轮优先级：① KJ-UI-R19-002 的媒体连接方案（独立 origin/端口或多路复用）并在六路下复测页面自身请求；② B 层真实包 → C 层 SR → D 层同会话的同步链；③ 浏览器恢复与导出取消；④ 主辅码流最小原型。

## 十七、四张必备表格

### 17.1 功能 → commit → 测试环境/断言 → Release → 生产验收

| 功能 | commit | 测试环境与断言 | Release | 生产验收 |
|---|---|---|---|---|
| 无音轨 RTSP 出画面 | `f1fce48` | LAB 真实 ffmpeg 命令 + 对照 `-an`；浏览器 `readyState 4`、帧增量 243/240 | v0.36.21 | 生产六宫格内 5 路正常播放（其余为真实离线设备） |
| 实时画面扩容与选择器 | `30277e9` | LAB 六镜头：布局 1/2/4/6/9/16、分页、持久化、6/6 播放、手机 overflow 0 | v0.36.21 | 6 槽位 5 路在播、选择器 6 行 5 组、分页 2 页 |
| 备份轮转安全门禁 | `8726ada` | 18 用例全通过（含原始事故输入）；生产 dry-run 与一次真实创建 | v0.36.21 | 备份 2 份、index.json、完整性 ok |

### 17.2 每镜头：应录 / 覆盖 / 未知

| 镜头 | 应录 | 24 h 覆盖 | 未知 | 说明 |
|---|---|---|---|---|
| `14e50f073c83a0d2#1` | 是 | 99.92 % | 0 | 2 次部署重启 + 尾部索引滞后 |
| `14e50f073c83a0d2#2` | 是 | 99.91 % | 0 | 同上 |
| `4f83d53103567a43#1` | 是 | 99.91 % | 0 | 同上 |
| `27cb7f857b8750e1#1` | 否 | 不适用 | — | 设备离线，告警 55 open |
| `452e50038cb68949#1` | 否 | 不适用 | — | 未开录像 |
| `57374912c5a9a080#1` | 否 | 不适用 | — | 未开录像 |

### 17.3 最终镜像 / 回滚 / 清理

| 项 | 值 |
|---|---|
| 当前生产镜像 | `kanjia:v0.36.21`（config id `sha256:a0a1595a…`） |
| 回滚镜像 | `kanjia:v0.36.20`（`sha256:87a4c605…`，`-version` 可运行） |
| 备份 | `kanjia-20261213-003442.db`、`kanjia-20261213-012417.db`（均 `integrity ok`） |
| 删除对象 | `/tmp/v0362*.tar.gz` 逐条、旧镜像 v0.36.19、实验室容器与网络、`runs/r19` 中间产物 |
| 清理后复核 | `kanjia v0.36.21 (8726ada)`、healthy、三路录像推进、0 新增 ERROR |

### 17.4 GitHub 交付身份

| 项 | 值 |
|---|---|
| tag | `v0.36.21` → `8726ada9eda9d68db1b179214c27215a1bdc2f7b` |
| Release | id 479674700，发布 `2026-12-12T17:20:53Z` |
| 资产 | `kanjiad-linux-amd64` 20,950,416 B、`.sha256` 85 B |
| CI | BLOCKED（HTTP 422），本地门禁作为独立证据 |
