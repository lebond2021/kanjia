# 模型身份（`model_fp`）审计 · round 04

审计对象：仓库根目录（module `kanjia`），只读。
范围：`faces.model_fp` 的产生、传播、比较，以及 `face_model_state` 的状态机。
方法：逐文件通读 + 调用点 grep；每条结论都给出 `path:line`。未运行任何代码，未修改除本文件以外的任何文件。

## 0. 结论

| 编号 | reviewer 主张 | 判定 | 一句话 |
| --- | --- | --- | --- |
| R1 | `AdoptLegacyFaces` 会把所有来源不明的向量认领为当前模型 | **确认存在** | 守卫只有「没有状态行」，模型文件在升级前被换过就会误认领；且状态接口报 `ok`，认领只留在日志里 |
| R2 | `unknown` 状态下无条件退回按名字匹配，混用不兼容特征空间 | **确认存在** | 指纹为空时 SQL 的指纹子句恒真，同名不同指纹的行全部进入同一次匹配；这是代码注释里承认的设计，但仍然会把已知指纹的行拉进来 |

两条都不是「读错代码」造成的误报；限定条件见第 9 节。

## 1. `AdoptLegacyFaces` 写入什么、写到哪些行（Q1）

`internal/store/face_model_state.go:89-100`：

```go
if fp == "" { return 0, nil }                                        // :90-92
`UPDATE faces SET model_fp = ? WHERE model = ? AND model_fp = ''`     // :94
```

- 写入的列只有 `model_fp`，值就是传入的当前文件哈希；不碰 `vec`、`model`、`thumb_path`、`person_id`。
- 命中行 = `model` 等于该名字 **且** `model_fp = ''` 的行。`internal/store/store.go:233-234` 的迁移只回填 `model`、从不回填 `model_fp`，所以升级前的全部人脸行正好落在这个集合里。
- 排除：`model <> ?` 的行（例如 512 维的 `arcface-r50`）——`WHERE model = ?` 直接挡掉；`model_fp <> ''` 的行——同一句的 `AND model_fp = ''` 挡掉。
- **不可能覆盖非空指纹**：`model_fp = ''` 与 `SET model_fp = ?` 在同一条 UPDATE 里，SQLite 单语句原子执行，不存在先读后写的窗口；重复调用时第二次 `RowsAffected() = 0`（`internal/store/face_model_state_test.go:19-50` 断言了这一点）。
- 传入 `fp == ""` 时直接返回，什么都不写（`:90-92`）。

结论：写入范围是精确的，问题不在写入本身，而在「这批行到底是不是这个文件产生的」这个前提从未被验证（第 2 节）。

## 2. 调用时机与守卫（Q2）

唯一调用点：`internal/runtime/face.go:105`（`grep AdoptLegacyFaces` 只命中这一处 + 定义处）。

```
faceEngine()                      internal/runtime/face.go:31-70（懒加载，faceMu 串行）
  └─ r.registerFaceModelIdentity(eng)          :68
       ├─ if !id.Known() { warn; return }      :87-93
       ├─ prev, ok, err := GetFaceModelState   :97
       └─ switch
            case !ok:  AdoptLegacyFaces(name, id.SHA256)   :104-105
                       SaveFaceModelState{State: ok}       :109-111
            case prev.FP == id.SHA256: SetFaceModelFingerprint  :117-118
            default:   SaveFaceModelState{State: changed}       :119-133
```

守卫就是 `case !ok:`，即 `face_model_state` 里**没有这个 name 的行**。它证明的只有一件事：这套安装从来没有记录过指纹（也就是这批向量产生于本功能上线之前）。它**不能**证明这批向量是当前这个文件产生的——向量产生时根本没有人记录文件名。

失败模式（reviewer 描述的场景，逐步）：

1. 旧版本运行，`faces.model_fp` 全为 `''`（列默认值，`internal/store/schema.sql:164`）。
2. 用户换掉识别模型文件（同名、同 128 维），**从未运行过带指纹的版本**，所以 `face_model_state` 没有行。
3. 升级后首次加载：`id.Known()` 为真，`GetFaceModelState` 返回 `ok=false`（`face.go:97`）→ `AdoptLegacyFaces` 把新文件的哈希盖到旧文件产生的全部向量上（`face.go:105`）。
4. 状态写成 `FaceModelOK`（`face.go:109-111`），`FaceStatus.ModelFPState` 直接取 `state.State`（`face.go:1265-1270`），于是接口显示 `model_fp_state: "ok"`、`faces_quarantined: 0`（`FaceModelSplit`，`face_model_state.go:104-113`）。
5. 此后 `KnownFaces` 认为这些行「就是当前文件产生的」，把它们和新向量放进同一次 `MatchBest`。两个特征空间被当作一个。

