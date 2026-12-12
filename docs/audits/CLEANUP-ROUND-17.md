# CLEANUP ROUND 17 — 主机与生产的三阶段实测

- 执行时间：2026-12-12 12:2x–12:3x +0800（主机与生产分开测量）
- 部署版本：v0.36.19（`2d76fba`），清理发生在部署、截图、交付包验证之后
- 机器可读清单：`docs/audits/cleanup-manifest-round-17.json`

---

## 一、保护集（先定，再删）

主机：

- 当前版本与上一版本的本地镜像：`kanjia:v0.36.19`、`kanjia:v0.36.18`
- 本轮交付包：`runs/r17/KANJIA-UI-ROUND-17-v0.36.19.zip`
- 各轮审计包：`runs/r13..r16/KANJIA-UI-ROUND-*.zip`
- 报告引用的证据：`runs/r17/coverage-24h.json`、`coverage-v03618.json`、`preview-http.json`、`prod-preview.json`、`pre-check-03619.json`、`release.json`、`shots17.py`、`build_zip.py`、`runs/r16/coverage-24h.json`、`runs/r15/prod-av-before.csv`

生产：

- **保护集在脚本里动态推导**：`docker inspect kanjia --format '{{.Config.Image}}'` 取当前标签；再取比它低的最高版本标签作为回滚点。没有写死 `v0.36.18`。
- 两份最新的自动备份（先验证 `pragma integrity_check` 与 cameras 计数，再决定删除更旧的）。

任何“候选 ∩ 保护集”非空都会让脚本直接退出——本轮交集为空。

---

## 二、主机

| 阶段 | 时刻 | `runs/` | C: 可用 |
|---|---|---|---|
| BEFORE | 00:28 | 823,941,244 B | 427.9 GB |
| PRE_CLEANUP | 12:20 | 1,732,604,541 B | 491.5 GB |
| AFTER_CLEANUP | 12:31 | **631,179,658 B** | 488.5 GB |

删除（按路径，合计 **1,101,461,438 B**）：

| 路径 | 字节 | 理由 |
|---|---|---|
| `runs/r13/v03611.tar.gz` | 214,111,744 | v0.36.11 的发布镜像包，镜像已退役、源码可重建 |
| `runs/lab/data` | 572,354,008 | 本轮合成实验室录像与库 |
| `runs/r17/assets` | 235,073,026 | v0.36.19 的 tarball 与二进制，GitHub Release 上有同样字节 |
| `runs/r17/zip-stage` | 35,440,866 | 交付包的暂存副本 |
| `runs/r17/ui-production-before` | 9,605,215 | 已进交付包 |
| `runs/r17/ui-production-after` | 9,630,926 | 已进交付包 |
| `runs/r17/lab-ui` | 484,280 | 已进交付包 |
| `runs/r17/kanjia-r17.db` | 12,046,336 | 生产库副本，证据已落成 JSON |
| `runs/r15/kanjia-r15.db` | 12,013,568 | 上一轮同类副本 |
| `runs/r14/downloads` | 小 | 第 14 轮临时下载 |
| `runs/r15/ui` | 707,224 | 被该轮 ZIP 取代的散图 |

容器与网络：`kj-nvr`、`kj-rtsp`、`kj-pub1`、`kj-pub2` 全部移除；网络 `kj-lab` 移除；`docker ps -a` 中已无 `kj-*`。
镜像：删除 `kanjia:r17`、`kanjia:v0.36.17`；保留 `kanjia:v0.36.19`（`e9fcd9b53567`）与 `kanjia:v0.36.18`（`eed51342e50c`）。

**C: 可用空间从 491.5 GB 变成 488.5 GB（少了 3 GB）**，同期其它项目也在读写，因此本轮不声称整盘有任何释放；可归因的只有上表逻辑字节。

---

## 三、生产

| 项 | 前 | 后 |
|---|---|---|
| 镜像 | v0.36.19 / v0.36.18 / v0.36.17 | **v0.36.19 / v0.36.18** |
| 自动备份 | 3 份（23:48、00:01、01:22） | **2 份**（00:01、01:22） |
| `/tmp` 上传包 | `v03619.tar.gz` 214,130,716 B | 已删 |
| `/vol5/1000` | 209 G 已用 / 720 G 可用 | 202 G 已用 / 727 G 可用 |

删除对象与理由：

- 镜像 `kanjia:v0.36.17`（`sha256:f4c7377f…`）：v0.36.18 成为新的回滚点，两个版本足够回滚。删前、删后都对保留的两个版本执行了 `docker run --entrypoint /opt/kanjia/kanjiad -version`，分别打印 `kanjia v0.36.19 (2d76fba)` 与 `kanjia v0.36.18 (6b7d33f)`。
- 备份 `kanjia-20261211-234806.db`：比保留的两份更旧；保留的两份都通过 `pragma integrity_check` 且 cameras 5。
- `/tmp/v03619.tar.gz`：已 `docker load` 并核对过 in-image 版本与 sha256。

**磁盘变化不能全算成清理成果。** 录像是滚动保留的，这 11 小时里自然覆盖了一部分；本轮可归因的物理释放约 **798.6 MB**（572 MB 镜像层 + 214 MB 上传包 + 12 MB 备份）。清单里 `physical_reclaim_attributable_bytes` 记录的就是这个数，`df` 的变化单列。

清理后业务复核（只读）：

```
kanjia v0.36.19 (2d76fba) linux/amd64 go1.26.12
kanjia  kanjia:v0.36.19  Up 11 hours (healthy)
health=200
三路镜头仍在写；部署后窗口 ERROR=0、ffmpeg=3 x264=0、12 个新分片
```

---

## 四、没有做的事（明确写清）

- 没有执行 `docker system prune`、`docker volume prune`、`docker image prune -a`、`docker builder prune`、`git clean -xfd`。
- 没有删除任何真实录像、事件、人物、标注、告警历史、用户配置、卷。
- 没有触碰其它项目的容器（fundana、mediadiscover、md-* 等保持原样）。
- 没有为达到 1 GiB 目标而删除唯一证据：`runs/` 631 MB 中最大的是五个历史轮次 ZIP（合计约 177 MB）与三份旧发布二进制（约 63 MB），都写明保留理由。

---

## 五、下一轮

1. `runs/r10..r12/assets` 的三份旧发布二进制若确认 GitHub Release 仍可下载，可改为“只留 sha256 记录”。
2. 历史轮次 ZIP 已逐轮累积到 5 个（约 177 MB）；若交付方式允许，可保留最近两轮 + 更早的仅留索引摘要。
3. 生产侧继续保持“当前 + 上一版”两镜像、两份备份；下一轮清理仍用动态保护集，不写死标签。
