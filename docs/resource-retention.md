# 资源保留与清理规范

这份文件规定本机工作区与生产主机的资源怎么留、怎么清。目标不是「磁盘数字变小」，而是**开发与部署产生的垃圾不增长，同时不动真实数据**。清理是运维动作，不是数据治理动作：真实录像、事件、人脸库、模型、数据库、配置备份的保留由产品策略决定，删它们不在本文范围内。

适用对象：本机开发环境（Windows 工作区、Docker Desktop 或本地守护进程）与生产主机（Docker + 宿主机绝对路径数据目录）。

## 一、目标与边界

### 1.1 清理什么

只清理**可重建或可重新获取**的副产品：

| 类别 | 为什么可清 |
| --- | --- |
| 构建缓存、中间层 | 重新构建即可得到 |
| 旧发布镜像与旧 tar | 有当前版本与回滚版本即可恢复 |
| 验证过的自动备份（超出上限的部分） | 有更新的、已验证的备份可替代 |
| 测试录像、测试导出、测试库 | 证据已提取，且能证明是测试数据 |
| 散落截图 | 已打包成 ZIP 并校验 |
| 一次性脚本 | 已合并进 `scripts/` 或不再需要 |

### 1.2 不清什么

| 对象 | 归属 |
| --- | --- |
| 真实录像、事件片段、缩略图、人脸图 | 产品保留策略（`storage` 段与保留计划） |
| `kanjia.db` 及 WAL/SHM | 业务数据；只做备份，不做清理 |
| 人物库、人工标注、用户配置 | 业务数据；删除需单独确认（`AGENTS.md` 第三节） |
| ONNX 模型、米家 SDK（`lib/*.so`） | 运行时依赖；重新获取成本高 |
| 当前版本与回滚版本的镜像/二进制 | 回滚资产 |
| 来源不明的容器、镜像、卷 | 只登记，不删除 |

### 1.3 判定原则

- **能重新生成，不等于现在可以删。** 先证明可重建路径存在（有源码、有 Dockerfile、有可信下载源），再删。
- **先证明归属，再谈大小。** 说不清是谁创建的、被谁使用的，一律进 `kept`。
- **空间告急不是删录像的理由。** 磁盘紧张时先清可归属的垃圾；仍然不够时，按产品保留策略调整并在报告里写明，不偷偷删真实数据。
- 清理不得改变业务行为：清理后必须复验录像推进与接口健康，见第四节第 7 步。

## 二、三阶段度量

### 2.1 阶段定义

| 阶段 | 时点 | 回答的问题 | 产物 |
| --- | --- | --- | --- |
| `BEFORE` | 清理开始前 | 现在占多少、增长来自哪、值不值得清 | 基线表 |
| `PRE_CLEANUP` | 候选清单确定后、删除前 | 每个候选多大、归属证据是什么、删了会失去什么 | 候选表 + dry-run 输出 |
| `AFTER_CLEANUP` | 删除完成后 | 释放了多少、业务是否正常、还剩什么没动 | 复验表 + 差异 |

三阶段都必须有数字，不能只写「清理完成」。`BEFORE` 与 `AFTER` 用同一口径测同一对象，否则差值没有意义。

### 2.2 必须记录的字段

| 字段 | 要求 | 反例 |
| --- | --- | --- |
| 时间 | 起止时间，带时区（如 `2026-12-11T15:40+08:00`） | 「今天下午」 |
| 主机角色 | `local` / `prod`；不写主机名 | 写真实主机名或 IP |
| 挂载/路径 | 挂载点与相对路径；生产路径用 `<data_dir>` 代称 | 贴出完整生产绝对路径 |
| 统计口径 | `du` 表观大小 / 实际块 / 是否 `-x` 不跨挂载 / 是否去重硬链接 | 「大约 20 GB」 |
| 字节数 | 精确到字节或 MiB，标明单位 | 「不少」 |
| 数据来源 | 命令、退出码、输出文件路径 | 「看过了」 |

### 2.3 度量命令