补充：`face_model_state.go:84-88` 的注释写着「The adoption is disclosed in the status endpoint」，但 `FaceStatus`（`internal/runtime/face.go:1164-1211`）里没有任何「已认领/assumed」字段，只有 `ModelFPState`。认领这件事只出现在一行 `log.Info`（`face.go:115-116`）。注释与实现不一致，这一点本身是可核对的缺陷。

另一条等价入口：首次运行时文件不可哈希（`face.go:87-93` 直接 return，既不写状态行也不设指纹），下一次能哈希时仍然 `ok=false` → 同样走认领。也就是说「读不到文件」不会关闭认领，只是把它推迟。

## 3. `KnownFaces` 的三条谓词（Q3）

`internal/store/persons.go:243-248`，参数 `(model, model, fp, fp)`：

```sql
SELECT f.person_id, p.name, f.vec
  FROM faces f JOIN persons p ON p.id = f.person_id
 WHERE (f.model = ? OR (? = '' AND f.model = '')) AND (? = '' OR f.model_fp = ?)
```

取 `model = 'sface-128'`，当前文件哈希 `'<H1>'`，库中旧行哈希 `'<H0>'` 或 `''`：

**(a) 指纹已知且匹配**（`fp = '<H1>'`，状态行存在且等于当前文件）

```sql
WHERE (f.model = 'sface-128' OR ('sface-128' = '' AND f.model = ''))
  AND ('<H1>' = '' OR f.model_fp = '<H1>')
-- 化简：(f.model = 'sface-128') AND (f.model_fp = '<H1>')
```

旧向量是否参与：**否**。`model_fp = ''`（未认领的遗留行）和 `model_fp = '<H0>'`（被隔离的行）都不满足。

**(b) 指纹已知但与库中某些行不同**

```sql
-- 同上，化简后仍是 f.model = 'sface-128' AND f.model_fp = '<H1>'
```

旧向量是否参与：**否**，只取盖了当前指纹的行。被换掉的文件产生的行全部落选，`FaceModelSplit` 把它们计为 quarantined（`face_model_state.go:104-113`）。

**(c) 指纹未知/为空**（`fp = ''`：引擎没加载、文件不可哈希，或 `SetFaceModelFingerprint(name, "")` 被调用过）

```sql
WHERE (f.model = 'sface-128' OR ('sface-128' = '' AND f.model = ''))
  AND ('' = '' OR f.model_fp = '')
-- 化简：(f.model = 'sface-128') AND TRUE
```

旧向量是否参与：**是，全部**——`'<H0>'` 行、`''` 行、当前行一视同仁。这就是 R2 的机制：指纹未知时，`model_fp` 这一列对查询完全不存在。

另有一个同族分支：`model = ''` 时谓词化简为 `f.model = ''`，即只取 `model` 为空的行。`internal/runtime/face_cluster.go:107-111` 在引擎加载失败时正是传 `model = ""`，于是「拿不到引擎」会静默地变成「拿一个几乎为空的库去比」，而不是报错。

## 4. 是否存在跨指纹比较（Q4）

**命名路径（`KnownFaces` → `MatchBest`）**：

- 指纹已知时不存在。谓词 `AND (? = '' OR f.model_fp = ?)`（`persons.go:247`）把结果集限制在单一指纹内，这是 SQL 层面可以证明的。
- 指纹为空时存在，且是全部（第 3 节 (c)）。

**命名路径之外，存在 6 处跨指纹比较**（候选合并占两处），共同特征是只用维度做守卫：

| 位置 | 守卫 | 比较 |
| --- | --- | --- |
| `internal/runtime/face_store.go:48-60` `growPerson` | `len(old) != len(vec)`（:54） | `face.Cosine(vec, old) >= 0.9`（:57）；`ListFaces` 本身不带任何模型过滤（`persons.go:184-186`），同维异指纹的旧样本会参与，决定「这次不再存」 |
| `internal/runtime/face_store.go:94-102` `candidateMergeTarget` | `len(v) != len(probe)`（:96） | `face.Cosine >= 0.38`（:99） |
| `internal/runtime/face_store.go:135-143` `storeCandidateID` | `len(v) != len(probe)`（:137） | 同上（:140），命中即 `BumpFaceCandidate`（:161） |
| `internal/runtime/face_suggest.go:51-56` `SuggestForPerson` | `len(vec) != len(centroid)` | 候选向量与人物质心求余弦 |
| `internal/runtime/face_cluster.go:74-85` `ClusterUnknown` | 以第一条非空向量的维度为准（:79-85） | 同维即入同一簇；:83 的注释写着「Vectors from an older model cannot be compared」，但代码只比较了长度 |
| `internal/runtime/face_calib.go:160-164` `CalibrateFaces` | `len(vec) != eng.Dim()`（:161） | 同维旧候选被当作当前候选参与 `MatchBest` 与阈值统计 |

