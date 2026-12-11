# 发布与仓库治理规范

这份文件规定「一次发布怎么算完成」。每个版本都要能回答三个问题：**这是哪份代码、跑过什么、怎么退回去**。操作命令以 `docs/development-workflow.md` 与 `docs/production-runbook.md` 为准，本文只定规则、判据与记录方式，不重复操作细节。

适用范围：本仓库的全部 commit、tag、Release 与生产部署。文档与治理提交同样受第一节和第八节约束。

## 一、提交规范（Conventional Commits 1.0.0）

### 1.1 标题格式

```
type(scope): imperative summary
```

- `type` 只取下面十种，不用自造类型：

| type | 用途 | 例子 |
| --- | --- | --- |
| `feat` | 新增用户可见能力、配置项、接口字段 | `feat(face): add per-lens recall window` |
| `fix` | 修缺陷，行为向预期收敛 | `fix(recorder): stop declaring an empty audio track` |
| `perf` | 不改变行为的性能改进 | `perf(hub): drop one allocation per frame fan-out` |
| `refactor` | 不改行为的结构调整 | `refactor(store): split segment queries into their own file` |
| `docs` | 只改文档、注释、模板 | `docs(release): add the asset identity checklist` |
| `test` | 只改测试与测试数据 | `test(runtime): cover a gap shorter than the alert window` |
| `build` | 构建脚本、依赖版本、打包 | `build(docker): pin the ffmpeg base image` |
| `ci` | 流水线与检查脚本 | `ci: run the race detector on hub` |
| `chore` | 杂项，不影响源码行为 | `chore: drop the unused probe script` |
| `revert` | 回退某个提交 | `revert: fix(recorder): ...` |

- `scope` 用受影响的包或模块名：`store`、`runtime`、`httpapi`、`hub`、`recorder`、`livetx`、`web`、`docker`、`deploy`、`docs`。跨模块时选影响最大的那个，不写 `all`、`misc`。
- `summary` 写「做了什么」，祈使句，不加句号。中文直接写，不超过 40 字；英文小写开头，不超过 72 字符。
- 一个提交只允许一个 `type`。既加功能又修缺陷时拆成两个提交：先 `fix`，再 `feat`。

### 1.2 正文与页脚

标题之外，正文按固定顺序写三段，缺哪段就在提交正文里说明原因：

1. **现象**：用户或运维看到的是什么。带可观察事实（接口返回、日志指纹、界面表现），不写「有问题」。
2. **根因**：为什么发生。定位到函数、字段、时序或配置项；没定位到就写「未定位」和已排除的假设。
3. **兼容影响**：数据库、配置、接口、旧客户端、回滚后的行为。没有影响写「无」。

页脚固定用 `Refs:` 关联审计编号，多个用逗号分隔：

```
Refs: KJ-R13-004, KJ-R12-002
```

编号来自 `docs/audits/AUDIT-ROUND-XX.md` 的统一登记册；没有编号的改动说明来源（外部复审、用户反馈、巡检观察）。

完整示例：

```
fix(recorder): declare audio only for lenses that carry audio

RTSP lenses wrote an Opus track with zero packets: the recorder declared
audio from the global switch while the capture command ran with -an, so
players showed a silent stream that could not be removed.

Decide the track per lens through recorder.Options.AudioFor; keep the
global switch as the fallback and log a warning when the source lookup
fails, so a missing sound is visible instead of silent.

Compatibility: existing segments are untouched; no schema change; the
option defaults to the current global behaviour.
Refs: KJ-R12-002
```

### 1.3 破坏性变更

破坏性变更用两处同时标记，缺一不可：

- 标题在 `type(scope)` 后加 `!`：`feat(api)!: drop the unversioned export route`
- 页脚写一段 `BREAKING CHANGE:`，说明**谁受影响、怎么迁移、回滚后是否还能读**：

```
BREAKING CHANGE: /api/export no longer accepts the legacy `range` query
parameter. Clients must send `from` and `to` (RFC 3339). The old form
returns 400 with code `bad_range`; no data is migrated.
```

在 0.x 阶段，破坏性变更只允许随 minor 发布，并且必须在 Release Notes 的「兼容性与升级」一节单独成段。

### 1.4 一个提交一个可审阅逻辑单元

判定标准三条，全部满足才算一个单元：

