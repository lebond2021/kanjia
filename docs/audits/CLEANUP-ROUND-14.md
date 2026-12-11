# Round 14 双环境清理记录

- 时间：2026-12-11 18:15–18:45 CST
- 主机角色：本地（Windows 工作站，开发与实验室）/ 生产（NAS，`/vol5/1000`）
- 依据：`docs/resource-retention.md`（本轮新增），三阶段测量 BEFORE / PRE_CLEANUP / AFTER_CLEANUP
- 结论：本地 `runs/` 7.55 GB → 790 MB；kanjia 镜像 9 → 2；测试容器 4 → 0；生产 kanjia 镜像 12 → 2、旧 tar 8 → 0、自动备份 10 → 2、`/tmp` 上传包 4 → 0。**录像、数据库、模型、配置、人脸数据一件未动。**

## 一、保护清单（先列，后删）

| 类别 | 路径 / 对象 | 处理 |
|---|---|---|
| 生产数据库 | `/vol5/1000/kanjia/data/kanjia.db`（含 wal/shm） | 绝不删 |
| 生产录像 | `/vol5/1000/kanjia/data/recordings`（184 G） | 绝不删 |
| 生产切片/缩略图/缓存 | `data/clips`、`data/thumbs`、`data/cache` | 绝不删 |
| 人脸与模型 | `data/faces`、`models/` | 绝不删 |
| 配置 | `docker/.env`、`docker/docker-compose.yml`、`config.yaml` | 绝不删 |
| 回滚资产 | 镜像 `kanjia:v0.36.13`（上一版）、`kanjia:v0.36.14`（当前） | 保留 |
| 最近备份 | `backups/kanjia-20261211-174918.db`、`kanjia-20261211-145059.db` | 保留（2 份，均 `VACUUM INTO`） |
| 其他项目 | 非 `kanjia` 前缀的镜像/容器/卷/网络 | 只登记不删除 |

## 二、本地（BEFORE → AFTER）

| 类别 | BEFORE | AFTER | 释放 | 依据 |
|---|---|---|---|---|
| `runs/`（可再生成） | 7.55 GB / 3069 文件 | 790 MB / 1807 文件 | 6.76 GB | 删 `runs/lab/data`（3.2 G 测试录像）、三份镜像 tar（约 640 M）、`ui-lab-*` 中间目录 |
| kanjia 镜像 | 9 个 × 810 MB = 7.3 GB | 2 个 = 1.62 GB | 5.7 GB | 删 `v0.36.10/11/12/12b`、`r14/r14b/r14c` |
| 测试容器 | `kj-nvr` `kj-rtsp` `kj-pub1` `kj-pub2` | 0 | — | `docker rm -f` 精确名称 |
| 测试网络 | `kj-lab` | 0 | — | `docker network rm kj-lab` |
| 构建缓存 | 29.93 GB / 354 项 | 未动 | 0 | 与其他项目共享，不可归属 → 保留并记录 |
| 磁盘可用 | 424.3 GB | 434.2 GB | +9.9 GB | — |

保留的可再生成证据：`runs/r14/ui-before`、`ui-after2`、`screenshot-index.json`、`audio-verify*.json`、`lab-picks`（4 张 LAB 图）、发布二进制与 `.sha256`。

## 三、生产（BEFORE → PRE_CLEANUP → AFTER）

| 类别 | BEFORE | PRE_CLEANUP（dry-run 候选） | AFTER | 释放 |
|---|---|---|---|---|
| kanjia 镜像 | 12 个（v0.36.0…v0.36.11 + latest） | 12 个候选，白名单排除 v0.36.13/14 | 2 个（572 MB × 2） | 约 5.7 GB |
| 部署目录旧 tar | 8 个（1.6 G） | 8 个候选 | 0 | 1.6 GB |
| 自动备份 | 10 个（113 M） | 保留最新 2 个，其余 8 个候选 | 2 个（23 M） | 约 90 M |
| `/tmp` 上传包 | 4 个（约 850 M） | 全部候选 | 0 | 约 850 M |
| 部署目录总量 | 201 G | — | 197 G | 约 4 G（不含录像增长） |
| 录像 | 184 G | 保护 | 184 G（继续增长） | 不计入收益 |
| 磁盘可用 | 712 GB | — | 716 GB | +4 GB |

`safety order` 执行记录：保护清单 → 候选 → dry-run 打印 → 白名单与保护清单求交为空（脚本内置 `case` 断言，命中即 `exit 2`）→ 绝对路径与挂载点核对（容器路径 = 宿主路径 `/vol5/1000/kanjia`）→ 精确对象删除（镜像按 `repository:tag`、文件按 `ls` 结果逐个 `rm -f`）→ 清理后业务复验（见第五节）。

未使用的命令：`docker system prune -a --volumes`、`docker volume prune -a`、`docker image prune -a`、`docker builder prune`、`git clean -xfd`、任何对 `data/` 的递归删除。

## 四、清理净变化

| 口径 | 值 |
|---|---|
| 本地释放 | 6.76 GB（`runs/`）+ 5.7 GB（镜像）= 12.5 GB |
| 生产释放 | 5.7 GB（镜像）+ 1.6 GB（tar）+ 0.09 GB（备份）+ 0.85 GB（/tmp）= 8.2 GB |
| 合计 | 约 20.7 GB |
| 录像真实增长 | 184 G 量级未变（清理期间继续写入，未删除任何录像） |

## 五、清理后业务复验

| 检查 | 结果 |
|---|---|
| 生产版本 | `kanjia v0.36.14 (d917a77)`，重启 0，healthy |
| 三路镜头录像 | 最后分段均在 0.2 分钟内；10 分钟内新增 12 个分段 |
| 日志 | `level=ERROR` 0；`record_gap` 0；`recorder write failed` 0；`segment closed with an error` 0 |
| 数据库 | `deploy_guard post` 业务计数 3/3/14/3 未变；索引 9876 |
| 回滚能力 | 上一版镜像 `kanjia:v0.36.13` 在位；最近备份 2 份可用 |
| 本地 | 无 `kj-*` 容器；`runs/` 790 MB |

## 六、未清理 / 保留说明

- 本地 Docker 构建缓存 29.93 GB：与其他项目共享，无法归属，保留。
- 本地卷 64 个 / 44.77 GB：属于其他项目，只登记不删。
- 生产其他项目的 240 个镜像 / 24.45 GB：只登记，仅删 `kanjia` 前缀。
- `runs/r04`、`runs/r05` 等历史轮次证据：本轮未删（合计 < 400 MB），下轮可归并。

## 七、异常与偏差

- 第一次在生产执行清理时以非 root 运行，`docker rmi` 因 socket 权限失败（文件类删除成功）；随后用 sudo 重跑完成镜像删除。已记录在 `runs/r14/cleanup14.sh` 的输出里。
- 清理脚本的 `--apply` 参数无法通过 `pr.py run` 传入（它把参数当文件上传），改用 `runs/r14/sudo.py` 执行；这是工具用法问题，不是清理失败。
