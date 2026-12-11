# 生产运行手册

适用对象：用 Docker 部署 Kanjia 的主机（`network_mode: host`，数据在宿主机绝对路径上）。
本文不写主机地址、账号与口令；这些只在受控的凭据文件或环境变量里。


> 2026-12-11 实测：`docker inspect kanjia` 的 `com.docker.compose.project.working_dir` 是 `/vol5/1000/kanjia/docker`——`.env` 与 `docker-compose.yml` 在 `docker/` 子目录里，不在 `/vol5/1000/kanjia/` 根下。升级脚本要在该目录里执行 `sed`/`cp`，否则会 `cp: cannot stat '.env'`。

## 一、部署形态

```
/etc → 不涉及
/vol5/1000/kanjia/            # 数据与备份
    docker/                   # compose 项目目录（.env 与 docker-compose.yml 在这里）
├── config.yaml                 # data_dir、录像目录、摄像头无关的全局配置
├── data/
│   ├── kanjia.db (+ -wal/-shm) # SQLite，WAL 模式
│   ├── recordings/<camera>/<lens>/<YYYYMMDD>/<HHMMSS>.mp4
│   └── clips/ thumbs/ faces/   # 事件片段、缩略图、人脸图
├── models/ lib/                # ONNX 模型与米家 SDK（不入库）
├── backups/                    # VACUUM INTO 备份与配置副本
├── images/                     # 发布镜像 tar.gz
└── docker/
    ├── docker-compose.yml      # build: ..，image: kanjia:${KANJIA_TAG:-latest}
    └── .env                    # KANJIA_TAG=vX.Y.Z（升级/回滚就改这里）
```

摄像头配置在**数据库里**，不在 `config.yaml`。`config.yaml` 只有全局段（`rtsp`、`storage`、`motion`、`ai`、`face`、`hls`、`mqtt`…）。

## 二、升级前

1. 记录基线（只读）：
   ```bash
   docker ps --format '{{.Names}} {{.Image}} {{.Status}}'
   docker inspect kanjia --format '{{.Image}} net={{.HostConfig.NetworkMode}} restarts={{.RestartCount}} started={{.State.StartedAt}}'
   curl -s http://127.0.0.1:8600/api/health
   df -h <recordings 所在卷>
   ```
2. 一条命令跑完前置检查（读 `KANJIA_HOST` / `KANJIA_USER` / `KANJIA_SSH_PASS`，逐项打印 PASS/FAIL，失败退出码 1，可 `--backup` 顺带做 `VACUUM INTO`）：
   ```bash
   python3 scripts/deploy_guard.py pre --baseline /tmp/kanjia-deploy-baseline.json --backup
   ```
   它检查：配置里的 `data_dir`、数据库存在与 `quick_check`、业务表、摄像头/分段数量、`storage_identity` 与当前挂载是否一致、磁盘余量、上一可用镜像 ID、**以及有没有游离的 kanjia 实例**（镜像名含 `kanjia` 或命令行含 `kanjiad` 的在跑容器，除 compose 管理的那个之外一律 FAIL）。名字不能作为归属依据：2026-12-07 那台跑了三天的实例叫 `distracted_nobel`。任何一项 FAIL 就不要继续升级。
3. 一致性备份（**不要**直接 `cp` 正在写的库）：
   ```bash
   python3 -c 'import sqlite3;c=sqlite3.connect("<data_dir>/data/kanjia.db");c.execute("VACUUM INTO ?",("<data_dir>/backups/kanjia-<date>.db",));c.close()'
   sha256sum <data_dir>/backups/kanjia-<date>.db
   cp -a <data_dir>/config.yaml <data_dir>/backups/config-<date>.yaml
   ```
4. 校验备份并记录业务基线计数（`PRAGMA integrity_check`、`cameras/lenses/events/segments/persons/faces/face_labels`）。升级后要逐项对比，**数量减少必须能解释**（例如保留策略刚好跑过一轮）。
5. 确认发布镜像已在主机上：`docker images | grep kanjia`；没有就传 tar.gz 后 `docker load -i`。
6. 确认回滚镜像还在：旧 tag（通常是 `kanjia:latest`）不得删除。

### 二.补充：v0.36.8 起需要知道的三件事

