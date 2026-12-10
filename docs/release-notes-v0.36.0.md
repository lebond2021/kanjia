# v0.36.0 发布说明

> 状态：**已发布并已部署到生产**（2026-12-10）。源码 commit `63ce05f`，标签 `v0.36.0`；GitHub Release 带二进制与 SHA256；生产环境于 2026-12-10 10:52（+08:00）升级到该镜像。
> 升级后现场核对：容器 `healthy`、3 台摄像头 4 个镜头全部重连（`status=4`）、录像分段按 300 秒正常轮转（新段落 301 秒、可被 ffprobe 读取）、数据库就地升级且 `quick_check=ok`、人物库 3 人 / 特征 14 条 / 人工标注 3 条 / 事件 9604 条 / 分段 10085 条均未变化、人脸模型指纹为 `arcface-r50` + `sha256=4c06331c33c2` 且 14 条旧特征进入 `legacy` 待确认状态（没有静默继承）。
> 部署期间发现并修复了一个**部署脚本层面**的问题：镜像原先注入 `KANJIA_DATA_DIR=/data`，它覆盖 `config.yaml` 的 `data_dir`，使容器对着空库启动。第一次升级因此立即回滚（真实库全程未被写入），去掉该环境变量后重新构建并部署成功。见“已知限制”最后两条。
> Round 04 的两个 P0 媒体修复（RTSP 无参数集导致录不出文件、H.264 硬编码 hevc 解复用器导致永不解码）改变的是“有没有录像”，不改变数据库结构以外的东西。

## 本次变更

### 一、人脸回扫：从「点一次跑一批」变成有后台消费者的持久化队列

v0.35.1 的回扫有三个叠加问题：把「尝试」记成「完成」（`events.face_scan_ms` 在取帧之前就写，取帧失败直接跳过，之后再也不碰这个事件）；只按事件列表分页扫描，老事件永远够不着；候选「先删后写」，写失败就把旧数据一起丢了。

v0.36.0 的改法：

1. **看过才算完**——`face_scan_ms` 只在真的取到帧之后写；任务状态由新表 `face_scan_tasks` 表达（`pending / running / done / failed`）。
2. **不再够不着老事件**——入队是一条 `INSERT OR IGNORE … SELECT` 覆盖整个时间窗，认领按 `next_try_ms, event_id` 升序，谁最该跑谁先跑，不受事件列表分页上限影响。
3. **写失败不丢数据**——候选改成「先写新（文件名带 generation 后缀）、成功后再清旧」，且清理永远跳过 `person_id <> 0` 与 `face_labels` 引用到的行。
4. **历史人脸不再并进今天的候选**——合并窗口双向（事件时间 ±5 分钟），候选 `created_at` 取事件时间而不是入库时间。

### 二、真正的后台消费者（本轮新增）

**这是本轮最重要的行为变化：回扫不再依赖「用户点着页面」。**

- 服务启动即拉起一个后台 worker（`internal/runtime/face_worker.go`），与 HTTP 请求完全解耦；关掉浏览器、断网、刷新页面都不会让已入队的任务丢失。
- 启动时自动回收上一次进程遗留的 `running` 行（10 分钟租约），并把待办继续跑完。
- 有活就干、没活就睡：worker 按 `next_try_ms` 计算下一次唤醒时间，钳在 `[2s, 5min]` 之间；不是忙轮询，也不会拉起第二个 goroutine。
- 单实例、有界并发：同一时刻只有一批（默认 3 个事件）在跑，事件之间隔 2 秒；第二个回扫请求返回 **409**，不会两个请求抢同一批事件。
- 实时优先：只要有人在看直播（`hub` 里同一镜头订阅数 > 1），worker 就主动让路；让路累计超过 10 分钟会强跑一批，避免后台任务被永久饿死。
- 暂停 / 继续：`POST /api/faces/scan/pause`、`POST /api/faces/scan/resume`；暂停状态在 `GET /api/faces/status` 里可见。
- 用户主动取消（客户端断开）不会复活任务：取消走 `ReleaseFaceScanTask`，行回到 `pending` 而不是被丢弃，也不会被记成失败。