- 能单独 review：diff 的每一行都属于同一个解释。
- 能单独 revert：`git revert <sha>` 之后仓库仍可构建、测试仍通过。
- 能单独解释：不看别的提交也能说清动机。

不允许混在一个提交里的组合：

| 混合 | 为什么不行 | 拆法 |
| --- | --- | --- |
| 重构 + 行为变更 | 出问题时无法判断是搬家还是改逻辑 | 先 `refactor`（测试不变），再 `fix`/`feat` |
| 格式化 + 逻辑 | diff 被空白淹没，review 失效 | 格式化单独一个 `chore`，且不与逻辑同批推送 |
| 多个不相关缺陷 | revert 会连带撤掉别的修复 | 一缺陷一提交 |
| 依赖升级 + 功能 | 回归时无法二分定位 | 升级单独 `build`，功能另提 |
| 生成物 + 源码 | 历史膨胀，且生成物有第二个真相 | 生成物不入库，见 1.5 |

大改动拆成可回滚的序列：先加新路径（`feat`，旧路径仍走），再切换调用（`refactor`），最后删旧实现（`refactor` 或 `chore`）。每一步单独可部署。

`main` 上的每个提交都必须 `go build ./...` 与 `go vet ./...` 通过；不留下编译不过的中间态。确实需要中间态时放在开发分支，不合入 `main`。

### 1.5 禁止项

| 禁止 | 后果 | 正确做法 |
| --- | --- | --- |
| `git add .` / `git add -A` 不看内容 | 把 `runs/`、数据库、截图、`dist/` 带进历史 | 显式列路径，或 `git add -p` 逐块确认；提交前 `git diff --cached --stat` 与 `git diff --cached` 各看一遍 |
| 提交截图、数据库、录像、令牌、镜像包 | 体积、隐私、凭据泄露，且无法真正删除 | `.gitignore` 已覆盖 `runs/`、`*.db`、`dist/`、`*.tar.gz`；仍要人工核对暂存区 |
| `--no-verify` 跳过提交钩子 | 凭据扫描是最后一道，跳过等于没有 | 被拦下就删凭据或改写法，见 `scripts/check_secrets.py` |
| 提交大于 1 MB 的非源码文件 | 仓库克隆变慢，且不可逆 | 放 Release 资产或生产主机，仓库里只留哈希与说明 |
| 把 `internal/web/dist` 当构建产物忽略 | 它就是这个项目的源码，前端无构建步骤 | 正常提交，改完跑 `scripts/check_js_syntax.py` |
| 在提交正文写真实主机、路径、账号 | 历史里永久留存 | 用角色与相对路径，例如「生产主机」「`<data_dir>`」 |

## 二、版本策略

### 2.1 编号与升级判据

版本形如 `v0.x.y`，tag 指向实际构建的那个 commit。

| 变更性质 | 版本位 | 判据 |
| --- | --- | --- |
| 修复缺陷、文案与样式纠正、内部重构、测试补充 | patch（`y`） | 没有新增配置项，没有新增接口字段，用户操作路径不变 |
| 新增能力、新增配置项、新增接口字段、界面结构调整 | minor（`x`） | 旧配置仍能启动，旧客户端仍能用；新增项有默认值 |
| 破坏性变更 | minor（0.x 阶段） | 必须带 `!` 与 `BREAKING CHANGE:`，并写迁移步骤 |

补充规则：

- 热修也走 patch，不跳号、不复用已发布的版本号。已推送的 tag 不删除、不移动。
- 多个 patch 可以在同一轮内连续发布；一轮也可以一个版本都不发。**版本号由变更性质决定，不由 Round 编号决定**，不为了「每轮一个版本」凑内容。
- 版本号、`internal/version` 注入、Release Notes 标题三者必须一致；不一致时以 tag 为准回改另外两处。

### 2.2 0.x 阶段的兼容承诺

0.x 表示**不承诺稳定 API**：接口路径、配置键、内部包结构都可能在下个 minor 调整。但下面三条是硬承诺，任何版本都必须满足：

| 承诺 | 含义 | 验证方式 |
| --- | --- | --- |
| 旧库可读 | 迁移只加表、加列、加索引，不删不改类型 | 用旧 schema 建库 → 升级 → 旧查询仍能跑（`TestOldQueriesStillWorkOnAnUpgradedDatabase` 一类） |
| 旧配置可启动 | 新增配置项都有默认值，未知键不致命 | 用上一版 `config.yaml` 启动当前版本，逐项对照日志 |
| 旧客户端不崩 | JSON 字段只增不改不删；删除字段先标记 deprecated 一个 minor | 上一版前端静态资源对当前后端跑一遍主要页面 |

