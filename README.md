# kanjia（看家）

自建小米摄像头 NVR：**单进程、单二进制**，用来取代 `go2rtc + Frigate + micam 录像` 的三件套。

- **取流**：小米官方 `libmiot_camera_lite`（自研 cgo 动态绑定）。一条会话带多通道 → CW500 双摄同一条会话两路同时在线，上游会话数比 go2rtc/Frigate 少一半。
- **录像**：自研 fMP4 分段器，关键帧对齐切段、断电可播、逐段索引、精确 seek。
- **回放**：HTTP Range 直出原始 fMP4（无转码）；直播 `fMP4 over HTTP` 与 `HLS`。
- **事件**：运动检测（8×8 格均值差 + 帧确认 + 冷却 + 暗帧过滤）+ YOLOv8/v11 ONNX（CPU，ORT 1.32），事件入库、带框缩略图、pre/post 秒切片（`ffmpeg -c copy`）。
- **对外**：MQTT（Home Assistant 自动发现 + 事件推送 + 快照）、Webhook（HMAC-SHA256 签名）、内置 Web UI。

许可：MIT（见 `LICENSE`）。第三方与参考项目见 `NOTICES.md`。

## 状态

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M0 | 骨架：config / store / auth / http / 构建链 | **完成**（NAS 上已跑通） |
| M1 | 取流内核：cgo 绑定 + hub（单上游、GOP 回放、丢帧统计、世代重置） | **完成**（真机双摄单会话 282+280 帧） |
| M2 | 录像与回放：fMP4 分段、入库、时间轴、Range | **完成**（3 镜头在录、段可播） |
| M3 | 运动与事件：解码管道、检测器、缩略图、切片 | **完成**（真机产出事件与 10s 切片） |
| M4 | AI：ORT 接入、YOLO 解码 + NMS、带框缩略图 | **完成**（person 0.719 / vehicle 0.557 真机命中） |
| M5 | 对外协议与前端：live fMP4 / HLS / RTSP / MQTT+HA / Webhook / 五页 UI / 设置 | **完成** |
| M6 | 打包与迁移：安装脚本、systemd、compose、迁移 runbook | **完成** |
| M7 | 小米凭据：passToken 铸造 + 12h 前自动刷新 + 96009 自动重铸 | **完成**（自有 OAuth 链，重启不丢） |
| M8 | 前端重构：ES module 六页、MSE 直播、A/B 回放、时间轴、事件墙、设置分区 | **完成** |
| M9 | 云台：MIoT spec RPC 会话 + 预置位/校准/追踪开关 + 实时页云台面板 | **完成（限云台能力）** |
| M10 | 设置体系：9 分区、存储面板与目录校验、每镜头覆盖、AI 自检、参数越界 400 不再静默归零 | **完成** |
| M11 | 通知与存储闭环：SMTP 邮件 + 通知策略、转码缓存上限与手动清理、区间导出、VAAPI 硬件编码 | **完成** |
| UI-2 | 界面精修：设计令牌、组件收敛、SVG 图标、六页统一外壳、三档断点、无障碍与触控 | **完成** |
| M12 | 共享与接入：免登录看板、API 密钥（读/写 scope）、备份与恢复、诊断包 | **完成** |
| M13 | 检测与识别：三层检测开关、回放检测索引、人脸识别（YuNet + SFace）与按人通知 | **完成** |
| M14 | 规则与保留：分时段计划（检测/通知窗口）、按事件类型分级保留 | **完成** |
| M15 | 稳定性专项：写入串行化与重试、退出时序、录像索引对账、错误可观测、逐功能审计；事件切片补齐、存储巡检 | **完成** |
| M16 | 检测可用性：运动检测打分改为格均值差值（默认 0.03）、排除区改在真实画面上涂选、检测关闭时事件页给出提示 | **完成** |
| M17 | 检测召回修复：帧缩放（检测器只看到左上角）、事件按类型分开合并、连续在场每 2 分钟切一条 | **完成** |
| M18 | 误报治理：固定目标抑制（灯笼/门灯/停车）、运动门控让排除区对 AI 生效、按类型阈值（person/vehicle/pet） | **完成** |

## 仓库与发布

源码在 <https://github.com/lebond2021/kanjia>，`main` 是唯一长期分支。每次改动直接提交到 `main` 并推送。

仓库里带了两个工作流（`.github/workflows/ci.yml`、`release.yml`），逻辑是先 vet/test 再构建、tag 上发布带 sha256 的二进制。**但当前账号的 GitHub Actions 被平台禁用**（`gh workflow run` 返回 `Actions has been disabled for this user`），所以发布不依赖 CI，改由本地脚本完成——工作流留着，等 Actions 恢复可用就直接生效。

发版用脚本，不要在网页上手工建 tag：

```powershell
# 工作区必须干净、当前在 main
.\scripts\release.ps1 -Tag v0.2.0
```

脚本先本地构建 `dist/kanjiad-linux-amd64`（构建不过就不打 tag），算出 sha256，打附注 tag 并推送，再用 `gh release create` 把二进制与校验和挂到 Release 上；`-Notes` 可以传自定义发布说明。

版本号从 tag 注入（`-X kanjia/internal/version.Version`），`kanjiad --version` 与 `/api/health` 里的 `version` 都能对上；工作区没打 tag 时是 `dev`。

### 界面规范（UI-2）

**令牌**。所有颜色、间距、圆角、字号、阴影、动效都在 `assets/css/tokens.css` 里，`app.css` 里一个原始色值都没有（验收脚本会数）。`--faint` 从 `#63707f` 提到 `#7d8b9c`，在 `--surface` 上对比度 5.18:1，正文小字终于过了 WCAG AA 的 4.5:1。

**组件收敛**。之前同时存在两套开关（`.switch` 38×22 带 `<i>`、`.sw` 34×20 用 `appearance:none`，视图里只用后者）和 102 处内联 `style=`。现在只有一套 `.sw`、一套 `.field`、一套 `.card`（`.card-head/.card-body/.card-foot/.card.flush`）、一套 `.table-wrap`（表头吸顶、斑马纹、`.num` 等宽数字）、一套 `.toolbar`。内联样式降到 28 处，剩下的全是动态宽度和颜色。

**外壳与图标**。六个页面统一 `.page-head`（标题 + 说明 + 右侧动作）。图标是 `index.html` 里的一段内联 SVG sprite（29 个 symbol），`ui.js` 的 `icon(name)` 用 `<use href="#i-…">` 取，零依赖、无图标字体、不用构建工具。

**断点**。1200 / 900 / 560 三档。560 以下：事件卡两列、概览只留 4 张静帧、tab 条右侧渐隐提示可滚动、设置页导航变成横向胶囊条。

**无障碍与触控**。全局 `:focus-visible` 焦点环、弹窗 `role="dialog"` + ESC + Tab 焦点陷阱 + 关闭还原焦点、`aria-live` 的 toast、`@media (hover:none)` 下浮层常显且按钮 ≥44px、`prefers-reduced-motion` 关动效。