- **共享转码默认关闭。** 生产 `config.yaml` 的 `stream.shared_transcode` 为 false（或未写）；不要在部署后顺手打开，开启前先要有同镜头 1/2/3 观看者的冷/热配对数据。
- **录像停录告警是窗口不是秒表。** 45 秒门限 + 60 秒评估周期 = 45–105 秒；摄像头侧实测 80.2 秒才起 `camera_offline`。看到"刚停 1 分钟没报警"不是故障。
- **数 ffmpeg 用 `/proc`，不用 `docker top`。** `docker exec kanjia sh -c 'for p in /proc/[0-9]*; do c=$(tr "\0" " " < $p/cmdline 2>/dev/null); case "$c" in *ffmpeg*) echo "$p $c";; esac; done'`；`docker top` 的命令行被截断，会数错编码器个数。

## 三、升级

```bash
cd <data_dir>/docker
cp -a docker-compose.yml docker-compose.yml.bak-$(date +%Y%m%d-%H%M%S)
printf 'KANJIA_TAG=vX.Y.Z\n' > .env
docker compose up -d --no-build
```

一次计划内重启即可，不要反复重启。升级会中断录像约 10–30 秒（容器重建 + 摄像头重连），旧分段在重启时正常关闭。

## 四、升级后验收（10–15 分钟）

先用脚本过一遍自动项，再人工看一遍录像：

```bash
python3 scripts/deploy_guard.py post --expect-version vX.Y.Z --baseline /tmp/kanjia-deploy-baseline.json
```

它逐项打印：运行版本与 commit、容器状态与重启数、是否出现 `first administrator created`（空库初始化信号）、`data_dir`、模型加载、`quick_check`、业务计数与升级前对比、最新分段距今多少分钟、近 10 分钟 ERROR 行数。**任一 FAIL 视为验收未通过**，按第五节回滚。

只检查 `running` 与 `/api/health` 不算验收。

| 项 | 怎么查 | 合格标准 |
|---|---|---|
| 版本 | `docker run --rm --entrypoint /opt/kanjia/kanjiad <image> -version`；启动日志 `msg=starting version=...` | 与发布说明一致 |
| 数据库 | 启动日志；`docker exec` 里跑不了 sqlite 就用宿主机 python3 只读打开 | 无 `first administrator created`（那代表连到了空库）；`quick_check=ok` |
| 迁移 | `select name from sqlite_master` 查新表；`pragma_table_info` 查新列 | 新表/新列存在，旧数据计数不变 |
| 存储身份 | 日志 `storage: identity recorded`（首次）或与 `storage_identity` 表一致 | 指向真正的录像卷，不是 overlay |
| 摄像头 | 日志 `camera started`、`miss: connected`、`camera status=4` | 所有已配置镜头都连上 |
| 录像 | `ls -lt <recordings>/<cam>/<lens>/<today>/`，等一个分段闭合后 `ffprobe` | 有新文件、时长≈`segment_sec`、可解码 |
| 实时预览 | 浏览器打开页面看第一帧；或 `ffmpeg -rtsp_transport tcp -i rtsp://127.0.0.1:8654/lens/<cam>/1 -frames:v 1 -f null -` | 有画面 |
| AI / 人脸 | 日志 `ai: model loaded`、`face: models loaded`、`face: recognizer identity` | 模型加载成功；指纹与库内记录一致（首次为 `legacy` 属正常） |
| 新接口 | `curl -o /dev/null -w '%{http_code}' .../api/cameras/health` | 401（存在但需鉴权），不是 404 |
| 资源 | `docker stats --no-stream`、`ps -eo comm= | grep -c ffmpeg` | CPU/内存与升级前同量级，ffmpeg 数量 = 摄像头数 × 2 + 观看转码 |

`first administrator created` 出现在已有部署上 = **立即回滚**。常见原因：镜像设置了 `KANJIA_DATA_DIR` 覆盖了 `config.yaml` 的 `data_dir`，容器对着 overlay 里的空库启动。

## 五、回滚

触发条件（任一）：起不来；迁移失败或 `integrity_check` 异常；摄像头大面积连不上；录像不出文件或不可播；存储身份指向错误卷；崩溃重启风暴；关键 AI 功能明显回归；资源持续异常；历史数据出现非预期修改。

```bash
cd <data_dir>/docker
printf 'KANJIA_TAG=<上一版本>\n' > .env       # 通常是 latest
docker compose up -d --no-build
```

- **不要**用恢复备份来代替程序回滚：迁移只加表/列/索引，旧程序能读新库；恢复备份会丢掉升级后新增的录像索引、事件与标注。
- 只有在确认数据被写坏时才考虑恢复备份，且必须先出书面方案（丢什么、留什么、怎么补）。
- 回滚后同样按上表做业务验收。

## 六、日志审计（上线后持续）

窗口优先：升级后 15 分钟 → 2 小时 → 24 小时 → 跨天。每次只看时间窗口内的尾部日志，不做全量下载。