不满足其中一条时，按破坏性变更处理，而不是「0.x 无所谓」。

### 2.3 版本字符串注入

构建时注入，三处显示必须一致：

```bash
CGO_ENABLED=1 go build -trimpath \
  -ldflags "-s -w \
    -X kanjia/internal/version.Version=vX.Y.Z \
    -X kanjia/internal/version.Commit=<sha>" \
  -o dist/kanjiad-linux-amd64 ./cmd/kanjiad
```

| 位置 | 检查命令 | 期望 |
| --- | --- | --- |
| 二进制 | `./kanjiad -version` | `kanjia vX.Y.Z (<sha>)` |
| 运行实例 | `curl -s http://127.0.0.1:8600/api/health` | 版本与 commit 同上 |
| 界面 | 关于页 | 同一版本串，不出现 `[object Object]`、`dev` |

未打 tag 的本地构建允许显示 `dev` 或 `local-<sha>`，但不得把这种构建当发布资产上传，也不得在部署验收里记成发布版本。

## 三、Release Notes 统一模板

### 3.1 标题与六节

公开 Release 正文与 `docs/release-notes-vX.Y.Z.md` 使用同一份内容，标题格式固定：

```
vX.Y.Z — <本版主要用户价值>
```

「主要用户价值」写用户能感知的一件事，不写模块名堆叠。例如「生产界面审计与移动端导航」，不写「web/httpapi/store 多项修复」。

六节顺序固定，缺节写「无」，不删节：

```markdown
# vX.Y.Z — <本版主要用户价值>

发布日 YYYY-MM-DD。版本 `vX.Y.Z`，commit `<sha>`。一两句说明这一版的主线，
以及明确没有动的地方。

## 一、本版重点

三到五条，每条一句话说清「用户会遇到什么变化」。

## 二、新增与改进

- 能力、配置项、界面调整；新增配置项写默认值与影响面。

## 三、修复

| ID | 问题 | 处理 |
| --- | --- | --- |
| KJ-RXX-NNN | 可观察现象 | 根因一句话 + 改法一句话 |

## 四、兼容性与升级

- 数据库：只加表/列/索引，旧程序可读；需要重建镜像或改配置的步骤。
- 接口：新增字段、行为变化、已废弃项。
- 回滚：回滚到哪个 tag、回滚后数据是否可用。

## 五、已知限制

- 未完成项、未验证项、明确不修的现象。写「未完成」，不写「后续优化」。

## 六、下载与验证

| 资产 | 字节 | sha256 |
| --- | --- | --- |
| `kanjiad-linux-amd64` | NNNNNNNN | `<64 位十六进制>` |
| `kanjiad-linux-amd64.sha256` | NN | — |

验证：`sha256sum -c kanjiad-linux-amd64.sha256`，再运行 `./kanjiad -version`。
```

### 3.2 每节写什么

| 节 | 必须包含 | 不写 |
| --- | --- | --- |
| 本版重点 | 用户可感知的变化、主线目标 | 内部文件名、函数名 |
| 新增与改进 | 新能力、新配置项（含默认值）、界面结构变化 | 「体验更流畅」这类无法验证的话 |
| 修复 | 现象 + 根因 + 改法，带 KJ 编号 | 「修复若干问题」 |
| 兼容性与升级 | 数据库、配置、接口、回滚路径 | 「建议备份」这类空话；备份是流程，不是说明 |
| 已知限制 | 未完成、未验证、明确不修 | 把缺陷写成「设计取舍」 |
| 下载与验证 | 资产名、字节数、sha256、验证命令 | 只写「见附件」 |

写作要求：

- 先事实后结论，数字带口径（文件数、张数、字节数、观察窗口的起止时间）。
- 每条修复能对应到一个可复现的观察或一条测试；对不上就不写进「修复」，放「已知限制」。
- 不用营销词：全新、重磅、极致、颠覆、完美。
- 中文句子用全角标点，代码、路径、命令保持 ASCII。

### 3.3 公开 Release 与内部生产报告的区别

两者受众不同，不能互相复制。内部报告（`docs/audits/ROUND-XX-REPORT.md`）写给项目所有者，公开 Release 写给任何拿到二进制的人。