**验收**。`scripts/_ui_polish.js` 跑 38 项：令牌非空、对比度、六页 × 三档宽度都有 `.page-head` 和图标、无横向溢出、焦点环、触控尺寸、无异常。截图脚本 `scripts/_shots_ui.js` 出 1440/390 两套到 `runs/ui/`。

### 通知与存储（M11）

**通知**。事件通知原本只有 MQTT 和 webhook，`config.Notify` 里那 6 个 SMTP 字段从来没被读过。现在补齐了三层：

- 通道：MQTT / webhook / **邮件**（`internal/notify/mail.go`，零依赖，465 走隐式 TLS、587 走 STARTTLS，图片以 `cid:thumb.jpg` 内联在 HTML 里，失败按 0/1/3 秒重试三次）；
- 策略：`notify_enabled`（总开关）、`notify_types`（只推哪些类型，空=全部）、`notify_min_score`（低于分数不推）、`notify_quiet_start/end`（静默时段，支持跨零点）、`notify_cooldown_sec`（同镜头冷却）；
- 自证：设置页「测试 Webhook / 测试 MQTT / 测试邮件」三个按钮走 `POST /api/notify/test`，未配置时返回中文原因而不是静默失败。

**缓存上限**。`cache_limit_gb` 之前只是个能存能读的数字，没有任何清理逻辑。现在 `Runtime.sweepCache` 随保留策略每小时跑一次：超过上限就先降到 90%，从最旧的文件开始删，**10 分钟内写入的文件一律跳过**（那是正在写的 HLS 切片和转码产物）。手动清理走 `GET /api/cache`（用量）+ `POST /api/cache/purge`（`{"dry_run":true}` 缺省就是预演，页面上的「预览」按钮只报「将删除 N 个文件，释放 X」）。

**区间导出**。时间轴上拖选一段，`GET /api/export/plan` 先算段数/字节/时长/空隙，确认后 `GET /api/export` 用 ffmpeg concat 无损拼成 mp4 下载；单次上限 600 段，超了会在响应头 `X-Kanjia-Segments` 里标出并截断。空窗口返回 404 `export_empty`。

**VAAPI 编码**。转码原来固定走 libx264，NAS 的 i5-12400 有 iGPU 却在闲着。现在启动时真跑一帧探测 `h264_vaapi`（`/dev/dri/renderD128`）：可用就走 `-vaapi_device … -vf format=nv12|vaapi,hwupload -c:v h264_vaapi`，不可用自动回退 CPU 并把原因写进 `system/info.encoder.error`。设置页「转码编码器」可选 `auto` / `vaapi` / `libx264`，当前生效值显示在旁边。实测这台 NAS：`avc_codec = h264_vaapi`。

取舍：硬件编码省 CPU 但码率控制比 x264 粗一点，画面细节多时同码率略糊；`auto` 是默认值，想要稳定画质就手动选 `libx264`（每观众约 1 核）。

### 共享与接入（M12）

**共享看板**。给家人或访客看画面，不必把管理员令牌递出去：`POST /api/boards` 建一块看板（名称、1/4/9 宫格、镜头白名单、是否显示事件条、有效天数），返回一个 32 字符的随机链接 `http://<host>/share/<token>`。链接页是独立的 `share.html`，不加载管理员那套模块，只用令牌访问 `/api/share/<token>/…`（配置、直播 fMP4、事件条缩略图）。

- 令牌只存 SHA-256，库里看不到明文；「换链接」会原子替换哈希，旧链接立刻 404；
- 停用、过期、删除都是同一个 404 `链接无效或已过期/已停用`，不泄露是哪一种；
- 看板只能读：没有 PTZ、没有设置、没有录像删除；
- 分享页同样走 720p H.264 转码（`?height=` 可调），MSE 低延迟，浏览器不支持 MSE 时回退直连 fMP4。

**API 密钥**。给脚本和 Home Assistant 用：`POST /api/apikeys` 生成 `kj_<10hex>_<secret>`，明文只在创建响应里出现一次，库里存前缀 + SHA-256。`X-API-Key` 头或 `Authorization: Bearer` 都能带。

- scope：`read`（只允许 GET/HEAD）和 `write`（全部）；
- 只读密钥打写接口返回 403 `read_only`，吊销后立即 401；
- 空 scope 视为拒绝（不是放行），审计里能看到 `apikey.create/delete`。

**备份**。`GET /api/backup` 用 SQLite `VACUUM INTO` 生成一致性快照（不中断录像），打成 `manifest.json + config.yaml + kanjia.db` 的 tar.gz，文件名带时间戳。

**恢复**。`POST /api/backup/restore`（multipart `file`，≤256 MB）先解包校验：manifest 的 `app` 必须是 `kanjia`、快照要能被 `store.Open` 打开且 `Counts` 可读、`config.yaml` 要能解析。校验通过后写进 `<data>/restore-pending/`，响应「备份已校验并暂存，服务将重启以应用」，然后 `Restart=always` 重启接管：`internal/restore` 在打开数据库**之前**把现有 db/config 复制到 `<data>/backup/pre-restore-<ts>/`，删掉 `-wal/-shm`，装上新文件。校验不过一律 400，线上数据不动。

**诊断包**。`GET /api/diagnostics` 出一个 tar.gz：`info.json`（版本/运行时长/计数）、`settings.json` 与 `config.redacted.yaml`（密码类字段替换成 `***`）、`probes.json`（ffmpeg 版本与 `libx264`/`h264_vaapi` 支持、MIoT 库、AI 模型、`/dev/dri/renderD128`、三个目录是否可写、RTSP 连通性）、`audit.json`（最近 200 条）。发给别人排查时不必手工删凭据。

**验收**。`scripts/_m12_check.py`（API 级 23 项：看板增删改换链、过期/停用/删除全 404、密钥读写 scope、备份内容与清单、恢复拒收垃圾包、诊断包脱敏）与 `scripts/_ui_m12.js`（UI 级 14 项：两个新分区的表单与表格、分享页出画 `1280×720`、事件条 12 条、无页面异常）。

### 检测与识别（M13）

**三层开关**。运动检测与 AI 检测各自沿「镜头 → 相机 → 全局」继承，每一层都是三态（开 / 关 / 继承）。解析顺序是就近优先：`lens.settings_json` 里有值就用它，否则看 `camera.settings_json` 的 `detect`，最后落到全局配置。相机页每张卡片上有两个下拉，设置页的「每镜头覆盖」表格直接显示生效值和它的来源（`镜头`/`相机`/`全局`）。

- 关键解耦：解码管线是否建立只看「这一路需不需要采样」，不再看运动检测开没开。关掉运动检测但保留 AI 时，解码器照常跑、照常存最新帧喂给 YOLO，只是跳过灰度/哈希/运动事件——这样「只识人不动检」才成立。
- 改开关要重建管线，所以 `PUT /api/lenses/{id}/settings` 在 `motion.enabled`/`ai.enabled` 出现时会重启该相机；只改阈值、冷却、排除区则热更新，不打断录像。