本机（PowerShell，只读）：

```powershell
Get-PSDrive C | Select-Object Used,Free
$d = Get-ChildItem <local_dir> -Recurse -File -ErrorAction SilentlyContinue
[pscustomobject]@{ Files = $d.Count; Bytes = ($d | Measure-Object Length -Sum).Sum }
Get-ChildItem <local_dir> -Directory | ForEach-Object {
  $s = (Get-ChildItem $_.FullName -Recurse -File -ErrorAction SilentlyContinue |
        Measure-Object Length -Sum).Sum
  [pscustomobject]@{ Dir = $_.Name; MiB = [math]::Round($s / 1MB, 1) }
} | Sort-Object MiB -Descending | Select-Object -First 20
```

生产（Linux，只读）：

```bash
df -h <mount>
du -x --max-depth=2 <data_dir> 2>/dev/null | sort -h | tail -20
docker system df -v
docker image ls --format '{{.Repository}}:{{.Tag}}\t{{.ID}}\t{{.Size}}\t{{.CreatedSince}}'
docker ps -a --format '{{.Names}}\t{{.Image}}\t{{.Status}}'
```

口径说明：

- `du -x` 不跨挂载点；数据目录与系统盘不在同一卷时，不加 `-x` 会把别的卷算进来。
- `docker system df` 的 `RECLAIMABLE` 是估算值，不是删完必然释放的字节数；共享层被多个镜像引用时，删一个镜像不释放整层。
- 镜像 `Size` 列是压缩后大小与虚拟大小混用，跨镜像比较要用 `docker image inspect --format '{{.Size}}'`。
- Windows 的 `Get-ChildItem` 不计压缩/稀疏文件的磁盘占用，与「资源管理器大小」可能不同；以文件字节数为准并注明。

## 三、默认保留上限

上限是默认值，不是硬配额。超过上限要先在报告里写理由（例如回滚验证尚未完成），再决定是否保留。

| 类别 | 默认上限 | 判定依据 | 处置 |
| --- | --- | --- | --- |
| 代码工作区 | 1 个主工作区 + 最多 1 个临时 worktree | `git worktree list` | 临时 worktree 合并或放弃后立即 `git worktree remove`，不长期挂着 |
| Docker 正式镜像 | 当前版本 + 直接上一可回滚版本（2 个 tag） | `docker image ls` + manifest | 更旧的删除；`latest` 指向当前版本，不作为独立计数 |
| 旧 release tar | 可从可信来源（Release 资产、镜像仓库、manifest 记录的哈希）恢复即可删 | tar 的 sha256 与 manifest 比对 | 当前与回滚各保留**一种可用形式**（镜像或 tar），不必两种都留 |
| 自动部署 DB 备份 | 生产默认最多 2 份**已验证**备份 | `PRAGMA integrity_check` + 表计数 | 超出删最旧；删除前确认新备份可打开、计数合理 |
| 配置备份 | 按内容哈希去重 | `sha256sum config-*.yaml` | 哈希相同只留一份；改动后的新配置保留最近 1 份 |
| 测试录像/导出/测试库 | 证据提取后删除 | 路径在测试目录、文件名/内容可证明非真实数据 | 打包证据摘要后删原件；不确定就保留并登记 |
| UI 截图 | 每轮 1 个 ZIP + 小索引 | ZIP 可打开、PNG 可解码、索引与文件一一对应 | 校验通过后清散图；ZIP 不进公开仓库 |
| 临时脚本 | 可复用的进 `scripts/`，一次性的删除 | 是否被文档/其他脚本引用 | 删除前 `grep` 引用；保留的补 `--help` 与用途注释 |
| 构建缓存 | 只清可归属的 | `docker buildx du` / 构建记录 | 无法归属的共享 cache 只登记，不删 |

补充：

- 「上一可回滚版本」指**已验证能起服并读出正确版本串**的那个版本，不是「时间上更早」的那个。
- 备份上限是「份数」，不是「天数」；一天内多次部署产生的多份备份同样受 2 份限制。
- 截图 ZIP 的保留期与轮次报告一致；报告归档后 ZIP 可移出工作区，但不得删除唯一副本。