| 内容 | 公开 Release | 内部生产报告 |
| --- | --- | --- |
| 版本、commit、资产哈希 | 必写 | 必写 |
| 缺陷编号与根因 | 写编号与现象 | 写完整证据链 |
| 服务器身份（主机名、型号、序列号） | 不写 | 用「生产主机」代称，不写具体标识 |
| SSH、端口、账号、口令、令牌 | 不写 | 不写；凭据只在受控文件里 |
| 家庭画面（截图原图、人脸、房间布局） | 不写，截图必须模糊画面像素 | ZIP 留档，但不进仓库、不公开 |
| 生产路径、挂载点、`data_dir` 绝对值 | 不写，用 `<data_dir>` | 可用相对描述，仍不建议写绝对路径 |
| 内网地址、IP、MAC、摄像头序列号 | 不写 | 不写 |
| 部署窗口与耗时 | 可写日期与版本 | 写到时区与分钟 |

判断标准一句话：**公开内容被陌生人看到，是否暴露了「这台设备在哪、里面有什么、怎么进去」**。任何一项为是，就删掉或改成角色描述。

## 四、发布流程

### 4.1 步骤与判据

| 步 | 动作 | 产出 | 判据 | 失败时 |
| --- | --- | --- | --- | --- |
| 1 | 选候选 commit | 一个 `main` 上的 sha | 工作树干净；该 sha 的 CI 有结论 | 换 sha，不改历史 |
| 2 | 更新 README 与版本说明 | `docs/release-notes-vX.Y.Z.md`；README 的版本/能力表 | 资产表留空待填，其余内容定稿 | 文档单独提交，回退不影响代码 |
| 3 | 跑门禁 | `runs/gate.log` | 全部 PASS；SKIP 有原因且不计入 PASS | 修到 PASS，不降级判据 |
| 4 | 核实线上 CI | run URL + head sha + conclusion | 与候选 sha 一致且为 success | 写 `BLOCKED` 并说明原因 |
| 5 | 打 tag | `vX.Y.Z` 注解 tag | tag 指向候选 sha | 删本地 tag 重来；已推送的不动 |
| 6 | 建 Release 与资产 | 二进制、`.sha256`、镜像 tar | 名称/字节/sha256 三项齐全 | 先 pre-release，补资产后转正 |
| 7 | 部署前 guard | `deploy_guard.py pre` 输出 | 13 项全 PASS；基线计数已记 | 任何 FAIL 停止升级 |
| 8 | 部署后 guard 与巡检 | `deploy_guard.py post` + 日志聚合 | 版本串正确；录像推进；分段可播放 | 按回滚流程退回上一 tag |

### 4.2 候选 commit

- 只从 `main` 发布；分支上的提交先合入。
- 候选 sha 一旦确定，后续只允许两类改动：Release Notes 与 README 的版本表（`docs` 提交），以及门禁暴露的缺陷修复（`fix` 提交）。后者会让候选 sha 变化，必须重跑门禁与 CI 核实。
- 记录候选 sha 的短号与长号，后面 tag、manifest、报告都用同一个。

### 4.3 门禁

```bash
scripts/gate.sh                    # 编码、凭据、build、vet、test、race、govulncheck
WITH_NODE=1 scripts/gate.sh        # + 前端语法
WITH_FFMPEG=1 scripts/gate.sh      # + 真实媒体用例
WITH_DOCKER=1 scripts/gate.sh      # + 镜像构建与无摄像头起服
```

门禁口径：

| 项 | 通过标准 | 备注 |
| --- | --- | --- |
| build / vet | 退出码 0 | `CGO_ENABLED=1`，与发布构建一致 |
| test | `go test -count=1 ./...` 全通过 | 失败用例不允许跳过 |
| race | `internal/store`、`runtime`、`httpapi`、`hub` 全通过 | 涉及并发或共享状态的改动必须跑相关包，不是只跑全量默认集合 |
| 编码 | `check_encoding.py` 0 问题 | 任何文本改动都跑 |
| 凭据 | `check_secrets.py` 无命中 | 命中即失败，不看是否为测试值 |
| JS | `check_js_syntax.py` 0 问题 | `internal/web/dist` 改动时必跑 |
| 媒体 | 真实 ffmpeg 用例通过 | 无 ffmpeg 记 SKIP，不记 PASS |
| 镜像 | 构建成功 + `-version` 正确 + 无摄像头起服 healthy | 与 CI 的 docker job 同口径 |
| Chrome | 生产/实验室截图按 `docs/ui-ux-guidelines.md` 采集并逐页点击 | 界面改动必做；纯后端改动可只跑冒烟 |