**回放检测索引**。回放页左下有两个 tab：录像段 / 检测索引。检测索引按 5 分钟分桶拉 `GET /api/detections`，画一条与时间轴等宽的堆叠密度条（按类型着色），下面是缩略图列表：点条目从「事件前 3 秒」起播，`n`/`p` 跳上/下一个，类型 chips 可只看人/车/宠物。分桶在服务端用 `(start_ms / bucket) * bucket` 对齐，前端窗口也必须按同样规则取整，否则永远对不上键（这个坑踩过一次，密度图整块空白）。

**人脸识别**。两段式：YuNet 找人脸（640×640 输入，8/16/32 三个步长，`score = sqrt(cls·obj)`），五点对齐到 ArcFace 模板后送 SFace 出 128 维特征，余弦相似度 ≥ `match_threshold`（默认 0.42）且比第二名高 `match_margin`（默认 0.06）才算同一个人。

- 远景人脸只有十几像素，整帧检测会直接漏掉：所以先按 YOLO 的 person 框外扩 18% 裁出来，短边不足 320 就最多放大 4 倍再检测，坐标再映射回原图。开人脸时解码尺寸从 640 提到 960，这是召回率的关键一步。
- 识别在事件落库后异步跑（`go r.recognizeEvent(...)`），不阻塞录像；结果写 `event_faces`，事件列表与详情直接带 `faces:[{name,score,person_id}]`，卡片上显示名字徽章。
- 通知：设置页「按人通知」的 chips 写 `notify_persons`，命中白名单才发（对 MQTT / webhook / 邮件同时生效）；不选就是全部。
- 只在本机：模型在 `<data>/models/{yunet,sface}.onnx`，特征向量与录入缩略图都在 `<data>/faces/`，不上传云端。
- 人物库：`POST /api/persons` 建人，`POST /api/persons/{id}/faces` 用上传照片或 `{event_id}` 从历史事件录脸，`POST /api/faces/test` 拿一张图试识别（返回框、分数、匹配到谁），设置页里都有对应按钮。
- **录脸不用自己找照片**：每张检测到的脸都会连同特征写进 `face_candidates`（`<data>/faces/` 里留裁剪图），设置页的「录入人脸」弹窗直接列成缩略图网格，点一张再点「录入所选」即可；`POST /api/faces/candidates/scan {event_id:0}` 会从最近事件往回扫，凑够 8 张可用人脸就停，用于补历史。
- **只收看得清的脸**：候选入库前过质量闸门 `score ≥ 0.80 且短边 ≥ 40 像素`（`internal/runtime/face.go` 的 `goodCandidate`）。早期把 23×26 像素、分数 0.77 的裁剪也收进去，选择器里全是一团糊——宁可在没有清晰人脸时显示空态提示，也不给用户看马赛克。模糊时页面会提示「等人走近镜头后点扫描」，上传照片仍作为兜底。
- **去黑边再裁剪**：解码帧是 960×960 的 letterbox（上下补黑），而检测框是按 16:9 视频区归一化的。直接按框裁会切到黑边上，等于没做人脸检测——`contentRect` 先扫掉均匀黑边，再按人框裁剪，坐标最后加回偏移。当前这台机器最近 80 个事件里的「person」框其实都是画面底部 5% 的小误检，所以候选一直是空的：没有人靠近，就没有可录的脸。

**顺带修掉的真 bug**。`confirmDialog` 原来先 `close()` 再 `resolve(true)`，而关闭回调先 `resolve(false)`——Promise 只认第一次，于是**所有确认框的「确定」都被当成取消**（删录像、清缓存、删人物全都不生效）。改成先 resolve 再关闭。另外修了录入弹窗把 `#fpGo` 当弹窗正文查（它在 footer 里，永远是 null）、`await` 之后用 `e.currentTarget`（事件结束后为 null）、以及 `face.Box` 缺小写 json tag 导致前端显示 `NaN×NaN`。

**验收**。`scripts/_face_check.py`（API 级：状态、开关、试识别、建人、录脸、缩略图、再识别命中、删除回基线）、`scripts/_ui_face.js`（UI 级 11 项，含真实文件上传与删除确认）、`scripts/_ui_m13.js`（三层开关切换持久、检测索引 10 条可跳转、密度条绘制、无页面异常）。

### 规则与保留（M14）

**分时段计划**。设置页新增「计划与保留」：一条计划 = 一周里哪些天（周一为首位的位掩码，`1..127`）+ 一个时间窗（`22:00–07:00` 这种跨零点写法直接支持）+ 作用镜头（空 = 全部）+ 三个意图（运动检测 / AI 检测 / 发通知）。

- 语义是「**窗口内才做**」：计划生效时，只有时间窗内的时段才检测；计划外一律静默——不解码灰度、不跑 AI、不触发事件、也不发任何通知（MQTT / webhook / 邮件统一被 `planNotify` 拦掉）。解码器仍在跑，所以实时预览不受影响。
- 只想限制通知、不想停止检测时，把「运动/AI」都勾上、只取消「发通知」。
- **优先级**：镜头专属计划压过「全部镜头」计划；同一镜头命中多条计划时三个意图取并集。判定结果写进每个 `lensMotion` 的原子量（`-1` 无计划 / `0` 拦 / `1` 放行），每帧只多一次原子读，`scheduleLoop` 每 30 秒重算一次，HTTP 改完计划立即 `RefreshPlans()`，不用等下一跳。
- 跨零点用「分钟数」比较：`start > end` 表示跨天，命中条件是 `cur >= start || cur < end`，所以周一 22:00–06:00 会覆盖到周二凌晨。

**按类型保留**。事件表里 `type` 已经有 `person/vehicle/pet/motion/object`，保留策略改成「按类型覆盖统一天数」：`event_retain_by_type` 里给了天数的类型按自己的窗口清理（每批 500 条、最多 20 批），没给的落到 `event_retain_days` 的统一窗口，`0` 仍是永久。清理事件时连带删 `event_faces`，避免人脸关联变孤儿行。录像段的保留与这条链路无关，仍由「录像与存储」决定。

**验收**。`scripts/_m14_check.py`（API 级：计划 CRUD、空名/空天/起止相同都返回 400 并指出字段、`/api/schedules/now` 能看到计划、`PATCH {enabled:false}` 部分更新、按类型保留往返与越界拒绝）、`scripts/_ui_m14.js`（UI 级：分区渲染、弹窗建计划、跨零点显示 `22:30–06:15`、镜头标签、停用、删除确认、按类型保存后回读）。回归 `_ui_m8.js`/`_ui_m13.js`/`_ui_face.js` 全绿。