## 四、安全执行顺序

七步顺序固定，任何一步不满足就停下，不跳步。

### 4.1 第一步：保护清单

先列出**绝对不能出现在删除命令里**的对象，写成显式路径/标签：

```text
当前镜像:        kanjia:vX.Y.Z
回滚镜像:        kanjia:v<prev>
当前 tar:        kanjia-vX.Y.Z.tar.gz (sha256 ...)
回滚 tar:        kanjia-v<prev>.tar.gz (sha256 ...)
最新 2 份备份:    kanjia-<date>.db (integrity_check ok)
配置文件:        config.yaml 及去重后的 1 份历史副本
数据目录:        <data_dir>/data（录像、片段、缩略图、人脸、数据库）
运行时依赖:      models/*.onnx, lib/*.so
进行中的工作:    当前 run 目录、未合并的 worktree
```

保护清单要落到文件（`protected.txt`），后续用集合运算断言，不靠记忆。

### 4.2 第二步：候选清单

按类别列出候选，每条带：对象标识、字节数、归属证据、删除后失去什么、恢复路径。

- 镜像用 `repo:tag` 或 `sha256:<id>`，不用「大概那个旧的」。
- 目录用完整路径，不用通配符。
- 备份用文件名 + sha256 + 完整性检查结果。

### 4.3 第三步：dry-run

先打印将删除的对象，不执行删除：

```bash
# 镜像：先看会删哪些
docker image ls --format '{{.Repository}}:{{.Tag}}\t{{.ID}}\t{{.Size}}' | grep -v -f protected.txt

# 目录：先列文件数与字节
find <target_dir> -type f -printf '%s\t%p\n' | sort -nr | head -50
```

Docker 的 `prune` 子命令多数没有真正的 `--dry-run`；用 `ls`/`inspect` 预演，把「将要删」的列表人工过一遍。批量删除前，把列表写入文件并核对行数与预期一致。

### 4.4 第四步：白名单交集必须为空

保护清单与候选清单的交集必须为空。用集合运算断言，不靠肉眼：

```bash
sort -u protected.txt > /tmp/protected.sorted
sort -u candidates.txt > /tmp/candidates.sorted
comm -12 /tmp/protected.sorted /tmp/candidates.sorted
```

输出非空即停止，逐条修正候选清单。镜像 ID 与 tag 混用时，两种形式都要进断言（`repo:tag` 与 `sha256:id` 分别比）。

### 4.5 第五步：路径 canonical 检查

删除目录前解析真实路径，拒绝危险目标：

```bash
target=$(realpath -m -- "<target_dir>")
case "$target" in
  /|/data|/vol*|"$HOME"|*/..) echo "refuse: $target"; exit 1 ;;
esac
printf '%s\n' "$target"
```

规则：

- 目标必须位于允许的前缀内（测试目录、`runs/`、`dist/`、镜像/备份目录），且前缀本身不是挂载根。
- 拒绝 `/`、`<data_dir>` 本身、`<data_dir>/data`、任何挂载点根目录、含 `..` 的未解析路径。
- Windows 侧用 `Resolve-Path` 后再比较前缀，不直接对用户输入执行 `Remove-Item -Recurse`。
- 符号链接先解析再判断；不删除链接指向的目录之外的东西。

### 4.6 第六步：精确对象删除

- 镜像：`docker image rm <repo:tag>` 或 `docker image rm sha256:<id>`，一次一个，逐个确认退出码。
- 容器：先 `docker inspect` 确认归属与状态，再 `docker rm <name>`；运行中的不删。
- 目录：完整路径 + 明确层级，例如 `Remove-Item -Recurse -LiteralPath '<abs>\runs\r12\tmp'`；不用 `*.log` 之类通配。
- 备份：按文件名逐个删，删前再核对一次 sha256 与「不是唯一副本」。
- 每一步把命令与退出码追加到 `cleanup.log`。