`gate.sh` 把缺工具记成 SKIP 并计数。**SKIP 不是 PASS**：发布说明或报告里要写清哪项跳过、为什么、由什么替代验证。

### 4.4 核实线上 CI

本地门禁只证明「本机这些命令通过」，不能替代 CI 结论。核实步骤：

```bash
gh run list --commit <sha> --limit 10
gh run view <run-id> --json headSha,conclusion,jobs,url
```

记录四件事，缺一不可：

| 字段 | 来源 | 要求 |
| --- | --- | --- |
| run URL | `gh run view` 的 `url` | 可点开核对 |
| head sha | `headSha` | 与候选 sha 完全一致（长号前 7 位相同也要核全长） |
| conclusion | `conclusion` | `success` 才算绿 |
| 失败 job | `jobs[].conclusion` | 有失败时写明 job 名与首条错误 |

规则：

- 没查到 run、没权限查、或 CI 未触发，写 `BLOCKED` 并写原因（额度、权限、工作流条件），**不写「应该会绿」**。
- 不引用上一次同分支的绿灯推断本次结论。
- 不把本地 `gate.sh` 的结果写成 CI 结论；要写「本地门禁 PASS，CI `BLOCKED`」。
- `release.yml` 会从 tag 重建二进制。CI 产物与本地构建不保证逐字节一致（构建路径、工具链补丁版本、VCS 标记都可能不同），**以实际上传资产的 sha256 为准**，不以本地 `dist/` 的哈希代替。

### 4.5 tag 与 Release 资产

```bash
git tag -a vX.Y.Z -m "kanjia vX.Y.Z" <sha>
git push origin vX.Y.Z

gh release create vX.Y.Z --title "kanjia vX.Y.Z" \
  --notes-file docs/release-notes-vX.Y.Z.md \
  dist/kanjiad-linux-amd64 dist/kanjiad-linux-amd64.sha256
```

- 先发 pre-release；生产验收通过后再 `gh release edit vX.Y.Z --prerelease=false`。
- Release 资产表按「名称 / 字节 / sha256」三列写全；镜像未推送 registry 时，把镜像 tar 的 sha256 一并写进说明，tar 本体可留在生产主机。
- 资产上传后回读一次：`gh release view vX.Y.Z --json assets`，核对字节数与 sha256 和本地文件一致。

### 4.5.1 发布清单（release manifest）

每次发布额外提交一份 `docs/releases/vX.Y.Z.json`，把「这一版到底发了什么」写成机器可核对的事实：

```json
{
  "version": "v0.36.15",
  "tag_commit": "<40 位 sha>",
  "released_at": "2026-12-11T20:40:00+08:00",
  "assets": [
    {"name": "kanjiad-linux-amd64", "bytes": 20890000, "sha256": "..."},
    {"name": "kanjiad-linux-amd64.sha256", "bytes": 96, "sha256": "..."}
  ],
  "image": {"tag": "kanjia:v0.36.15", "config_id": "sha256:...", "in_image_binary_sha256": "...", "tar_gz_bytes": 214000000, "tar_gz_sha256": "..."},
  "ci": {"status": "BLOCKED", "reason": "Actions has been disabled for this user", "run_url": null},
  "gates": {"local": "PASS", "race": "PASS", "govulncheck": "PASS", "encoding": "PASS", "secrets": "PASS"}
}
```

规则：`assets` 必须与 `gh release view` 回读结果逐字节一致；`ci.status` 只写 `PASS` / `FAIL` / `BLOCKED`，写 `BLOCKED` 时 `reason` 必须是真实报错原文；镜像的 `config_id` 与 `tar_gz_sha256` 是两种不同身份，不能互相替代（见 §5.1）。

### 4.5.2 本账号的 CI 现状（2026-12-11 实测）

本仓库的 GitHub Actions 在账号层面被禁用，不是仓库配置问题：