注意 `growPerson` 的后果不是「认错人」，而是「少存一个样本」：旧空间向量与新空间向量的余弦落在 0.9 以上属于偶然，但它一旦发生，这次 sighting 就被丢弃。方向是静默降质，不是误标。

## 5. `face_candidates` 在模型更换后的行为（Q5）

`face_candidates` **没有** `model` / `model_fp` 列：建表语句 `internal/store/schema.sql:193-204`，迁移只加过 `quality/state/seen/last_seen_at/vec_hash`（`internal/store/store.go:204-208`），结构体 `internal/store/face_candidates.go:15-36` 也没有对应字段。因此候选行不携带任何来源信息。

模型更换后：

- 旧候选仍然参与合并。`candidateMergeTarget` 按 `lens_id` + ±5 分钟窗口取最近 50 条（`face_store.go:86-91`），只做长度检查（:96），余弦 ≥ 0.38 就把新 sighting 并入旧行（:99-117）；`storeCandidateID` 同理并 `BumpFaceCandidate`（:135-164）。窗口只有 5 分钟（`face_store.go:22-25`），所以跨模型合并只可能发生在「换模型的那一刻正好有回填在跑」，概率低但确实存在。
- 旧候选仍然被拿去和当前库比较：`CalibrateFaces`（`face_calib.go:160-166`）、`SuggestForPerson`（`face_suggest.go:51-56`）、`ClusterUnknown`（`face_cluster.go:74-85`）。这三条路径的时间跨度是「全部历史候选」，比 5 分钟窗口严重得多。
- 最严重的一条：`EnrollFromCandidate`（`internal/runtime/face_calib.go:38-69`）。`vec, derr := c.CandidateVector()`（:38）之后，只要 `len(vec) == eng.Dim()` 就直接复用旧向量（:42 的反向条件），然后 `AddFace`（:69）把它写进 `faces` 并盖上**当前**指纹（`persons.go:142-145`）。:40-41 的注释把风险描述成「128 vs 512」的维度问题，但真正的风险是同维异文件：一个外来向量被永久标记成当前模型产生的，从此可以稳定通过 `KnownFaces` 的指纹过滤。这是唯一一条会「制造」假指纹行的路径，比 `AdoptLegacyFaces` 的一次性认领更隐蔽。

## 6. `AddFace` 的写入语义（Q6）

`internal/store/persons.go:134-151`：`model := ModelForDim(len(vec))`（:135），`fp := s.FaceModelFingerprint(model)`（:142），`INSERT ... (model, model_fp) VALUES (..., ?, ?)`（:144-145）。

- 只要维度是 128/512，`AddFace` **总是**写 `model_fp`，值取自进程内的 `faceModelFP` map；没有「未知就不写」的分支。
- 引擎身份未知时，该 map 里没有条目，`FaceModelFingerprint` 返回 `""`（`face_model_state.go:50-54`），于是行以空指纹落库。后果分两种：
  - 之后出现「无状态行 + 可哈希」的运行 → 被 `AdoptLegacyFaces` 认领（第 2 节），来源仍然未经证实；
  - 之后状态行已存在 → 这些空指纹行被 `KnownFaces` 永久排除，计入 `faces_quarantined`（`face_model_state.go:104-113`），但 `RebuildFaces` 用 `FacesWithOtherModel`（`persons.go:287-289`，条件只有 `model <> ?`）选行，同名不同指纹的行**永远选不中**，所以「按提示重建」对这些行无效。`FaceStatus.FacesStale` 同样来自 `CountFacesWithOtherModel`（`face.go:1256-1257`），显示 0，而 `FacesQuarantined` 显示 N——两个数字互相矛盾。
- `UpdateFaceVec`（`persons.go:167-181`）在重新 embed 之后写当前指纹，语义正确；问题只在它拿不到需要重建的行。

## 7. 哈希覆盖的文件是否就是 ONNX Runtime 加载的那一份（Q7）

`internal/face/engine.go:106-146` 的顺序：