### 三、重试语义说清楚了

旧版「最多三次 + 2m/15m/1h」是自相矛盾的：第三次尝试就直接终态，1 小时那档永远走不到。现在明确为**最多 4 次执行**（首次 + 3 次重试），退避 2 分钟 → 15 分钟 → 1 小时。

失败按原因分类，而不是按错误字符串一刀切：

| 原因码 | 含义 | 是否重试 |
|---|---|---|
| `mount_missing` | 录像根目录当前不可用（挂载掉了） | 重试，30 分钟后，**永不判死** |
| `permission` | 权限或依赖暂时异常 | 重试，30 分钟后，永不判死 |
| `segment_pending` | 分段还在写（`moov atom not found` 但文件仍在增长） | 按正常退避重试 |
| `io_timeout` | 读取超时、I/O 错误、`no picture at` | 按正常退避重试 |
| `no_frame` | 抽帧成功但一帧都没解出来 | 按正常退避重试 |
| `store_failed` | 候选入库失败 | 按正常退避重试 |
| `interrupted` | 进程重启时正在跑 | 直接回队列 |
| `corrupt` | 确认损坏（`invalid data found`、`is a directory`、老文件 `moov atom not found`） | 终态，不重试 |
| `retention_deleted` | 录像已被保留策略删除 | 终态，不重试 |
| `event_deleted` | 事件已不存在 | 终态，不重试 |
| `cancelled` | 用户主动取消 | 终态 |

关键的一条：**挂载点掉了不再等于「录像没了」**。旧版把 `os.ErrNotExist` 判成永久失败，一次挂载抖动就能把所有录像永久放弃；现在先看录像根目录在不在，不在就归 `mount_missing`，一直等，等到挂载回来继续跑。

### 四、租约与过期写入

- 每次认领生成一个 claim token（crypto/rand，16 位十六进制）。
- **令牌保护的不只是任务状态，而是整批业务写入**：候选插入、候选合并、旧候选清理、`events.face_status` 更新，全部在同一个事务里，事务第一条语句校验 `state = 'running'` 且 `claim_token` 匹配；不匹配整体回滚，一行都不写。缩略图写在事务外，失败时由调用方删除，磁盘上也不留残留文件。
- 过期执行者的结果会被丢弃并记一条日志（`face scan: dropped a result of an expired claim`），不会覆盖新执行者的结果。
- 事件删除时级联删掉它的队列行（否则那行永远认领不到），另有一个 `PruneOrphanFaceScanTasks` 兜底。

### 五、重试不会重复入库

旧版靠 `(event_id, thumb_path)` 唯一索引防重复，但每次重试都会生成新的 generation 文件名，所以同一张脸在「候选已入库、任务状态没更新」的崩溃点重来一次就会变成两行。

现在每行候选带 `vec_hash`（128 维特征向量的 SHA256 截断 16 字节），唯一索引是 `(event_id, vec_hash) WHERE vec_hash <> ''`：同一张脸无论文件名怎么变都只有一行；被忽略的那次插入会把多写的文件记为 orphan 并删除。一个事件里有多张不同的脸仍然各自成行——向量不同，键就不同。

### 六、可观测性与手动控制

`GET /api/faces/status` 增加两块：

- `queue`：`pending / running / done / failed`、`due`（现在就该跑的）、`waiting`（在等退避的）、`blocked`（环境阻塞的）、`next_due`、`last_done`、按原因码的直方图。
- `worker`：是否在跑、是否暂停、最近一次运行时间、最近一批处理了几个、累计处理 / 让路次数、最近一次错误。

设置页「人脸识别」下面多了一行队列状态和两个开关：