**顺带修掉的真 bug**。`decodeJSON` 用 `DisallowUnknownFields`，而两个新 handler 收到解析错误后只 `return` 没写响应——浏览器发 `{...row}` 这种带 `id`/`created_at` 的 body 时会拿到 **200 空响应且什么都没改**（切开关看起来「点了没反应」）。现在统一 `writeErr(w, err)`，前端也只发计划字段。这类「静默成功」比 400 更难查，写新 handler 时别省这一行。

### 稳定性专项（M15）

一次「每一项功能都测一遍、日志里到底在报什么」的清理。起因是 24 小时日志里 401 条 WARN：**318 次 `ai: event extend failed` + 37 次 `ai: event insert failed`，全是 `database is locked (517)`**，还有 12 次 `clip path update failed: sql: database is closed`；磁盘上有 2234 个段文件，`segments` 只有 2126 行——**108 个录像回放看不到、保留策略也删不掉**。

**写入串行化**。SQLite 单写者，之前 50 处 `Exec` 全是裸写，`busyRetry` 只包了登录 token 和审计，AI 事件、切片、段索引互相撞车。现在 `internal/store` 里所有写走 `s.exec()`（`writeMu` 串行 + 20/50/150/400/900ms 退避重试），读走 `s.query()`，多语句走 `s.writeTx()`（整事务重放）。重试耗尽返回 `ErrBusy`，关库期间返回 `ErrClosing`，HTTP 层映射成 **503 + `Retry-After: 2`**（`code:"busy"`），不再假装成功。

**退出时序**。`Stop()` 原来只等 5 秒就返回，`main` 紧接着 `store.Close()`，后台还在写的事件/切片就撞上 `database is closed`。现在 `stopping` 标志先立起来，等待上限 20 秒，`stopOnce` 保证重复调用安全；HTTP 侧用 `BaseContext` 把流式请求（MSE/HLS/转码）一起取消，否则 `Shutdown` 会一直等它们。

**录像索引对账**。录像先落盘再写索引，写索引失败的文件就成了「黑洞」。`ReconcileRecordings` 扫描 `<recordings>/<cam>/<lens>/<YYYYMMDD>/<HHMMSS>.mp4`：缺行的用 `ffprobe` 补时长/编码/分辨率后插入（`closed=true`），有行无文件的删行；90 秒内还在写的文件跳过。同一趟还清切片：没有事件引用的 `.mp4` 删掉（10 分钟内跳过），`clip_path` 指向已消失文件的把列清空。启动后第一跳 + 每小时自动跑，也能在设置页「备份与诊断 → 录像索引对账」手动检查/执行；上次结果写进 `settings`，重启后还在。

**错误可观测**。5xx 之前只有 `status=500`，响应体统一 45 字节 `internal error`，日志里没有任何原因。现在 handler 的 `err` 会进访问日志（5xx 用 error 级别），响应仍是脱敏的 `internal error`，但排查时有原文可查。同时把 2xx 的访问日志降到 debug：以前一天 1.1 万条 INFO 把两条真错误埋了。

**逐功能审计**。`scripts/_audit_all.py` 走 16 个域、50 项断言：鉴权、健康与系统、相机与镜头、预览与直播、录像与回放（含 `Range` 取段）、事件、检测索引、人脸与人物、计划、设置（越界必须 400）、存储与缓存、导出、维护（对账/备份/诊断包）、共享与 API 密钥、云台、诊断包可达性。全部通过。

**验收**。`scripts/_reconcile_check.py`（dry-run 不写库、apply 补录 106 个文件/777 MB、第二次运行 0 补录 0 删除）、`scripts/_ui_m15.js`（设置页对账卡：检查给出计划、执行给出结果、上次对账行更新、无页面异常）。重启后日志：`database is locked` 0、`database is closed` 0、5xx 0、ERROR/WARN 0；`go vet` 干净、`go test ./internal/...` 全绿。

**事件切片补齐**。切片在事件发生时切，进程重启、那一刻还没入库的段、或 ffmpeg 被打断，事件就只剩缩略图——库里 1926 个事件里有 130 个没有切片。`BackfillClips` 用 `EventsMissingClips` 找 `clip_path` 为空且已结束的事件，按时间找覆盖它的段（`SegmentAt`），用 `-c copy` 从原段里裁出对应区间，不重新编码，所以补一个切片只要几百毫秒。90 秒内的事件跳过（还在切或段还没封口）；找不到覆盖段的计入 `skipped`——通常是那个段已被保留策略删掉，这类事件补不回来了，每小时重试一次也只是 9 次索引查询。设置页「事件切片补齐」可以看缺口或直接补，后台每小时自动补 8 条。真机补出 **70 个切片 / 163.9 MB**，失败 0。

对账和补齐共用一把磁盘锁：两者都要走录像树、都要 fork `ffprobe`/`ffmpeg`，同时跑会跟三路录像抢盘——曾经把一个 12 秒的 `-c copy` 拖到 45 秒超时、ffmpeg 被信号杀掉。现在同一时刻只允许一个任务，撞上时返回 **409 `storage_busy`**（前端提示稍后再试），后台那一份则安静跳过；单个切片的上限也从 45 秒放宽到 120 秒。


**存储巡检**。`PatrolStorage(ctx, days)` 回答三个问题：哪段没录上、录了多少、盘和库对不对得上。按镜头把段按时间排序扫一遍，两段之间超过 5 分钟的算缺口（保留最长的 20 处），覆盖率 = (窗口 − 缺口) / 窗口；磁盘侧用 `AllSegments` 建索引集合，统计「盘上有但库里没有」「库里有但文件不在」「0 字节文件」。只读，不删任何东西——清理归保留策略。真机 7 天：2308 段 / 47.1 GB / 平均覆盖 32.3%，3 个文件没入库、0 条索引悬空、0 个空文件；缺口集中在 11-25 16:35 到 11-30 10:01（设备刚上线那几天没开录像），属于现场事实而不是故障。

**单写连接（517 的真正来源）**。上面对账补完之后，运动事件开始正常产生、写入频率上来了，`database is locked (517)` 又回来了——连登录都开始 503。517 是 `SQLITE_BUSY_SNAPSHOT`：连接 A 先读、连接 B 提交、A 再写时快照已经过期，busy handler 对这种错误**不重试**，`writeMu` 也拦不住，因为 `Audit` 和备份的 `VACUUM INTO` 走的是池里的裸连接。现在 `Store` 除了读池（4 连接）再开一个**只有 1 条连接的写句柄** `wdb`，`exec`/`writeTx`/`migrate` 全部走它，`Audit` 与备份的 `VACUUM INTO`/`wal_checkpoint` 改走 `ExecWrite`（同一把写锁）；跨包写不再有「读池里顺手写一下」的口子。回归测试 `TestMixedReadsWritesAndAuditStayClean`（6 goroutine × 30 轮，插入 + 查询 + 审计并发）不允许出现一次 `ErrBusy`。顺带把客户端中途断开（`context.Canceled`）从 500 改成 **499**，访问日志按 debug 记——翻页时被打断的 `/api/recordings` 不该算进错误数。