```
Init(LibPath)                                   :108
detectKind(DetModel) → GetInputOutputInfo       :113
NewDetector / NewSCRFD                          :119-121
newRecognizer(opt)                              :128
  ├─ ort.GetInputOutputInfo(opt.RecModel)       :273
  └─ ort.NewAdvancedSession(opt.RecModel, ...)  :329
identityFor(opt.RecModel, ...)                  :134
  ├─ os.Stat(path)                              identity.go:55
  └─ HashFile(path) → os.Open(path)             identity.go:35 / :62
```

即：**先建 session，后算哈希**，而且两者是三次独立的 `open(path)`（`GetInputOutputInfo`、`NewAdvancedSession`、`HashFile`），`os.Stat`（`identity.go:55`）与 `HashFile`（`:62`）之间还有一次独立的打开。

因此哈希认证的是「哈希那一刻这个路径上的字节」，不是「session 实际 mmap 的那份 inode」。可分歧的情形：

1. `NewAdvancedSession`（:329）与 `HashFile`（:35）之间文件被替换/软链被改指向 → session 用旧权重，`recID` 记的是新文件哈希。危险方向：若状态行里恰好已经是新哈希，`registerFaceModelIdentity` 走 `prev.FP == id.SHA256`（`face.go:117`）判定「没变」，于是不隔离，而当前 session 仍是旧空间；此后 `AddFace` 给旧空间向量盖新指纹（第 6 节）。
2. `os.Stat` 与 `os.Open` 之间被替换 → `Size/ModTimeMS` 描述 A 文件、`SHA256` 描述 B 文件，`ModelIdentity` 自相矛盾。
3. 进程运行期间原地替换文件：`recID` 只在 `New` 时算一次（`identity.go:16-17`），不会重算，session 也仍是旧字节——这一方向是安全的（指纹与 session 一致），但下次重载才会发现变化。

窗口很窄（毫秒级，且需要运维同时动文件），但失败是静默的，没有任何校验和比对。诚实结论：**哈希与加载的文件在正常情况下是同一份，在替换竞态下可以不是同一份，代码没有检测这种分歧。**

## 8. 预处理是否被版本化（Q8）

**没有。** 指纹只覆盖识别模型文件的字节（`identity.go:34-47`、`:62`），而特征空间还取决于另外四组没有进入指纹的量：

1. 对齐模板常量 `arcFaceTemplate`（`internal/face/geometry.go:34-40`）与 `alignFace` 的相似变换/双线性采样（`:82-108`）。改一个点坐标，所有人脸向量的数值都会变，文件哈希不变。
2. 归一化参数 `mean` / `inv`（`internal/face/engine.go:292-300`：Arc 用 `127.5` / `1/127.5`，SFace 用 `0` / `1`），其选择依赖 `kind`，而 `kind` 来自配置 `RecKind` 或维度推断（`:280-291`）。同一个文件把 `RecKind` 从 auto 改成显式值，就可能换一套归一化，指纹不变。
3. 输入张量形状 `1×3×112×112`（`:301`）与 `Embed` 里的通道处理（`:358-372`）。其中 `bgr` 字段（`:261`）在仓库里从未被置为 `true`（grep 只有声明与读取两处），是一段死开关，但它的存在说明预处理参数是隐式的、散落的。
4. 检测器文件本身。landmark 由检测器给出，`alignFace` 直接吃这 5 个点（`geometry.go:82-83`），换检测器就会改变对齐结果，进而改变向量。检测器有独立身份 `detID`（`engine.go:135-137`），也暴露为 `FaceStatus.DetectorFP`（`face.go:1264`），但它从不落库到 `faces`，`faces` 表也没有 `detector_fp` 列（`schema.sql:157-165`）。

结论：**同一份权重 + 不同预处理 = 不同特征空间，指纹检测不到。** 这不是实现 bug，是身份定义的覆盖范围问题；但它使「`model_fp` 相同 ⇒ 向量可比较」这个被 `KnownFaces` 依赖的推论不成立。

## 9. 对两条主张的判定

### R1 —— 确认存在

证据链：`face_model_state.go:94`（写入范围）+ `face.go:104-105`（唯一调用点，守卫只有 `!ok`）+ `store.go:233-234`（旧行 `model_fp` 全为 `''`，正好是认领目标）+ `face.go:109-111` / `1265-1274`（认领后状态报 `ok`、隔离数 0）。

限定两点，不影响结论：

- 不能覆盖已盖章的行（`WHERE model_fp = ''`），也不能跨模型名（`WHERE model = ?`）。所以「ALL vectors」应读作「该名字下所有未盖章的行」。
- 「silently」成立：状态接口没有认领标记，`face_model_state.go:87-88` 声称的披露并未实现，唯一痕迹是 `face.go:115-116` 的一行日志。