- 状态行按人话列出：后台在跑 / 已暂停 / 未运行、上次动作距今多久、那批几个、给实时画面让路几次、待处理 / 到期 / 环境阻塞 / 已放弃 / 已完成、原因前 3 名（「存储没挂上 3 / 文件损坏 1」这种）、最近一次错误。以前「没进展」有三种完全不同的原因——在等退避、存储没挂上、真的没脸——界面上长得一模一样。
- `POST /api/faces/scan/pause` 与 `POST /api/faces/scan/resume` 对应按钮「暂停回扫 / 继续回扫」。需要把算力全部让给实时预览时用，状态在 `worker.paused` 里，重启后恢复为「不暂停」。

回扫结果摘要多了「N 个等存储恢复」，把挂载类失败从「失败」里分出来——它既不是失败也不是完成，等存储回来会自己接着跑。

### 七、性能：队列认领从「全表排序」变成「索引定位」

100k 事件、4.3 万待办时，单次认领从 13.45–14.96 ms 降到 0.34 ms（约 44 倍），`next_due` 从 7.6 ms 降到 48 µs（约 158 倍）。原因是索引从「按 state 单列」换成 `(state, next_try_ms, event_id)` 复合索引：等值 + 范围 + 排序一个结构走完，不再 `USE TEMP B-TREE FOR ORDER BY`。

注意这是**数据库队列吞吐**，不是 AI 回扫吞吐——真实回扫速度由推理耗时决定（真机单帧人脸推理约 1.7 s），两者不要混为一谈。

### 八、依赖与供应链

- `github.com/gorilla/websocket` v1.5.3 → v1.5.4-0.20240701034025-d67f41855da4，修 GO-2026-6278（WebSocket 掩码密钥使用密码学弱 PRNG）。`govulncheck ./...` 当前 0 条。
- `NOTICES.md` 补齐模型许可：仓库不分发任何 `.onnx`；Ultralytics YOLO 默认 AGPL-3.0、OpenCV Zoo 模型看各自声明、InsightFace **代码 MIT 但 `buffalo_l` 权重仅限非商业研究**。README 里「yolo11n.onnx 随仓库提供」的错误描述已改正。
- `scripts/deploy.py` 不再把 sudo 密码拼进远端命令行（那样会出现在主机的 `ps` 里），改为写进 channel stdin；`--password` 参数保留但会警告，推荐 `KANJIA_SSH_PASS` 或交互输入。

### 九、安全响应头

- 新增 `Content-Security-Policy-Report-Only`（先观察不拦截）、`Permissions-Policy`、`X-Content-Type-Options`、`X-Frame-Options`、`Referrer-Policy`。
- CSP 用 Report-Only 是因为现有页面用 `innerHTML` 拼 DOM、播放器用 `blob:` 与 XHR；直接强制会打断实时预览。观察一轮没有违规后再切强制。
- 队列里的 `last_error` 不再写本机绝对路径（`<data>` 代替 `data_dir` 与 `recordings_dir`）。

### 十、录像目录的挂载身份（P0 修复）

旧版录像模块**没有任何挂载校验**：`os.MkdirAll` 会成功，因为卷卸载后目录仍在——只是落在了宿主机的系统盘上。结果是一整天的视频被写进系统盘，直到盘满，而日志里看不出异常。

现在启动时记住录像根目录的设备号（`st_dev`），每次开新分段前比对；设备变了就拒绝开段并报错 `recorder: refusing to open a segment: …`，宁可缺一段也不写错盘。

同一套身份也用在回扫的失败分类上：目录存在但设备变了 → `mount_missing`（环境阻塞，30 分钟后重试，**永不判死**）；一旦成功解码出一帧，就说明卷在正确位置，告警自动清除。用设备号而不是 inode，是因为 overlayfs 会复用 inode，设备才是「同一个文件系统」的可靠证据。

### 十一、模型文件内容指纹与特征隔离