### 检测与排除区（M16）

**运动检测为什么几乎不触发**。旧指标是「8×8 格均值 vs 整帧均值」的 64 位哈希，`score = 翻转位/64`——它衡量的是「有多少格跨过了全帧平均亮度」，而不是「画面变了多少」。人从院子里走过只会翻转 2–3 格，实测 `last_score` 0.0156–0.047，而默认阈值是 0.25（要翻转 16 格），所以运动事件几乎永远不产生：当天 343 条事件里 `motion` 是 **0** 条。现在 `Cells()` 求 8×8 格均值，`Update()` 直接算「未屏蔽格里亮度变化 ≥ `MinDelta`（默认 10 级）的比例」，分母是 `64 − 屏蔽格数`（排除区既不计变化也不占分母），阈值默认 **0.03**（一格约 0.016，也就是两格同时变化就触发），`confirm_frames=2` 仍然要求连续两帧。设置页的预设改为 低 0.08 / 中 0.03 / 高 0.02。

**排除区改成在真实画面上涂**。原来是一块 8×8 的空格子，用户不知道哪一格对应画面哪里。现在 `.zone-stage` 里放一张 `<img>`（`GET /api/preview?lens=…`，带 Bearer 取当前帧）+ 一层 `<canvas>`：canvas 画网格线和已排除格子的半透明红色覆盖，点一下涂一格、按住拖能连续涂/擦（按起始格的状态决定是涂还是擦），镜头切换自动重抓帧，取不到画面时明确说「这个镜头现在没有解码（相机停用，或运动检测与 AI 都关了）」。保存仍是 `PUT /api/lenses/{id}/zones`，矩形合并逻辑没变。

**没事件时也要说得清**。事件页顶部会检查所有「启用但检测关闭」的镜头，有就挂一条 `banner warn`：「N 路镜头的检测已关闭……去相机页把「检测」打开」。这次排查里最耗时的部分就是「今天的检测好像没跑」——真实原因一半是算法阈值，一半是最忙的那路镜头检测被关掉了，而界面上没有任何地方说这件事。

**验收**。`scripts/_ui_zones.js`（CDP）：真实帧加载（960×960）、网格绘制、点击涂一格、拖动跨格、保存后 API 读回矩形、换镜头重载各自的掩码、清空复原、无页面异常；`scripts/_ui_events_hint.js`：关掉一路检测后横幅出现且链接指向相机页，打开后消失；`scripts/_motion_fix.py` 把阈值与镜头开关调到正确值后 60 秒内出现两条 `motion` 事件（0.047 / 0.031，与 `_motion_measure.py` 实测的 2–3 格吻合）。回归：`_ui_m8`（problems 0）、`_ui_m13`、`_ui_m15`、`_ui_face`、`_audit_all.py` 全绿。

### 检测召回（M17）

**检测器其实只看到了画面左上角。** 这条最隐蔽：`ai.Detector.Detect` 只检查「缓冲区不小于 `n×n×3`」，而模型输入固定 640×640——**帧一旦比模型大，多出来的部分被直接忽略**，送进模型的永远是左上角那块。原本解码输出就是 640×640，刚好对上；人脸识别上线后 `decodeOptions()` 为了看清远处的人脸把解码尺寸提到 **960×960**，于是每帧只有左上角 640×640 进了 YOLO，而室内画面的左上角还压着 135 px 的黑边。表现就是「检测有时灵有时不灵」：白天光线好、人站得近还能捡到几帧，其余时间一片空白。室内镜头当天只有 10 条 person（06:28–08:05），之后 12 小时为零。

修法分两层。`ai.Detector.Detect` 现在要求缓冲区**恰好**是 `n×n×3`，尺寸不符直接报错，不再静默裁掉；`runtime.detectFrame()` 负责把任意尺寸的帧喂对：先用 `contentRect` 去掉 letterbox 黑边，按 `min(640/cw, 640/ch)` 等比缩放，居中贴在灰底（114）640×640 上——和 YOLO 训练时的 letterbox 一致——再推理。检测框随后按同一变换反算回**整帧归一化坐标**，所以事件缩略图、人脸的人框裁剪、排除区都还按原来的约定工作。回归测试：`internal/ai/frame_test.go`（错尺寸必须报错）、`internal/runtime/ai_frame_test.go`（960 帧去黑边后不成方块的缩放比、框反算回原图位置、落在 padding 里的框被夹到边界）。

**事件合并把不同类型的检测吞了。** `recordAIEvent` 原本只要 20 秒内还有检测，就把新结果并进「当前打开的那条事件」，**不看对象类型**：猫从客厅走过时如果正开着一条 person 事件，猫就直接消失了（`pet` 全天只有 1–2 条）。而且合并没有上限，一个人在客厅里走动半小时，就只留一条横跨半小时的事件。现在合并要求「同类型 + 20 秒内 + 打开的事件未超过 2 分钟」，不同对象各开一条，连续在场每 2 分钟切一条（`shouldMergeAI()`，测试 `internal/runtime/ai_merge_test.go`）。

**修完的效果**。同一条院内画面：修前 `/api/ai/test` 返回 `count 0`，修后 `person 0.573`；室内修前 `count 0`，修后 `person 0.579`，缩略图上的红框精确套在沙发上的人身上；院子 #2 同时报出 `car 0.785`。`pet` 要等真有猫狗进入画面才有样本，阈值仍是全局 `ai.min_score=0.45`；如果发现小猫小狗漏检，把它降到 0.35 再观察误报即可。


### 误报治理（M18）

**「模型不准」其实是同一个东西被反复报。** 事件页上 yard 镜头 1 的 person 事件分数 0.45–0.84，位置集中在 `0.69,0.33` 和 `0.87,0.35` 两个框里；镜头另一路的 person 全部落在 `0.11,0.42`。把缩略图拉出来看，红框套着的是**挂在院墙边的红灯笼**。YOLO 对小目标、夜间、逆光的灯笼给出 0.45–0.65 是常态，靠抬阈值压它，真人也会一起被抬掉。

所以加了「固定目标」判定（`internal/runtime/static.go`）：同一个镜头、同一个类型、同一个位置，**累计 4 次且跨度超过 20 分钟**，就把它记成场景的一部分，之后不再产生事件。位置的相似判定不能太严——同一只灯笼两个晚上的框会抖到 IoU 0.72，所以规则是「IoU ≥ 0.55 **或** 中心距 ≤ 0.05 且宽高比合理」；上限 48 个位置，满了淘汰最久没出现的。重启后会用最近 24 小时的事件重建这些位置（日志 `static: seeded spots`），不需要等它重新学一遍。

**排除区之前只对运动检测生效。** 用户在设置页把院子边缘涂黑，运动事件确实变少了，但 AI 照样在那些格子里报人——因为 `motionLoop` 只在运动判定里用了掩码，喂给 AI 的帧是整帧。现在运动检测会把「本帧变化的格子」按位图交给 AI（`Detector.Changed()`，已经扣掉掩码），AI 的每个框只要**覆盖的格子全都没变化**就丢弃（`gateMoved()`）；如果这一帧压根没有变化格子（运动检测被关掉），门控整体关闭，避免 AI 一起变哑。