### R2 —— 确认存在

证据链：`persons.go:247` 的 `(? = '' OR f.model_fp = ?)` 在 `fp=''` 时恒真，配合 `persons.go:244` 的 `FaceModelFingerprint` 在无状态时返回 `''`（`face_model_state.go:50-54`），得到第 3 节 (c) 的 `f.model = 'sface-128' AND TRUE`。`internal/store/face_model_state_test.go:111-134`（`TestUnknownIdentityKeepsNameOnlyMatching`）把这个行为写成了断言：清空指纹后，`KnownFaces` 会返回那个带别的指纹的向量。

这不是疏忽，是注释里明确选择的行为（`persons.go:240-242`、`face.go:88-89`：宁可按名字匹配，也不因一个文件读不到就隔离整库）。但「有意的降级」仍然是缺陷：它把**已知指纹**的行也拉进同一次比较，而不仅仅是把未知行当成未知。

## 10. 建议的最小修复

只列被已确认缺陷直接支撑的改动，不触碰识别算法、不改阈值、不加新表（除第 5 条注明外）。

1. **停止自动认领** —— `internal/runtime/face.go` `registerFaceModelIdentity`，`case !ok:` 分支（`:104-116`）：删除 `AdoptLegacyFaces` 调用，改为 `SaveFaceModelState{State: store.FaceModelUnknown, Note: "旧特征来源未知，未参与匹配"}` + `SetFaceModelFingerprint(name, id.SHA256)`。旧行保持 `model_fp=''`，被 `KnownFaces` 自然排除，`FacesQuarantined` 如实显示。同时修正 `internal/store/face_model_state.go:84-88` 与 `:87-88` 的注释（声称的披露不存在）。`AdoptLegacyFaces` 可保留为显式的运维入口，但不再由启动路径调用。
2. **指纹未知时不再拉入已知指纹的行** —— `internal/store/persons.go` `KnownFaces`（`:247`）：`AND (? = '' OR f.model_fp = ?)` → `AND f.model_fp = ?`。语义变为「只和同一指纹比」，`fp=''` 时只匹配 `model_fp=''` 的行。代价：文件不可哈希的那次运行看不到已盖章的库；这是正确的降级方向。
3. **候选入库必须重新 embed** —— `internal/runtime/face_calib.go` `EnrollFromCandidate`（`:42`）：去掉 `len(vec) == eng.Dim()` 的复用分支，一律从 `thumb` 重新检测并 embed。这条直接消除「外来向量被盖上当前指纹」的路径（第 5 节）。
4. **让隔离行可重建** —— `internal/store/persons.go` `FacesWithOtherModel`（`:289`）与 `CountFacesWithOtherModel`（`:271`）：条件改为 `model <> ? OR model_fp <> ?`（第二个参数传当前指纹）。`face_rebuild.go:38` 与 `face.go:1256-1257` 自动受益，`FacesStale` 与 `FacesQuarantined` 不再互相矛盾。
5. **给候选补来源列** —— `internal/store/schema.sql:193-204` 增 `model_fp`，`internal/store/store.go:204-208` 的迁移列表增一行 `ALTER`，`internal/store/face_candidates.go` 的 `FaceCandidate` / `InsertFaceCandidate` 写入当前指纹，`internal/runtime/face_store.go:96` 与 `:137` 的守卫从「维度相同」改为「指纹相同」。这是本轮唯一需要改表结构的项；不改则第 5 节的候选侧跨空间比较仍在。
6. **哈希与加载对齐** —— `internal/face/engine.go` `New`（`:128-137`）：在 `newRecognizer` 前后各调用一次 `identityFor`，两次 `SHA256` 不一致则返回错误（模型文件在加载过程中被替换）。或在 `internal/face/identity.go` `identityFor`（`:53-73`）里用同一个 `*os.File` 完成 stat + hash，消除 `:55` 与 `:62` 之间的第二次打开。窗口很窄，优先级低于 1–4。
7. **把预处理纳入身份** —— `internal/face/identity.go` `identityFor`：在 `SHA256` 后追加一个 `prepVersion` 常量（由 `internal/face/geometry.go:34-40` 的模板与 `internal/face/engine.go:292-301` 的归一化/输入形状决定），拼进 `faces.model_fp` 的取值。没有它，第 8 节确认的「同权重不同预处理」永远检测不到。这是防御性改动，可与 1–2 一起做。