```
$ gh workflow list --all
ci.yml            active
release.yml       active
android.yml       active
$ gh api repos/lebond2021/kanjia/actions/permissions
{"enabled":true,"allowed_actions":"all", ...}
$ gh api repos/lebond2021/kanjia/actions/runs?per_page=5 --jq .total_count
0
$ gh workflow run ci --ref main
HTTP 422: Actions has been disabled for this user.
```

结论：**没有真实 CI 运行记录**，发布资产一律本地构建后手工上传，`release.yml` 从未执行过。每轮报告写 `CI BLOCKED` 并附上面这段证据，不要写「应该会绿」。等账号恢复后再验证 `release.yml` 能重建二进制。


### 4.6 部署前 guard

```bash
python3 scripts/deploy_guard.py pre --baseline /tmp/kanjia-deploy-baseline.json --backup
```

- 逐项 PASS/FAIL，任一 FAIL 停止。
- 同时记录业务基线计数（相机、镜头、分段、事件、人物、人脸、标签），部署后逐项对比；数量减少必须能解释（例如保留策略刚好跑过一轮）。
- 备份用 `VACUUM INTO`，不 `cp` 正在写的库；备份文件记 sha256 与完整性检查结果。

### 4.7 部署后 guard 与巡检

```bash
python3 scripts/deploy_guard.py post --baseline /tmp/kanjia-deploy-baseline.json
```

验收至少包含：

| 项 | 判据 |
| --- | --- |
| 版本 | `/api/health` 与 `kanjiad -version` 都是 `vX.Y.Z (<sha>)` |
| 容器 | running + healthy，restarts 未异常增长 |
| 录像 | 每路 `last_video_ms` 在推进；等待一个完整分段（默认 300 秒）落盘且可播放 |
| 媒体进程 | 用 `/proc` 数 ffmpeg，与预期路数一致；`docker top` 会截断命令行，不能用 |
| 日志 | 按时间窗聚合，ERROR 逐条看，重复 WARN 与异常 INFO 也看；记录指纹与次数 |
| 资源 | CPU、内存、pids、线程、FD 与部署前基线对比，异常增长要解释 |
| 数据 | 计数对比基线；`PRAGMA quick_check` 通过 |

结果写进 `docs/audits/ROUND-XX-REPORT.md`：命令、退出码、通过/失败/跳过/未跑，四项分开写。

## 五、资产身份四件套

### 5.1 四件套

一次发布要能证明「线上跑的这份二进制，就是 Release 里那份」，靠四个独立记录：

| 项 | 采集方式 | 用途 |
| --- | --- | --- |
| tag commit | `git rev-list -n1 vX.Y.Z` | 源码身份；所有构建参数的来源 |
| 独立二进制 | `sha256sum dist/kanjiad-linux-amd64` + `stat -c %s` | Release 资产身份 |
| 镜像内二进制 | `docker run --rm --entrypoint sha256sum <image> /opt/kanjia/kanjiad` | 部署物身份 |
| 镜像 tar | `sha256sum kanjia-vX.Y.Z.tar.gz`（或 registry digest） | 传输物身份；跨主机搬运的核对依据 |

四件套之外，再记运行实例的版本串（`kanjiad -version` 或 `/api/health`）。它是唯一能从外部读到、且不依赖镜像存储的标识。

### 5.2 上一轮实测：192 字节差

上一轮发布的两个二进制并不逐字节相同：

| 来源 | 字节 | sha256 |
| --- | --- | --- |
| 独立构建 `dist/kanjiad-linux-amd64` | 20,888,880 | `1018d7a6f51b04818ed3e8a16da2cbd1488740c1d011f467abb1df2d2a4e658c` |
| 镜像内 `/opt/kanjia/kanjiad` | 20,888,688 | `07db3aab96963d7fb335c0c7303ab9b5524ca2f8e6d34f0bceb7938cb72a9f21` |

差值 192 字节，镜像内更小。最可能的原因：

- `.dockerignore` 排除了 `.git`，`Dockerfile` 的 `COPY . .` 因此把不带版本库的源码送进构建阶段；
- Go 1.18 起默认 `-buildvcs=auto`：在 Git 工作区内构建会把 `vcs.revision`、`vcs.time`、`vcs.modified` 写进二进制；没有 `.git` 时改写 `buildvcs=false`；
- 独立构建在 checkout 内进行，带 VCS 标记；镜像构建不带。`vcs.revision`（40 字节十六进制）加时间与键名，量级正好是百余字节。

这条解释目前是**推断**，必须核实后才能写进发布说明：