**按类型给阈值。** person 0.45 / vehicle 0.50 / pet 0.35，存 `ai.class_min_score`，设置页 AI 分区可以改。猫狗在画面里常常只有几十像素，和人的置信度分布不一样，共用一个阈值必然两头不讨好。

**效果**。部署后重启的 6 分钟里该位置**零新事件**（此前每 1–2 分钟一条），`/api/ai/status` 里那一路 `dropped_static: 727`，而 `/api/ai/test` 对同一帧仍能检出 `person 0.656`——压掉的是重复上报，不是检测能力。真实目标照样出事件：21:24 门口站着的人（`person 0.556`）、21:25 路过的车（`vehicle 0.68`），缩略图逐个看过框都是对的。

**还差的**：把小狗判成人。YOLO11n 在夜间远景下对四足动物的形状分辨力有限，这类误报要么有真实样本后把 person 阈值提到 0.5 观察，要么换成更大的模型（代价是 CPU 推理时间翻几倍）。当前的按类型阈值 + 运动门控已经能把「静止场景反复误报」这类噪声清掉，剩下的是单帧分类本身的问题。

### 云台（M9）

小米把云台拆成了两套通道：**方向步进（左右上下）走 P2P 的 0x112 电机命令**，而 `libmiot_camera_lite.so` 只导出取流相关的 14 个符号，没有发送命令的入口；**预置位、校准、追踪开关走云端 MIoT spec RPC**（`POST https://api.io.mi.com/app/home/rpc/<did>`，RC4 + SHA1 签名、ssecurity 由 passToken 换取）。

所以 kanjia 支持的是后者：

- `GET /api/ptz/{lens}` → `{supported,preset,calibrate,tracking,active_preset}`，按设备真实能力探测（`siid=9 piid=2` 预置位、`siid=2 piid=8` 移动追踪），不支持时返回 `supported:false` 并给原因；
- `POST /api/ptz/{lens}` → `{"op":"preset","value":N}`（0–64，N=0 为原位）、`{"op":"calibrate"}`（`siid=2 aiid=1`，云台回中校准）、`{"op":"tracking","on":true}`；
- 实时页每个支持云台的镜头右下角有「云台」按钮，面板里列 0–4 号预置位、追踪开关、校准按钮，执行结果就地显示。

实测（2026-12-01，两台机都在线）：`chuangmi.camera.039a01` 与 `isa.camera.hlmax` 三个镜头 `supported=true`，`preset 1` 下发后 `active_preset` 立即从 10 变 1，改回 10 生效。

**注意**：预置位要在米家 App 里先摆好位置并保存；方向键式连续转动没有实现（需要自己写一条 CS2 会话，而同一台设备只接受一条会话，会打断录像）。

### 播放与带宽（M8 起的默认行为）

- **直播默认 720p H.264 转码**（`?codec=h264&height=720`，1.2 Mbps）。原画 HEVC 直通仍在，实时页右上角「画质」可切；HEVC 只有带硬解的机器 + 宽裕链路才建议用。
- **回放默认 720p H.264 边转边播**（`/media/{id}?codec=h264&h=720&from=<秒>`，1 Mbps，fragmented MP4）。录像本体仍是 HEVC 且不转码落盘，只有浏览器要看时才编码，**每个观众约 1 核**；播放条上的「画质」可切 480p / 720p / 1080p / 原画，选择存 `localStorage.kanjia_play_height`。
- 事件墙会把同镜头、同类型、间隔 ≤2 分钟的连续事件合并成一张卡（右上角 `×N`），避免门口反复走动刷屏。
- 静态资源：`assets/` 只在正式版本号下 immutable；开发构建一律 `no-cache`，且 JS 的相对 import 会被加上 `?v=<tag>`，升级后不会残留旧模块。

尚未做（有意留白）：

- 云台方向键（连续转动）：需自建 CS2 会话，同设备单会话会打断录像，未做；预置位/校准/追踪已可用。
- 对讲（音频上行）：库同样没有发送入口，且 MIoT spec 未暴露扬声器动作。
- RTSP 仅支持 **RTP over TCP（interleaved）**、单视频轨、H.264/HEVC；UDP 传输与音频回传未实现（ffmpeg / Frigate / HA generic camera 都用 TCP，够用）。
- 录像按对象类型分级保留（当前按天 + 水位）。

### 运维细节

- **回放列表可多选删除**：勾选任意段（表头可全选当天），底部条显示「已选 N 段 · 大小 · 时长」，批量走 `POST /api/recordings/delete`（每批 100 条），单段删除仍保留。
- **概览的提示条只在真有问题时出现**：磁盘低于 `min_free_gb`、已用超过水位、有镜头掉线、凭据 48 小时内到期且没有 refresh token。每条都链到对应设置页。
- **相机页每镜头显示占用**：`GET /api/recordings/stats?lens=` 给出「占用 / 段数 / 最旧一段」，用来判断是哪台机器在吃盘。
- **SQLite 每小时维护**：`PRAGMA optimize` + `wal_checkpoint(TRUNCATE)`，否则保留策略天天删行，`-wal` 只会一直长。
- **写入遇到 `SQLITE_BUSY` 会重试**：`busy_timeout` 对 `SQLITE_BUSY_RECOVERY` 不生效，登录写 token 曾因此直接 500（日志 `store: insert token: database is locked (517)`）。`Store.busyRetry` 按 50/150/400/900ms 退避重试，`InsertToken` 与 `Audit` 已接入。
- **窄屏（≤900px）**：回放侧栏变成一行镜头胶囊 + 日期条，播放控制条自动换行；顶部导航横向滚动。
- 云台能力探测结果缓存 5 分钟（`ptzCapsTTL`），下发预置位后同步更新缓存，避免每次打开实时页都打三次云端 RPC。

### 设置与检测（M10）

概览页**不再起任何视频流**：每格 4K 转码比整页别的活加起来都贵，而看着它的人并不多。换成「镜头状态」表（在线/已解码帧/丢帧/近 24h 事件）+ 存储卡（容量、已用、保留天数、每镜头占用）+ 告警条。

设置页分九区，都走**部分更新**（只提交改过的字段）：

| 分区 | 能改什么 |
|---|---|
| 录像与存储 | 录像目录、转码缓存目录、缓存上限、段长、保留天数、事件保留、水位、最小剩余空间；磁盘面板显示总量/已用/剩余/每天增长/预计可录天数/每镜头占用 |
| 运动检测 | 启用开关、灵敏度三档预设（0.06 敏感 / 0.12 常用 / 0.30 只抓明显变化）、采样间隔、冷却、确认帧数、8×8 排除区 |
| AI 检测 | 启用开关、置信度、采样帧率、同类事件合并窗口、关注类别多选、**自检**（立刻抓一帧跑一次推理） |
| 播放与码流 | 直播默认画质/编码、回放默认画质、HLS 段长/列表长度/空闲回收 |
| RTSP 取流 | 监听地址、用户名、口令 |
| 通知与 MQTT | Webhook URL/签名、MQTT broker/前缀/账号、SMTP、测试按钮 |
| 小米账号 | 扫码登录、passToken 直填、凭据状态 |
| 账号与安全 | 改密码 |
| 关于 | 版本、构建、数据目录、统计 |