### 4.7 第七步：清理后复验业务

| 项 | 判据 |
| --- | --- |
| 容器 | `docker ps` 中目标容器 running；`healthy`（若有 healthcheck） |
| 版本 | `kanjiad -version` 或 `/api/health` 与预期版本一致 |
| 摄像头 | 在线路数与清理前一致 |
| 录像 | 每路 `last_video_ms` 在推进；等待一个完整分段落盘并可播放 |
| 数据库 | `PRAGMA quick_check` 通过；相机/镜头/事件计数未异常减少 |
| 磁盘 | `df` 显示预期释放量；未释放的差额能解释（共享层、打开的文件） |
| 日志 | 无新增 ERROR；清理动作本身没有触发重连风暴或写入失败 |

复验不通过时，停止后续清理，先恢复业务；能回滚的按回滚流程处理。

### 4.8 禁止项

| 禁止 | 后果 | 替代 |
| --- | --- | --- |
| `docker system prune -a --volumes` | 删除所有未使用镜像、网络、卷，可能带走其他项目的卷 | 按 tag/ID 精确删除；卷默认不动 |
| `docker volume prune -a` | 无归属判断，删掉其他项目的持久数据 | 先用 `docker volume inspect` 确认归属，只删自己创建的具名卷 |
| 无条件 `docker image prune -a` | 删掉回滚镜像与共享基础镜像 | 显式列出要删的 tag，保留当前与回滚 |
| 无范围 `docker builder prune` | 清掉其他项目共享的构建缓存，下一轮构建变慢且不可归因 | `docker buildx du` 查归属；只清本项目可归属的 cache |
| `git clean -xfd` | 删掉未跟踪的配置、模型、本地数据，无法恢复 | `git clean -n` 预演；只清明确路径，`-X` 也需逐项确认 |
| 对生产数据目录递归删除 | 可能删掉真实录像、数据库、人脸库 | 只删测试目录；数据目录只读检查 |
| 按容器名 `grep` 批量删 | 名字不可作为归属依据（游离实例可能叫随机名） | 用 compose project label、镜像名、命令行判定 |
| 删除 `kanjia:latest` | 失去快速回滚位 | `latest` 跟随当前版本，保留上一 tag |

另：`rm -rf` 在生产主机上默认不用；必须用时先 `realpath`、再列目录、再删，且命令里写完整路径。

## 五、归属判定

### 5.1 Docker 对象

归属优先级从高到低：

1. **compose project label**：`com.docker.compose.project` 与 `com.docker.compose.project.working_dir`。本项目 compose 项目的 `working_dir` 指向生产 compose 目录；不同项目不会共用这个 label 值。
2. **明确 tag**：`kanjia:vX.Y.Z` 这类由本项目构建、且能在 manifest 中找到的 tag。
3. **镜像内二进制与版本串**：`docker run --rm --entrypoint /opt/kanjia/kanjiad <image> -version`，能打印本项目版本串的才可能是本项目镜像。
4. **创建时间与构建记录**：仅作为辅助，不作为唯一依据。

```bash
docker inspect <container> --format \
  '{{.Name}} project={{index .Config.Labels "com.docker.compose.project"}} image={{.Config.Image}}'
docker image inspect <image> --format \
  '{{.Id}} tags={{.RepoTags}} created={{.Created}}'
```

判定规则：

- 有 compose label 且 `working_dir` 属于本项目 → 可归属。
- 无 label、无 tag（dangling）→ 只有能对应到本轮构建记录（构建日志、manifest、时间窗）时才可归属；否则 `kept`。
- 名字含 `kanjia` 但无 label、无 tag、版本串打不出 → 视为来源不明，只登记。
- 基础镜像（`golang`、`debian`、`ffmpeg` 依赖层）被多个镜像共享，删本项目镜像不释放整层；不要把「共享层占用」算成本项目可清理的空间。

### 5.2 构建缓存

