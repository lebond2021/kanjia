# 开发与发布流程

目标：**小步、可验证、可回滚**。每个版本从提交到生产都能回答“这是哪份代码、跑过什么、怎么退回去”。

## 一、日常改动

1. 先复现：写一个会失败的测试，或至少有可复现的命令与日志。
2. 改最小面：优先在现有模块里补，不新建平行实现。
3. 本地快速验证（不做全量）：
   ```bash
   go build ./... && go vet ./...
   go test -count=1 ./internal/<受影响的包>/
   ```
4. 前端或文本改动后：
   ```bash
   python3 scripts/check_js_syntax.py     # 只有 dist 变了
   python3 scripts/check_encoding.py      # 任何文本改动
   ```
5. 提交前钩子已启用（`core.hooksPath=.githooks`），会对暂存区跑凭据扫描。若被拦下，删掉凭据，不要用 `--no-verify`。

## 二、提交

- 一个 commit 一件事，标题写“做了什么”，正文写“为什么”和“怎么验证的”。
- 相关文件一次提交完，避免留下编译不过的中间态。
- 不提交：`runs/`、`dist/`、`models/*.onnx`、`lib/*.so`、临时脚本、真实数据快照。`.gitignore` 与 `.dockerignore` 已覆盖。

## 三、发布前门禁（PRE_DEPLOY）

```bash
scripts/gate.sh                 # 编码、凭据、build、vet、test、race、govulncheck
WITH_DOCKER=1 scripts/gate.sh   # 附带镜像构建与起服冒烟
```

必须全部 PASS；缺工具记 SKIP 并说明，不允许把 SKIP 当 PASS。此外人工确认：

- [ ] 受影响的 P0 / P1 缺陷有对应回归测试，且修复前会失败
- [ ] 数据库变更只加表/列/索引，旧版本仍可读（`TestOldQueriesStillWorkOnAnUpgradedDatabase` 一类）
- [ ] 旧库升级演练通过（用真实旧 schema 建库 → 升级 → 校验业务引用 → 旧查询仍可跑）
- [ ] 备份与回滚方式写清楚，且实际演练过一次
- [ ] 版本号、`VERSION`/`COMMIT` 注入、发布说明三者一致

## 四、构建发布资产

```bash
# 二进制（与镜像内一致）
CGO_ENABLED=1 go build -trimpath \
  -ldflags "-s -w -X kanjia/internal/version.Version=vX.Y.Z -X kanjia/internal/version.Commit=<sha>" \
  -o dist/kanjiad-linux-amd64 ./cmd/kanjiad
sha256sum dist/kanjiad-linux-amd64 > dist/kanjiad-linux-amd64.sha256

# 部署镜像（生产用的就是这份 recipe）
docker build -f docker/Dockerfile \
  --build-arg VERSION=vX.Y.Z --build-arg COMMIT=<sha> \
  -t kanjia:vX.Y.Z .
```

发布说明写在 `docs/release-notes-vX.Y.Z.md`，资产表里填**实际**的 sha256、镜像 id、镜像 tar 的 sha256。镜像 id 在本地与生产可能不同（不同 Docker 存储驱动对 config 摘要的计算不同），如实记录两者，不要二选一。

## 五、发布

```bash
git tag -a vX.Y.Z -m "..." <sha>
git push origin HEAD vX.Y.Z
gh release create vX.Y.Z --title "..." --notes-file dist/notes.md \
  dist/kanjiad-linux-amd64 dist/kanjiad-linux-amd64.sha256
```

- 先发 pre-release，生产验收通过后再 `gh release edit vX.Y.Z --prerelease=false`。
- 镜像推送需要 `write:packages`；当前 token 没有该权限时，把镜像 tar.gz 作为 Release 资产或留在生产主机，并在发布说明里写“未推送”。

## 六、发布后

1. 按 `docs/production-runbook.md` 部署并验收。
2. 至少观察一个完整录像分段（默认 300 秒）落到磁盘且可播放。
3. 把实际结果写进 `docs/audits/ROUND-XX-REPORT.md`：命令、退出码、通过/失败/跳过/未跑。
4. 生产日志按 `docs/production-runbook.md` 的窗口做聚合审计，新的真实缺陷另开 issue 编号。

## 七、回滚

- 程序回滚：`KANJIA_TAG=<上一版本> docker compose up -d --no-build`。
- 数据库**不回滚**：本轮所有迁移都是加表/加列/加索引，旧程序能读新库；回退程序不会损坏数据。只有确认数据被写坏时才考虑恢复备份，且必须先评估“恢复会丢掉升级后新增的录像索引、事件与标注”。
- 回滚后同样要做业务验收，不要只看容器 running。