几个实现上的取舍：

- **目录校验是真写一个临时文件**（`POST /api/storage/check`）。fnOS 的 fuse 目录用 `stat` 看是 `d---------`，权限位完全不可信，只有真写才能回答「能不能录」。
- **每镜头可以覆盖全局**（`GET|PUT /api/lenses/{id}/settings`）：排除区、阈值、冷却、是否检测。空字段表示「继承全局」，响应里的 `effective.source` 会告诉你当前值来自哪一层。关掉某镜头的运动检测会连解码管道一起省掉（少一个 ffmpeg）。
- **AI 自检**（`POST /api/ai/test`）返回耗时、检测框和带框 JPEG，用来证明「模型真的在跑」而不是只看一个开关。单次推理约 30–70 ms，不影响连续管道。
- **参数越界返回 400 而不是悄悄 clamp**：`Config.Validate()` 逐字段给中文原因（`{"code":"invalid_setting","fields":[{"field":"water_percent","message":"必须在 50 到 95 之间"}]}`）。旧版把越界值 clamp 成下限，一次误提交就能把 `motion.enabled` 写成 false、阈值压到 0.02，表面看配置还在，实际检测已经停了三天。
- **审计带 diff**：`settings.update` 的 detail 记 `{"changed":{"water_percent":[85,80]}}`，口令类字段（`rtsp_password`/`mqtt_password`/`webhook_secret`/`smtp_pass`）只记 `***`，事后能查出是谁把哪一项改坏了。

## 构建（开发机 Windows，产物给 NAS）

需要 Docker。所有 Go 命令跑在 `golang:1.26-bookworm` 里，宿主不需要装 Go：

```powershell
.\scripts\go.ps1 build ./...            # 编译
.\scripts\go.ps1 vet ./...              # 静态检查
.\scripts\go.ps1 test ./...             # 单元测试
.\scripts\build.ps1                     # 产出 dist/kanjiad-linux-amd64
```

## 部署

```powershell
py -3 .\scripts\deploy.py --password <ssh密码> --service   # 上传 + 安装 systemd 单元 + 重启
py -3 .\scripts\smoke.py --password <当前口令> --new-password <新口令>
```

NAS 上：

```bash
systemctl status kanjia
journalctl -u kanjia -f
```

首次启动在数据目录生成 `initial-admin.txt`（0600），日志也打印一次初始口令；改密后删掉该文件。

裸机安装（非开发机）用 `deploy/install.sh`，细节见 `docs/install.md`。

## 资源占用（NAS 实测，i5-12400 / 12 线程）

3 个镜头（2 台机，含 CW500 双摄同会话）、每镜头 300s 段 + 运动检测 + YOLO 2fps：

| 项目 | 实测 |
|---|---|
| `kanjiad` 常驻 | ~1.0 核、RSS 220 MB |
| 每镜头 ffmpeg 解码子进程 | 16–21% 单核、RSS 250 MB |
| 合计 | ≈1.5 核 / 约 0.9 GB（Frigate + go2rtc 同负载约 3.2 核） |
| 写盘 | 约 650 kbps/镜头 ≈ 7 GB/天/镜头（10 天保留 ≈ 210 GB） |

ORT 会话固定 `intra_op.thread_num=2 / inter_op=1 / allow_spinning=0`；不限制时 ONNX Runtime 的空转线程会吃掉 5 个核。

## 小米摄像头库（BYOB）

`libmiot_camera_lite.so` 版权属小米，适用 *Xiaomi Miloco License Agreement*，**本项目不随包分发**：

```bash
./scripts/fetch_miloco_lib.sh /vol5/1000/kanjia/lib   # 或手动放置
```

放置后启动日志打印 `MIoT library loaded version=v0.1.7`。缺失时进程仍可启动，但不会建立任何摄像头会话（不做静默降级）。

## 小米账号凭据（三种入口，任选其一）

摄像头取流用的是小米账号级 OAuth token（不是设备 miIO token），有效期 72 小时，靠 refresh_token 续期。`GET /api/system/xiaomi` 可随时查看状态。

| 入口 | 说明 |
| --- | --- |
| 系统页「扫码登录小米账号」 | 米家 App 扫码，token 直接写入本机；已配置且未过期时点它只会提示「仍然有效」，不会白白轮换链条 |
| 粘贴 passToken + userId | 服务端用账号 Cookie 铸一条全新链（`POST /api/system/xiaomi {"pass_token","user_id"}`），无需扫码 |
| 粘贴 refresh_token | `POST /api/system/xiaomi {"refresh_token"}`，立即兑换并落库 |

实现要点（踩过的坑，改代码前先看）：

- `state` 必须等于 `sha1("d=" + device_id)`，`scope` 必须是 `"1 3 6000"`，`device_id` 必须是账号已授权过的那个（默认沿用 `mico.` 前缀的 consent 设备），否则 authorize 会被弹到前端确认页、永远拿不到 code。
- refresh_token 是**单链轮换**：每次刷新都会作废旧值，所以刷新响应必须立刻落库；进程内不做 `miot_camera_init` 重新握手（会崩），改用 `Restart=always` + 400ms 后自退重启。
- 刷新失败且错误码是 `96009`（链条已死）时，若存过 passToken 会自动重铸，无需人工介入。
- 服务单元必须是 `Restart=always`（`deploy/kanjia.service` 已如此），否则自退重启会停摆。


## 配置

`/vol5/1000/kanjia/config.yaml`（也可用环境变量覆盖，如 `KANJIA_DATA_DIR`、`SEGMENT_SEC`、`RETAIN_DAYS`）：

```yaml
data_dir: /vol5/1000/kanjia
http: { addr: ":8600" }
storage:
  segment_sec: 300        # 段长；改这个需重启进程
  retain_days: 10
  event_retain_days: 30
  water_percent: 85       # 卷用量超过就删最旧段
  min_free_gb: 20
motion: { enabled: true, threshold: 0.12, interval_ms: 500, cooldown_sec: 10, confirm_frames: 2 }
ai: { enabled: true, min_score: 0.45, fps: 2 }
mqtt: { enabled: false, broker: "tcp://127.0.0.1:1883", prefix: kanjia }
notify: { webhook_url: "" }
```

UI 的「系统 → 设置」可改其中大部分项（保存即生效，`segment_sec` 需重启）。

## 端点

认证：`POST /api/auth/login|logout|password`、`GET /api/auth/status`、`GET /api/health`、`GET /api/version`。

