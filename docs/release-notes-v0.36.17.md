# v0.36.17 — 空闲镜头不再冒充服务器错误

- 发布版本：`v0.36.17`
- 对应提交：`5f9575f`
- 发布类型：补丁版本（兼容升级，无数据库变更）

## 本版重点

`v0.36.16` 把"这一路还没有解出画面"从 404 改成 503 + `preview_not_ready` 之后，请求日志把所有 5xx 都记成 ERROR，于是三路既没录像也没检测的镜头每次重启都会在日志里留下 4 条 ERROR。健康系统不该报错，错误计数一旦被正常状态污染就失去意义。

现在请求日志的级别判断收成一个函数：只有 `/api/preview` 的 503 降为 INFO，其他 503 仍是 ERROR，`/api/preview` 的 500 也仍是 ERROR。

## 新增与改进

| 项目 | 说明 |
|---|---|
| 请求日志级别 | `statusLevel(status, path)` 单一判断点，可测试 |
| 单元测试 | `TestStatusLevelKeepsPreviewNotReadyQuiet` 覆盖 6 种状态/路径组合 |

## 修复

- **KJ-R16-005**：空闲镜头的 503 `preview_not_ready` 被记为 ERROR，污染错误计数。

## 兼容性与升级

- 无数据库变更，无接口语义变化；`v0.36.16` 的 503 契约保持不变。
- 升级方式与以往一致：切换 `KANJIA_TAG` 并重建容器；回滚切回上一版镜像。

## 已知限制

- RTSP 音画同步仍未通过验收（同步源经 RTSP 一跳带 41–578 ms 接入偏移，不能作为基准），≤200 ms 判据为 NOT_RUN。
- 共享转码仍默认关闭。
- GitHub Actions 在本账号被平台侧禁用，CI 为 BLOCKED；本地构建与测试证据独立成立。

## 下载与验证

| 资产 | 平台 | 大小 | SHA256 |
|---|---|---|---|
| `kanjiad-linux-amd64` | linux/amd64 | 20,925,840 B | `e3ccf8af89619b9ccae94f1bb22969eaba06b60825d939b993304890eb82f700` |
| `kanjiad-linux-amd64.sha256` | — | 86 B | 见资产本身 |

- 安装与升级：`docs/production-runbook.md`
- 完整变更：见 `CHANGELOG.md` 的 `v0.36.17`
- 校验：`sha256sum -c kanjiad-linux-amd64.sha256`，`./kanjiad-linux-amd64 -version` 应打印 `kanjia v0.36.17 (5f9575f)`