```bash
docker logs --since 2h kanjia 2>&1 \
 | grep -Ei 'level=(warn|error)|failed|timeout|reconnect|stalled|parameter sets|decode:|storage|busy|corrupt' \
 | sed -E 's/[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.+Z-]+//; s/id=[0-9]+//g' \
 | sort | uniq -c | sort -rn | head -30
```

按模块看什么：

- **会话**：`miss: lens disconnected`、`cs2: lan probe timeout`、`no cloud relay servers returned`、`upstream stalled`、`forcing reconnect`。重点区分“网络真的断了”和“局域网探测超时但没有回落云端”。
- **录像**：`recorder write failed`、`no parameter sets in keyframe`、`segment file removal failed`、`storage: the recordings volume changed`、`segment closed with an error`。
- **AI/人脸**：`decode: ffmpeg exited`、`dropped concealment frames`、`face: no face found`、`legacy vectors await confirmation`、`recognizer content changed`、`scan` 相关。
- **系统**：SQLite busy、goroutine/FD 增长、ffmpeg 数量异常、容器重启、磁盘水位。

聚合后只对**新出现的、有增长趋势的**条目下结论；偶发一条警告不改代码、不发版。

## 七、已知漂移与工具

- 生产库存在历史遗留的“行在、文件没了”的分段（保留策略先删文件后删行，进程在中间退出会留下）。用 `cmd/kjcover` 只读分析：
  ```bash
  kjcover -db <data_dir>/data/kanjia.db -hours 24
  kjcover -db <data_dir>/data/kanjia.db -hours 24 -probe -ffprobe /usr/bin/ffprobe
  ```
  空洞归因为 `event_without_recording` / `write_error` / `before_retention` / `unexplained`；`-probe` 才代表“真能播”。
- 人脸模型换了内容之后，旧特征进入 `legacy` 或 `changed`：前者需要管理员在设置页确认（`POST /api/faces/model/adopt`），后者已被隔离、需要 `POST /api/faces/rebuild` 才会重算。
- 回扫队列：`GET /api/faces/status` 看 `queue`/`worker`；暂停/继续/取消分别是 `POST /api/faces/scan/{pause,resume,cancel}`。队列为空是正常状态，不代表 worker 没在跑（看 `worker.loop`）。

## 八、UI 截图（Round 13 起每轮固定动作）

规则来自项目所有者的明确要求：**每轮截图必须来自生产实际运行的版本**，实验室只能补充异常状态且必须标 LAB。

- 采集方式：本机真实 Chrome（Playwright `channel="chrome"`）通过 `http://<生产地址>:8600/` 正常登录，管理员账号；不在 NAS 上装浏览器，不绕过认证。凭据从 `kanjia-access.txt` 读入环境变量，**不写入脚本、报告、日志或命令行**。
- 两个阶段：部署前采一次 BEFORE，部署后采一次 AFTER，两次都记录当时的生产版本号；部署后确认页面用的是新前端（`/api/system/info` 的 `version` 与 `-version` 一致）。
- 视口：桌面 1440×900、平板 1024×768、手机 390×844，另做 320 px 宽检查；每张记录 `overflow_px`（`scrollWidth - clientWidth`），0 才算通过。
- 脱敏：只对人脸/家庭画面/口令/Token 做像素级模糊（`video, .ev-shot img, … { filter: blur(22px) }`），不改布局、不改业务状态。
- 交付：`KANJIA-UI-ROUND-XX-<version>.zip`，含 `README.md`、`screenshot-index.json`、`production/{desktop,tablet,mobile}`、`before-after/`、`interaction-states/`、`laboratory/`、`contact-sheets/`；打包前校验每条索引都能在包里找到对应 PNG、每张 PNG 能解码。截图包不入公开仓库。

## 九、镜像身份怎么证明

`docker image inspect .Id` **不能跨 Docker 守护进程比较**：同一份 `docker save` 的镜像在两台机器上 ID 不同（Round 13 实测本地 `605309cbadab…`、生产 `2ab7b1165880…`），因为镜像 ID 由本地配置对象算哈希。

要证明“生产跑的就是这个 commit”，用这三条同时对上：

```bash
docker run --rm <image> -version                  # kanjia vX.Y.Z (<commit>)
docker run --rm --entrypoint sha256sum <image> /opt/kanjia/kanjiad   # 与发布二进制 sha256 比
sha256sum <image>.tar.gz                          # 与传输前后两端的校验和一致
```

发布二进制（GitHub Release 资产）与镜像内二进制可能差几百字节（镜像构建不读 `.git`，没有 VCS 标记），这是正常的；差别应当在 200 字节以内，且 `-version` 打印的版本与 commit 必须一致。
