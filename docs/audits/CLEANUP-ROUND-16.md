# CLEANUP-ROUND-16 — 三个阶段的实测账

- 记录时间：2026-12-11 21:44 → 2026-12-12 00:15（Asia/Shanghai）
- 主机角色：开发机（工作区 `kanjia/`，Docker 本地守护进程）
- 生产角色：`HOST`（容器 `kanjia`，数据目录 `/vol5/1000/kanjia`，挂载点 `/vol5/1000`）
- 工具：`runs/r16/cleanup_host.py`、`cleanup_host2.py`、`cleanup_host3.py`（主机）、`runs/r16/prod_trim17.sh`、`prod_trim18.sh`（生产），全部先 dry-run 列清单再按精确路径/ID 删除；未使用 `docker system prune`、`docker volume prune`、`git clean -xfd`。

## 一、保护清单（删除前确定）

| 类别 | 内容 | 处置 |
|---|---|---|
| 生产数据库 | `/vol5/1000/kanjia/data/kanjia.db` | 不删，只读 |
| 真实录像 | `/vol5/1000/kanjia/data/recordings` | 不删，不计入清理收益 |
| 模型与人脸库 | `data/models`、`data/faces` | 不删 |
| 用户配置 | `docker/.env`、`config.yaml`、`config-20261210.yaml` | 不删，仅保留最新一份备份 |
| 当前与回滚镜像 | `kanjia:v0.36.18`（当前）、`kanjia:v0.36.17`（上一版） | 保留 |
| 部署备份 | `kanjia-20261211-234806.db`、`kanjia-20261212-000143.db` | 保留两份 |
| 其它项目 | 本机 `fundana`、`mediadiscover`、`md-*` 容器与卷 | 未触碰 |

## 二、主机三个阶段

| 阶段 | 时间 | `runs/` | C: 可用 |
|---|---|---|---|
| BEFORE（本轮开工） | 21:44 | 934,031,166 B | 438.9 GB |
| PRE_CLEANUP（本轮峰值） | 23:36 | 2,739,015,205 B | 420 GB |
| AFTER_CLEANUP（阶段一） | 23:44 | 953,746,739 B | 420 GB |
| AFTER_CLEANUP（阶段二） | 23:58 | 839,735,314 B | 429.9 GB |
| AFTER_CLEANUP（阶段三） | 00:12 | **823,934,236 B** | 428.3 GB |

阶段明细（真实删除字节）：

| 类别 | 删除 | 字节 |
|---|---|---|
| 镜像 tarball 与发布二进制暂存 | `runs/r16/assets`（`v0.36.18.tar.gz` 等） | 235,055,418 |
| 被取代的交付包 | `KANJIA-UI-ROUND-16-v0.36.16.zip` + `assets/zip-stage` | 55,915,000 |
| 本轮散落的截图目录 | `r16/ui-production-before`、`ui-production-after`、`ui-verify-live` | 16,087,137 |
| 前几轮散落截图 | r13 `ui-before-after/ui-contact/ui-states`、r14 `ui-after/ui-after2/ui-before/ui-before-after/ui-contact/lab-picks`、r15 `assets` | 331,521,956 |
| 实验室数据与容器 | `runs/lab/data`、容器 `kj-nvr/kj-rtsp/kj-pub1/kj-pub2`、网络 `kj-lab`、`kj-e2e` | 626,768,418 |
| 数据库副本 | `runs/r15/kanjia-r15.db`、`runs/r16/kanjia-r16.db`（已提取证据） | 24,043,520 |
| 临时目录 | `%TEMP%\kj*` | 41,508,903 |
| 开发镜像 | `kanjia:r16 r16b r16c r16d r16e`、`v0.36.14`、`v0.36.15`、`v0.36.16` | 约 4.0 GB（镜像层，不在 `runs/` 内） |