旧版模型身份只有名字（`arcface-r50` / `sface-128`），它描述的是向量维度，不是文件。换一个同样输出 512 维的权重文件，名字不变，新旧向量就在同一个空间里比较——相似度失去意义，却不会报任何错。

现在加载模型时对文件做**完整 SHA256**（流式读取，1 MB 缓冲，不把几百 MB 读进内存），结果缓存在 `Engine` 里，推理路径不重复计算。`GET /api/faces/status` 暴露 `model_fp`（完整）、`model_fp_short`（前 12 位）、`model_fp_state`（`ok` / `changed` / `unknown`）与 `faces_quarantined`。

指纹变化时的处理是**隔离而不是删除**：旧向量仍留在库里（`faces.model_fp` 与当前不一致），但 `KnownFaces` 只返回当前指纹的向量，不再参与匹配；人物库、人工标注、已确认关联一行不动。想重新启用旧特征，由管理员显式执行 `POST /api/faces/rebuild` 重建，不自动全库重算。

模型文件读不到（权限或损坏）时身份为 `unknown`，不阻断启动，匹配退回按名称的旧行为，状态里如实显示 unknown——不假装知道。

### 十二、人脸文件对账（只读）

新增 `POST /api/faces/files/reconcile`（管理员），扫描 `data_dir/faces` 并回答两个问题：磁盘上有哪些文件没有任何数据库行引用（孤儿），数据库里有哪些行指向的文件已经不在（缺失）。

- 引用来源覆盖 `faces.thumb_path` 与 `face_candidates.thumb_path`——只查候选表会把已录入人脸的缩略图误判成孤儿。
- `.tmp` 文件归入「临时」（正在写入），不算垃圾；越界的符号链接单独计数且不跟随。
- 样本只给 basename 与行号（`candidate:41`），不给绝对路径、不给人物信息。
- **没有删除入口**：传 `dry_run:false` 直接返回 400 `read_only`。清理需要人工判断，工具只负责把事实摆出来。

### 十三、凭据与安全策略

- `scripts/check_secrets.py`：工作树 / 暂存区 / 历史三种扫描模式，规则含私钥、`sshpass`、`echo | sudo -S`、URL 内嵌凭据、GitHub/AWS/OpenAI token、赋值型口令；只输出位置与规则编号，**从不输出凭据原文**；退出码 2 表示「没跑成」，不会被当成「干净」。
- CI 增加强制扫描步骤；`.githooks/pre-commit` 扫暂存区（`git config core.hooksPath .githooks` 启用）。
- 5 个维护脚本原先通过标准输入把口令喂给 `sudo -S`，写法让口令出现在主机 `ps` 里；改为经 SSH 通道的标准输入传递，命令行不再带口令。
- 新增 `SECURITY.md`：报告渠道、凭据规则、扫描能证明什么/不能证明什么、以及「先轮换、后决定是否重写历史」的顺序。


## 影响面

- **数据库**：新增 `face_scan_tasks` 表（含 `claim_token`、`last_reason`）+ 复合索引 `idx_face_scan_tasks_state_due`；`face_candidates` 新增 `vec_hash` + 部分唯一索引 `(event_id, vec_hash)`；`faces` 新增 `model_fp`；新增 `face_model_state` 表。`events` 表零改动。升级路径已在真实 v0.35.1 schema 上验证：样本事件初始化状态全部符合预期，`integrity_check` ok，人物库 / 人工标注 / 候选一行不少。
- **接口**：`POST /api/faces/scan` 新增可选 `retry_failed`、`reasons`；响应新增 `blocked`、`requeued`、`queue_failed`。新增 `POST /api/faces/scan/pause`、`POST /api/faces/scan/resume`、`POST /api/faces/files/reconcile`。`GET /api/faces/status` 新增 `queue`、`worker`、`model_fp*`、`faces_quarantined`、`detector_fp`。全部是增量字段，旧客户端不受影响。
- **配置**：无新增配置项，无默认值变化。
- **界面**：设置页人脸区块多「重试失败项」「暂停回扫 / 继续回扫」两个按钮，多一行队列状态；状态文案分四档（后台在跑 / 后台空闲 / 后台未启动 / 已暂停），不再把「空闲」显示成「未运行」。