```bash
go version -m dist/kanjiad-linux-amd64 | grep -E 'vcs|build'
docker run --rm --entrypoint /bin/sh <image> -c \
  'go version -m /opt/kanjia/kanjiad 2>/dev/null || strings /opt/kanjia/kanjiad | grep -m3 vcs.revision'
```

核实路径，按顺序：

1. 对比两边 `go version -m` 的 build 段：一边有 `vcs.revision`，一边没有 → 解释成立。
2. 用 `go build -buildvcs=false` 重建独立二进制，若尺寸变成 20,888,688 且 sha256 与镜像内一致 → 解释成立且可复现。
3. 若尺寸仍不同，继续查：`-ldflags` 是否完全一致（版本串长度相同不代表字节相同）、`CGO_ENABLED`、Go 补丁版本、`-trimpath` 是否两边都带、基础镜像里的库版本。

规则：**字节不同本身不是缺陷，但必须被解释**。解释不了就不能声称「镜像里就是 Release 那个二进制」，只能写「版本串一致，二进制哈希不同，原因未定位」。

### 5.3 Docker image ID 跨守护进程不可比

上一轮本地镜像 ID 是 `605309cbadab…`，生产上是 `2ab7b1165880…`。同名 tag、同 Dockerfile，ID 仍不同，这是正常现象：

- image ID 是镜像 config 的摘要，config 里含构建时间、构建参数、层摘要、`created` 等元数据；
- 不同守护进程的存储驱动与构建缓存状态不同，同一份源码重建也会得到不同 config 摘要；
- 因此 **image ID 只能用于同一守护进程内的区分，不能作为跨主机身份**。

跨主机证明同一资产，用三件套：

| 证据 | 一致性要求 |
| --- | --- |
| 版本字符串 | `vX.Y.Z (<sha>)` 完全一致 |
| 二进制 sha256 | 独立二进制或镜像内二进制，至少一边与 Release 记录一致 |
| 部署 tar 的 sha256 | 与生产主机上 `docker load` 的那个文件一致 |

三条都对上，才写「生产运行的就是本版资产」。只能对上版本串时，写「版本一致，二进制未核对」。

### 5.4 记录规则

- 发布说明的资产表只写**实际上传**的文件名、字节、sha256；本地 `dist/` 里被覆盖过的旧文件不写。
- 镜像 tar 一旦 `docker save` 产生就不再重打包；重打包会得到不同字节，必须重新记录哈希。
- 每次发布把四件套写进 manifest（第六节），并在 ROUND 报告里引用 manifest 路径。

## 六、release manifest

### 6.1 目的与字段

manifest 是机器可读的发布记录，用于：发布后自动比对、审计回溯、跨主机核对、下轮清理时判断哪个资产可删。

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `version` | string | `vX.Y.Z`，与 tag、版本串一致 |
| `commit` | string | 完整 40 位 sha；不用短号 |
| `built_at` | string | RFC 3339，含时区偏移 |
| `platform` | string | `linux/amd64`（部署目标） |
| `toolchain` | string | `go1.26.x`，`CGO_ENABLED=1`，ffmpeg 版本 |
| `assets` | array | 每项 `{name, bytes, sha256}`；name 用 Release 里的文件名 |
| `image` | object | `{tag, config_id, in_image_binary_sha256}`；`config_id` 是 image ID，标注采集主机角色 |
| `ci` | object | `{run_url, conclusion, sha}`；没核实写 `conclusion: "BLOCKED"` 并在报告说明 |

### 6.2 示例

```json
{
  "version": "v0.36.11",
  "commit": "d7a8e3e0000000000000000000000000000000000",
  "built_at": "2026-12-11T14:20:00+08:00",
  "platform": "linux/amd64",
  "toolchain": {
    "go": "go1.26.0",
    "cgo": "1",
    "ffmpeg": "6.1.1"
  },
  "assets": [
    {
      "name": "kanjiad-linux-amd64",
      "bytes": 20888880,
      "sha256": "1018d7a6f51b04818ed3e8a16da2cbd1488740c1d011f467abb1df2d2a4e658c"
    },
    {
      "name": "kanjiad-linux-amd64.sha256",
      "bytes": 90,
      "sha256": "<sha256 of the checksum file>"
    }
  ],
  "image": {
    "tag": "kanjia:v0.36.11",
    "config_id": "sha256:<image id on the build host>",
    "in_image_binary_sha256": "07db3aab96963d7fb335c0c7303ab9b5524ca2f8e6d34f0bceb7938cb72a9f21"
  },
  "ci": {
    "run_url": "<run url>",
    "conclusion": "success",
    "sha": "d7a8e3e0000000000000000000000000000000000"
  }
}
```