- `runs/` 相对本轮峰值减少 1,915,080,969 B；相对本轮开工减少 **110,096,930 B**（因为本轮新增了三份报告、一个交付包与证据 CSV）。
- 保留：`runs/r16/KANJIA-UI-ROUND-16-v0.36.18.zip`（26,575,989 B，交付主件）、`runs/r16/*.json`/`*.csv`/`*.txt` 证据、`runs/r15/coverage.txt` 等历史证据、每轮一份交付包。
- 本地镜像只剩 `kanjia:v0.36.18` 与 `kanjia:v0.36.17`（810 MB / 217 MB 共享层），无 `kj-*` 容器。
- **C: 可用空间从 438.9 GB 降到 428.3 GB，整盘没有变好**：期间构建了 4 个镜像、跑了 3 次浏览器截图与 3 次部署打包，Docker 层与其他项目的增长都落在这块盘上。本轮只能声明"`runs/` 与镜像数量受控"，不能声明整盘收益。

## 三、生产三个阶段

| 阶段 | 时间 | 镜像 | 部署备份 | `/tmp` tarball | `/vol5/1000` |
|---|---|---|---|---|---|
| BEFORE | 21:47 | v0.36.15、v0.36.14 | 174918、204043 | 0 | 211 G 用 / 718 G 空 |
| PRE_CLEANUP | 00:03 | v0.36.18、v0.36.17、v0.36.16 | 174918、204043、232925、234806、000143 | v03616/17/18 ≈ 642 MB | 211 G 用 / 718 G 空 |
| AFTER_CLEANUP | 00:11 | **v0.36.18、v0.36.17** | **234806、000143** | 0 | **209 G 用 / 720 G 空** |

删除明细：

| 对象 | 字节/说明 |
|---|---|
| `kanjia:v0.36.16` | 移除（当前 v0.36.18、回滚 v0.36.17 保留） |
| `kanjia:v0.36.15`、`v0.36.14`、`v0.36.13` | 前几阶段已移除 |
| `/tmp/v03616.tar.gz`、`v03617.tar.gz`、`v03618.tar.gz` | 642,372,426 B |
| `kanjia-20261211-232925.db` | 12,038,144 B（新备份已验证后才删） |
| `kanjia-20261211-174918.db`、`-204043.db` | 前阶段移除，保留最新两份 |
| 旧 `config*.yaml.bak` | 只留最新一份 `config-20261210.yaml` |

- 文件系统层面：已用从 211 G 降到 209 G（**释放约 2 GB**）。同期三路镜头仍在写入真实录像，录像增长被这 2 GB 抵消了一部分，因此"清理释放量 ≥ 2 GB"是保守说法。
- **录像库没有参与清理**，也不应参与：它是产品数据，按保留策略滚动覆盖，不在本轮删除范围。

## 四、清理后的业务复验（不是清理前数据）

| 检查 | 结果 |
|---|---|
| 版本 | `kanjia v0.36.18 (6b7d33f) linux/amd64 go1.26.12` |
| 容器 | `kanjia:v0.36.18`，`Up 8 minutes (healthy)`，restarts 0 |
| 健康接口 | `health=200` |
| 录像推进 | 三路 `record=1` 镜头各 0.9 分钟前写入新分段，10 分钟内 9 个新 `.mp4` |
| 进程归属 | `ffmpeg=3 x264=0`（无泄漏的共享转码） |
| 数据库 | 可读，`VACUUM INTO` 备份 `kanjia-20261212-000143.db` 12,038,144 B 完整 |
| 回滚资产 | `kanjia:v0.36.17` 在本机与生产都在位 |
| 日志 | 部署后窗口 `ERROR=0`、`WARN=3`（启动期 HEVC concealment） |

## 五、结论与残余

1. 主机 `runs/` 从峰值 2.74 GB 降到 **823,934,236 B（785 MiB）**，满足"≤1 GiB 非再生内容"的目标，且交付包与证据齐全。
2. 生产只留当前 + 上一版镜像、两份已验证备份、零上传缓存。
3. 整盘层面没有收益可声明（主机 C: 反而少 10.6 GB），原因已列明；下轮若需要整盘结论，应分别测 Docker Root Dir 与录像分区，并单独记录其它项目的增长。
4. 未清理：`runs/r12`…`runs/r15` 的历史证据与每轮交付包（体积小、可追溯）；本地浏览器 profile 缓存（属于 Chrome，不在项目内）；其它项目的容器与卷（不在授权范围）。