## 升级注意

1. 升级前备份 `data_dir`：`kanjia.db`、`kanjia.db-wal`、`faces/`、`thumbs/` 与配置。运行中的数据库用 `VACUUM INTO`（备份接口用的就是这个）拿一致性快照，不要直接 `cp` 一个带 WAL 的库。
2. 升级后第一次打开不需要手动点：worker 启动时会把窗口内的 `person` 事件入队；已经确认过的（有 ≥0.5 质量候选，或扫过且 `face_status` 非空）直接标 `done`，不会被重扫。
3. 首次启动会把当前模型指纹「认领」给库里已有的特征向量（只填空值，不覆盖），日志里有一行 `face: model identity adopted … legacy_vectors=N`。这是升级的一部分，不需要人工操作。
4. **回滚**：换回 v0.35.1 二进制即可，多出来的表与列不参与旧代码的任何查询。`DROP TABLE face_scan_tasks` / 删列 **不是**推荐步骤，只在你确认不再需要队列历史时手动执行。
5. 升级后建议跑一次 `POST /api/faces/files/reconcile`（只读）留个基线，方便以后判断孤儿文件是新增的还是历史遗留。

### 十四、RTSP 摄像头没有参数集，录像永远起不来（P0，Round 04 修复）

v0.35.1 的 RTSP 源用 `-c:v copy` 直出裸流（`-f h264` / `-f hevc`），而摄像头的 SPS/PPS 留在解复用器的 extradata 里。裸流复用器不写 extradata，于是录制器在关键帧里找不到参数集，`open()` 直接返回 `recorder: no parameter sets in keyframe`，**一条录像都写不出来**，日志只有重复的 warn。

修复：拉流参数增加 `-bsf:v dump_extra=freq=keyframe`，把参数集在每个关键帧前重新插入。同一路摄像头 40 秒实测：修复前 18 次参数集错误、0 个分段；修复后 0 次错误、正常出段，首段 `ffprobe` 可解码（h264 1280x720）。

### 十五、H.264 摄像头永远 0 帧（P0，Round 04 修复）

解码器把解复用器写死成 `-f hevc`。ffmpeg 的 hevc 解复用器不会拒绝 H.264 码流，它只是**什么都不输出**，所以 H.264 镜头的解码进程“活着但永远没有帧”，移动侦测、AI、人脸全部静默。更糟的是 stderr 被一个没人读的 `tailWriter` 吞掉，日志只剩一句 `decode: ffmpeg exited, restarting`。

修复：先取第一个访问单元，用 `media.Sniff` 判断 H.264/H.265，再选择 `-f h264` 或 `-f hevc`；同时把 stderr 尾行带进错误。同一环境 90 秒实测：修复前 H.264 镜头 0 帧 0 事件，HEVC 镜头 96 帧；修复后两路 158 / 160 帧，120 秒复测 220 / 218 帧。

### 十六、一路重连不再切断全站录像（P1，Round 04 修复）

`consume` 在任何摄像头的 `reset` 上都调用 `Manager.Reset()`，而 `Reset()` 关闭的是**所有**摄像头的当前分段。一次闪断就让全站录像碎成多段。修复：新增 `ResetLens(lens)`，只重置发生重连的那一路。

同一处代码还补了两件事：录制器加锁（此前注释自称“不支持并发生产者”，却有四处并发调用）；`Sync`/`Close` 失败不再被记录成正常分段——新增 `segments.error` 列、`segment_errors` 计数和警告日志，磁盘写失败在库里看得见。

### 十七、存储身份落库（B1，Round 04）