- `docker buildx du` 或 `docker builder du` 查看 cache 记录与最后使用时间。
- 只清「本轮构建产生、且不再需要」的 cache；跨项目共享的 cache 无法证明归属，**只登记不删除**。
- 清理 cache 后下一次构建会变慢，这属于预期代价，不写成「异常」。

### 5.3 文件与目录

- 归属证据：路径前缀（`runs/`、`dist/`、测试目录）、文件名模式（`kanjia-<date>.db`）、内容指纹（sha256 与 manifest/报告一致）。
- 时间只用于排序，不用于判定「是不是测试数据」；一个三天前的文件也可能是唯一证据。
- 无法归属 → `kept`，并在报告「未处理项」里写明原因与建议。

### 5.4 登记格式

所有权不明的对象统一登记，不删除：

```text
kind=image id=sha256:<id> size=<MiB> reason=no-label-no-tag last_used=unknown action=kept
kind=volume name=<name> reason=unknown-owner action=kept
kind=cache id=<id> reason=shared-across-projects action=kept
```

## 六、回滚优先

清理的第一约束是「随时能退回去」，不是「腾出最多空间」。

| 规则 | 说明 |
| --- | --- |
| 回滚资产未验证前不删 | 上一版本镜像/二进制必须先 `-version` 通过、必要时起服验证，才算可用回滚位 |
| 至少保留一种可用形式 | 当前与回滚各保留镜像或 tar 之一；两种都留可以，但超出上限要写理由 |
| 备份不轮换掉唯一副本 | 删除旧备份前，确认新备份 `integrity_check` 通过、表计数合理、能打开 |
| 删除顺序 | 先删最旧且可再获取的（旧 tar），再删旧镜像，最后才动构建缓存 |
| 生产与本地分别判定 | 本地删了镜像不代表生产能删；两边各自保留回滚位 |
| 发布期间不清理 | 从打 tag 到部署验收完成之间，不删除任何镜像、tar、备份 |

回滚演练的记录（起服命令、版本串、耗时）写进报告；只有记录过，才允许把更旧的资产判为可删。

## 七、交付物

### 7.1 报告：`docs/audits/CLEANUP-ROUND-XX.md`

固定结构：

```markdown
# CLEANUP-ROUND-XX — <主机角色> 资源清理

- 时间窗口：YYYY-MM-DDTHH:MM+08:00 — HH:MM+08:00
- 主机角色：local / prod
- 关联轮次：Round XX
- manifest：docs/audits/CLEANUP-ROUND-XX.manifest.json

## 一、三阶段度量

| 阶段 | 时间 | 对象 | 口径 | 字节 | 来源 |
| --- | --- | --- | --- | --- | --- |
| BEFORE | ... | ... | du -x | ... | 命令+退出码 |
| PRE_CLEANUP | ... | ... | ... | ... | ... |
| AFTER_CLEANUP | ... | ... | ... | ... | ... |

## 二、保护清单

（逐项列出，注明为什么不可删）

## 三、候选与处置

| 类别 | 对象 | 字节 | 归属证据 | 处置 | 理由 |
| --- | --- | --- | --- | --- | --- |
| image | kanjia:v0.36.9 | ... | manifest tag | deleted | 超出「当前+回滚」 |
| volume | <name> | ... | 无 label | kept | 来源不明 |

## 四、删除明细

（命令、退出码、实际释放字节；一条一行）

## 五、复验

| 项 | 清理前 | 清理后 | 结论 |
| --- | --- | --- | --- |

## 六、未处理项

（kept 的对象、原因、建议；共享 cache 与来源不明资源在此登记）
```

要求：

- 数字与 manifest 一致；不一致时以 manifest 为准并说明差异。
- 不写真实主机名、IP、口令、生产绝对路径；用 `local`/`prod`、`<data_dir>`。
- 「释放字节」写实测差值；共享层导致差值小于对象大小时要解释。

### 7.2 manifest：`cleanup-manifest.json`