相机与镜头：`GET|POST /api/cameras`、`PATCH|DELETE /api/cameras/{id}`、`POST /api/cameras/reload`、`PATCH /api/lenses/{id}`、`POST /api/system/xiaomi`（推送 MIoT access token）。

录像：`GET /api/recordings`、`GET /api/recordings/stats`、`DELETE /api/recordings/{id}`、`GET /api/timeline`、`GET /media/{id}`（Range + `?t=<token>`）。

事件：`GET /api/events`、`GET /api/events/stats`、`GET /api/events/{id}`、`POST /api/events/{id}/handled`、`DELETE /api/events/{id}`、`GET /api/events/{id}/thumb`、`GET /api/events/{id}/clip`。

直播：`GET /api/live/{lens}`（fMP4）、`GET /hls/{lens}/index.m3u8|init.mp4|segN.m4s`。

诊断与设置：`GET /api/system/info`、`GET /api/ai/status`、`POST /api/ai/test`、`GET /api/preview?lens=<id>`、`GET|PUT /api/settings`、`GET /api/storage`、`POST /api/storage/check`、`POST /api/notify/test`、`GET|POST /api/ptz/{lens}`、`GET|PUT /api/lenses/{id}/zones`、`GET|PUT /api/lenses/{id}/settings`、`GET /api/stats/series`、`POST /api/recordings/delete`、`GET /api/cache`、`POST /api/cache/purge`、`GET /api/export/plan`、`GET /api/export`。

共享与接入（M12）：

- 看板：`GET|POST /api/boards`、`PATCH|DELETE /api/boards/{id}`、`POST /api/boards/{id}/rotate`；
- 分享页（免登录，令牌在路径里）：`GET /share/<token>`、`GET /api/share/<token>`、`…/events`、`…/live/<lens>`、`…/hls/<lens>/<file>`、`…/preview?lens=`、`…/thumb/<id>`；
- API 密钥：`GET|POST /api/apikeys`、`DELETE /api/apikeys/{id}`（用 `X-API-Key` 或 `Authorization: Bearer kj_…`）；
- 运维：`GET /api/backup`、`POST /api/backup/restore`（multipart `file`）、`GET /api/diagnostics`。

检测与人脸（M13）：

- 检测索引：`GET /api/detections?lens&from&to&types&bucket&limit&offset`（`bucket` 支持 `1m/5m/15m/30m/1h/6h` 或毫秒）；`GET /api/events` 同样支持 `types` 与 `min_score`；
- 人物库：`GET|POST /api/persons`、`PATCH|DELETE /api/persons/{id}`、`GET|POST /api/persons/{id}/faces`（multipart `file` 或 JSON `{event_id}`）、`DELETE /api/persons/{id}/faces/{fid}`、`GET /api/persons/{id}/faces/{fid}/thumb`；
- 自检：`GET /api/faces/status`（模型/库/就绪原因）、`POST /api/faces/test`（multipart `file`，返回框、分数与匹配结果）。
- 候选脸（录脸选择器）：`GET /api/faces/candidates?limit&scope=all|unknown`、`GET /api/faces/candidates/{id}/thumb`、`DELETE /api/faces/candidates/{id}`、`POST /api/faces/candidates/scan {event_id}`（`0` = 从最近事件往回扫，凑够 8 张可用人脸就停）；`POST /api/persons/{id}/faces` 也接受 `{candidate_id}` 直接从候选录入。
- 计划：`GET /api/schedules`（附 `active` 数组）、`GET /api/schedules/now`、`POST /api/schedules`、`PATCH|DELETE /api/schedules/{id}`；`PATCH` 是部分更新，只认 `name/enabled/days/start_min/end_min/lens_id/motion/ai/notify`（未知字段会被 `DisallowUnknownFields` 拒掉，返回 400 而不是空 200）。
- 维护（M15）：`GET /api/maintenance/reconcile` 返回上次对账摘要（重启后仍在），`POST /api/maintenance/reconcile {dry_run}` 立即对账；`dry_run` 缺省为 `true`，响应 `{ok,result,last}`，`result` 里 `indexed/deleted_rows/deleted_clips/cleared_clips/skipped/took_ms` 分别对应补录段、删失效段、删孤儿切片、清失效切片引用、跳过（90 秒内仍在写）与耗时。
- 切片补齐：`POST /api/maintenance/clips {dry_run,limit}`，`dry_run` 缺省 `true`、`limit` 默认 100（上限 500）；返回 `{ok,result}`，`result` 是 `{candidates,made,skipped,failed,bytes,dry_run,took_ms,errors}`——`skipped` 表示找不到覆盖该事件的录像段（段已被保留策略删除），`errors` 最多 5 条原文。与对账互斥，撞上时返回 409 `{code:"storage_busy"}`。
- 存储巡检：`GET /api/maintenance/patrol?days=7`（1–30，默认 7），返回 `{ok,result}`，`result` 含 `segments/bytes/covered_ms/coverage_pct/orphan_files/missing_files/zero_byte_files/disk_bytes/took_ms` 与按镜头展开的 `lenses[]`（每项的 `gaps[]` 最多 20 处、按缺口时长降序，字段 `from_ms/to_ms/minutes`）。只读，不删文件。

`PUT /api/settings` 是**部分更新**：只改请求里出现的字段（`{"webhook_url": ""}` 不会顺带把 `retain_days` 归零）。保存后守护进程会重启一次（约 3–5 秒）：相机会话由 MIoT 库持有，在同进程里关掉再打开会让库的 CS2 线程踩到已释放内存（实测 SIGSEGV），所以宁可重启。`POST /api/notify/test {"target":"webhook"|"mqtt"|"mail"}` 会发一条合成事件，用来验证通道是否真的通。`POST /api/cache/purge` 不传 `dry_run` 时按 `true` 处理（只预演）；`GET /api/export` 单次最多 600 段，响应头 `X-Kanjia-Segments` 给出实际段数。

`?t=<token>` 适用于 `/media/`、`/api/live/`、`/hls/`、`/api/events/`、`/api/preview`、`/api/export`，方便 `<video>`/播放器/下载链接直接用（这些请求带不了 Authorization 头）。

## 目录布局

```
/vol5/1000/kanjia/
  config.yaml
  bin/kanjiad
  lib/libmiot_camera_lite.so
  lib/libonnxruntime.so
  models/yolo11n.onnx
  data/
    kanjia.db
    recordings/<cameraID>/<lensIdx>/<YYYYMMDD>/<HHMMSS>.mp4
    cache/hls/<lens>/         # HLS 会话临时段
    thumbs/<lens>/<YYYYMMDD>/<ms>.jpg
    clips/<lens>/<eventID>.mp4
    logs/
```

## 文档

- 安装：`docs/install.md`
- 迁移与回滚（从 micam + go2rtc + Frigate 切过来）：`docs/migration.md`
- 设计取舍：`NOTICES.md` 与各包头部注释