原先的挂载身份只存在内存里，而且是在第一次成功写分段时才建立基线，解码成功还会重新认可。重启后如果挂错盘，第一次写入就把错误磁盘“扶正”。

现在身份写入 `storage_identity` 表（source + fstype + mountpoint，不含会随重启变化的设备号），启动时比对；不一致就拒绝开段，人脸回扫归类为 `mount_missing`（阻塞，不判死）；管理员确认新卷后才恢复写入。`GET /api/cameras/health` 的 `storage.ok/why` 直接给出原因。

### 十八、模型身份：不再替用户“盖章”（B2，Round 04）

升级遇到“有旧特征但没有身份记录”时，旧实现直接把新指纹写到旧向量上，状态显示“已确认”——如果模型文件在升级前就被换过，两个特征空间从此混在一起且无人知晓。

现在分三种状态：`ok`（已确认）、`legacy`（旧特征待确认）、`changed`（换过，旧特征隔离）。升级后默认 `legacy`，旧特征只与同样未验证的特征比较；管理员执行 `POST /api/faces/model/adopt` 才转为 `ok`。另外修掉三处：指纹未知时不再按名称兜底匹配、登记时一律重新提取特征（不复用候选里的旧向量）、同名换模型后被隔离的行现在能被 `rebuild` 选中。

### 十九、取消是决定，不是失败（B4，Round 04）

新增 `POST /api/faces/scan/cancel`：把等待中的任务标记为 `cancelled`，队列不再认领，恢复流程不会复活，“全部重试”也不会顺手带回——只有显式指定该原因才会重新排队。暂停（pause）仍然只是刹车，不动队列；进程退出时运行中的行靠租约回收，下次启动继续。

### 二十、摄像头健康接口与录像缺口工具（H/G，Round 04）

- `GET /api/cameras/health`：每路给出 `stalled`、`last_frame_ms`、`first_frame_ms`、`subs`、`drops`，每个镜头给出 `segments`、`segment_errors`、`last_end_ms`、`waiting_key`，外加存储身份。此前“在线但十分钟没有一帧”在页面上和指标里都看不出来。
- `cmd/kjcover`：按时间轴算覆盖，把每个空洞归因为 `event_without_recording`（有事件没录像）、`write_error`、`before_retention`、`unexplained`；`-probe` 用 ffprobe 实测可播时长，明确区分“索引里有行”和“文件真能播”。只读打开数据库，不改任何数据。

### 二十一、pre-commit 钩子此前从未启用（Round 04）

`.githooks/pre-commit` 一直存在，但 `core.hooksPath` 是空的，所以它从未运行过。现在已设置并加入自检（`check_secrets.py --hook`），钩子未启用会被当作失败而不是通过。

## 已知限制