与报告同目录，供脚本与下轮清理复用。字段：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `host_role` | string | `local` / `prod` |
| `category` | string | `image` / `container` / `volume` / `cache` / `dir` / `backup` / `screenshot` / `script` |
| `candidate` | array | 候选对象标识（tag、ID、路径），不含主机信息 |
| `protected` | array | 保护清单对象 |
| `deleted` | array | 实际删除的对象与退出码 |
| `kept` | array | 保留对象与原因（`unattributed`、`rollback`、`only-copy`、`shared-layer`） |
| `errors` | array | 删除失败的对象、错误摘要 |
| `size` | object | `{candidate_bytes, deleted_bytes, freed_bytes}`，单位字节 |
| `measure` | array | 每阶段 `{stage, bytes}`，stage 取 `BEFORE` / `PRE_CLEANUP` / `AFTER_CLEANUP` |
| `verification` | object | 复验项与结论，如 `{health: "ok", recording: "advancing", db: "quick_check ok"}` |

示例：

```json
{
  "host_role": "local",
  "category": "image",
  "candidate": ["kanjia:v0.36.9", "sha256:<id>"],
  "protected": ["kanjia:v0.36.11", "kanjia:v0.36.10"],
  "deleted": [
    { "object": "kanjia:v0.36.9", "exit": 0 }
  ],
  "kept": [
    { "object": "sha256:<id>", "reason": "unattributed" }
  ],
  "errors": [],
  "size": {
    "candidate_bytes": 0,
    "deleted_bytes": 0,
    "freed_bytes": 0
  },
  "measure": [
    { "stage": "BEFORE", "bytes": 0 },
    { "stage": "PRE_CLEANUP", "bytes": 0 },
    { "stage": "AFTER_CLEANUP", "bytes": 0 }
  ],
  "verification": {
    "health": "ok",
    "recording": "advancing",
    "db": "quick_check ok"
  }
}
```

字段规则：

- `candidate` 与 `protected` 的交集必须为空；脚本读入时先断言，非空拒绝执行。
- `size` 三个值都填；`freed_bytes` 是 `df`/卷可用空间的实测差值，不是 `deleted_bytes` 的复制。
- `errors` 非空时，报告必须有对应段落；不能吞掉失败。
- manifest 不含主机名、IP、绝对生产路径；对象标识用 tag/ID/相对路径。

## 八、常见误判

| 现象 | 实际原因 | 处理 |
| --- | --- | --- |
| `df` 释放量小于删除量 | 文件被进程持有（deleted but open），或 overlay 共享层未释放 | `lsof +L1` 查持有进程；重启该进程才释放，不要继续 `rm` |
| 删了镜像，空间没变 | 层被其他镜像共享 | 用 `docker image inspect` 看共享层；只登记，不反复删 |
| `du` 总和小于 `df` 已用 | 硬链接去重、稀疏文件、保留块、快照 | 注明口径差异，不追着数字删 |
| 容器日志目录持续增长 | 日志轮转未配置 | 改 `log-opts`（`max-size`、`max-file`），不是删日志了事 |
| 备份目录里两份文件大小相同 | 同一次 `VACUUM INTO` 的副本 | 按 sha256 去重，保留一份 |
| 清理后首帧延迟变大 | 构建缓存被清，镜像重建 | 预期代价；在报告里写明，不算回归 |
| Windows 显示大小与 `df` 不符 | 压缩/稀疏、回收站、卷影副本 | 以文件字节为准；回收站与卷影另行确认 |

## 九、与发布流程的衔接

- 发布期间（打 tag 到部署验收完成）禁止清理镜像、tar 与备份，见第六节。
- 下轮清理的「当前版本 / 回滚版本」直接读 `dist/release-manifest-vX.Y.Z.json`，不靠文件名猜。
- 发布产生的临时资产（中间 tar、重复打包）在 manifest 记录后即可清理，但保留的那一份必须与 manifest 哈希一致。
- 清理发现的异常（例如来源不明的常驻容器、异常增长的日志、无法解释的磁盘占用）按 `AGENTS.md` 第四节登记到统一登记册，不当作清理的副产物一笔带过。