### 6.3 存放与使用

- 路径 `dist/release-manifest-vX.Y.Z.json`，与资产一起上传 Release，或留在生产主机 `<data_dir>/images/` 旁；仓库只保留模板与规则，不保留每版 manifest（含主机相关信息）。
- 部署脚本与清理脚本读它判断「当前版本」「上一可回滚版本」与「资产哈希」，不靠文件名猜。
- manifest 里的哈希与 Release 资产表不一致时，以 Release 为准并回改 manifest，同时记一条异常。

## 七、CI 与安全扫描节奏

| 项目 | 触发 | 命令/位置 | 记录 |
| --- | --- | --- | --- |
| 常规 CI | 每次 push `main`、每个 PR、手动 | `.github/workflows/ci.yml` | run URL、sha、conclusion |
| 漏洞扫描 | 至少每 30 天一次；依赖或工具链变化时立即 | `govulncheck ./...`（固定 `GOVULNCHECK_VERSION`） | 日期、工具版本、命中列表、处置 |
| race | 涉及并发/共享状态的改动 | `go test -race -count=1 ./internal/store/ ./internal/runtime/ ./internal/httpapi/ ./internal/hub/` | 包名、退出码 |
| 编码/凭据 | 任何文本改动 | `check_encoding.py`、`check_secrets.py` | 文件数、命中数 |
| 前端语法 | `internal/web/dist` 改动 | `check_js_syntax.py` | 文件数、问题数 |
| 镜像 | 发布前 | `WITH_DOCKER=1 scripts/gate.sh` | 构建结果、`-version` 输出 |
| 界面 | 每轮 | 按 `docs/ui-ux-guidelines.md` 采集 | 张数、ZIP 校验结果 |

规则：

- 工具版本固定，升级单独一个 `build` 或 `ci` 提交；浮动版本会让「上次通过」无法复现。
- 扫描失败就是失败：不加 `|| true`，不把「数据库连不上」记成「无漏洞」。
- 30 天是上限不是周期任务的全部：只要 `go.mod`、基础镜像、`GOVULNCHECK_VERSION` 变了，就在同一个提交序列里重跑。
- 扫描结论写进 ROUND 报告时区分 `PASS`、`FAIL`、`SKIP`、`BLOCKED` 四种状态，不合并成「已检查」。

## 八、文档/治理提交与产品发布分开

- `docs`、`chore`、`ci` 类提交不触发镜像构建，不重启生产，不打 tag。仓库有提交不等于有新版本。
- 发布版本的边界是**运行时行为变化**：二进制内容变了，或部署配置需要变。只改文档、只改测试、只改 CI 的提交不发布。
- 治理文档（本文件、`AGENTS.md`、`docs/production-runbook.md`）的变更走普通提交，正文写清「改变了哪个流程、谁需要照做」；影响发布判据的变更，在下一次发布前生效，不倒查已发布版本。
- 例外：Release Notes 与 README 的版本/资产表随发布提交；这类 `docs` 提交可以合在发布准备里，但仍不单独触发生产部署。
- 不为 docs-only 提交补 tag，也不为了「让 Release 列表好看」而发空版本。

## 九、出错之后

| 情况 | 处理 |
| --- | --- |
| 错误提交已推送 | `git revert <sha>` 生成回退提交；不 force push、不改写历史 |
| 错误 tag 已推送但未发布 | 保留 tag，发一个 patch 修正；说明里写清两个 tag 的关系 |
| Release 资产损坏或缺失 | 不删除 Release，补传资产并更新说明，必要时发 patch |
| 生产升级后异常 | 按 runbook 回滚到上一 tag；数据库不回滚；回滚后同样做业务验收 |
| 发现已发布版本有 P0 | 优先出 patch，不等待下一轮；ROUND 报告登记编号与时间线 |

所有异常都进 `docs/audits/AUDIT-ROUND-XX.md` 的统一登记册，字段按 `AGENTS.md` 第四节执行。发布流程本身的问题（例如 CI 长期无法核实）同样登记，不当作「临时情况」放过。