- **未做资源配额隔离**：回扫与实时预览/录制之间没有独立的 CPU / FFmpeg 配额，靠「有人看直播就让路 + 单批 3 个事件 + 事件间隔 2 秒」约束，另有 10 分钟封顶防止永久饿死。**带载性能未测量**：首帧 P95 与 AI 延迟 P95 的 ≤10% 目标本轮没有数据，不能声称达标。
- **模型指纹只隔离、不重算**：换模型后旧向量被隔离（不再参与匹配），但不会被自动重算成新空间的向量，也不会被删除。要恢复识别，需要管理员执行 `POST /api/faces/rebuild`。另外，模型更换后同一张脸在新模型下会生成新的 `vec_hash`，旧候选不会被自动去重——这是刻意选择（删旧候选等于丢历史），已记入技术债。
- **回扫命中率提升幅度未在真机量化**：本轮只有合成媒体与旧库演练，生产仍是 v0.35.1。
- **媒体链路只在合成流上验证**：RTSP 录像与 H.264 解码的修复由本地 MediaMTX + ffmpeg 合成流验证，**没有接触真实米家设备**；MISS/MIoT 会话、云鉴权、P2P 打洞的结论全部来自源码。
- **主辅码流不能按消费者选择**：`Role` 字段写了但没人读，实时页与录像共用同一清晰度。
- **录像与观众共用订阅者队列**：队列满时录像也会丢帧（不阻塞发布者），这是下一轮要做“录像优先”的原因。
- **分段没有大小上限**：长时间不产生 IDR 的摄像头会把单个文件写到无限大。
- **长跑未完成**：30 分钟空载基线已跑；2 小时并发、24 小时稳定性 **NOT RUN**，改由生产环境连续运行观察（见 ROUND-05 报告）。
- **生产库存在历史索引漂移**：升级前就有 3276 条 `segments` 行指向已不存在的文件（保留策略先删文件、后删行，进程在中间退出时会留下这种行）。本轮没有批量删除它们，`cmd/kjcover` 会把这类空洞归因为 `before_retention`，保留一致性修复排在下一轮。
- **生产凭据为所有者已知悉并接受的历史风险**（OWNER_ACCEPTED_RISK，KJ-R02-001 / KJ-R03-001）：不再作为发布阻塞项，仓库内没有有效凭据，扫描门禁保留。详见 `docs/audits/ROUND-03-REPORT.md` §2。
- `govulncheck` 通过只代表该次扫描范围内没有已知漏洞通告，不等于系统没有漏洞。

## 资产

正式发布产物（2026-12-10）：

| 项 | 值 |
|---|---|
| 源码 | commit `63ce05f`，标签 `v0.36.0`，已推送到 `main` |
| Release | https://github.com/lebond2021/kanjia/releases/tag/v0.36.0 |
| 二进制 | `kanjiad-linux-amd64`，20,737,040 B，`kanjia v0.36.0 (63ce05f) linux/amd64 go1.26.12` |
| 二进制 SHA256 | `2c4c98ae2adba587baeb92ed1dbbaf2c5357542e4e457b275a8dffed5e72e83a` |
| 部署镜像 | `kanjia:v0.36.0`，本地构建 id `sha256:168205e1cd874ea7aebbc5b90fa57b30ee5a20f90001658eb25d79640dae3163`；生产 `docker load` 后 id `sha256:33b5f6ea4d2e5ec182522478abc31dd0a88395888a8af84a309d58a084217ac7`（同一份 tar，两个 Docker 存储驱动对 config 摘要的计算不同，`-version` 与内容一致） |
| 镜像 tar.gz | 214,064,993 B，SHA256 `e800e92b5651221e0db0e4599c3ce69092782674165f0e202c14ab45ca2f5f8b` |
| 镜像仓库 | **未推送**：当前 GitHub token 只有 `repo/workflow/gist/read:org` 权限，没有 `write:packages`。镜像以 tar.gz 形式随 Release 与生产主机保存，未发布到 ghcr.io。 |

构建方式（已提交进仓库）：`docker build -f docker/Dockerfile --build-arg VERSION=v0.36.0 --build-arg COMMIT=63ce05f -t kanjia:v0.36.0 .`；生产升级：在 `/vol5/1000/kanjia/docker` 用 `KANJIA_TAG=v0.36.0 docker compose up -d --no-build`，回滚只需把 `KANJIA_TAG` 改回 `latest`。

## 审计报告

- 本轮主报告：`docs/audits/ROUND-04-REPORT.md`（16 节，含媒体实验室、性能、门禁与双轨结论）
- 本轮审计报告：`docs/audits/AUDIT-ROUND-04.md`（确认的缺陷、被证伪的怀疑、未验证清单、复验步骤）
- 媒体管线基线：`docs/audits/MEDIA-PIPELINE-BASELINE.md`（会话、共享、FFmpeg 清单、时间戳、分段写入路径）
- 历史轮次：`ROUND-03-REPORT.md`、`AUDIT-ROUND-03.md`、`ROUND-02-REPORT.md`、`AUDIT-ROUND-02.md`、`ROUND-01-REPORT.md`
