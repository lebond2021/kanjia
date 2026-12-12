# UI/UX ROUND 18 — 相机页语义、交互状态与截图可信度

- 生产版本：BEFORE v0.36.19（`2d76fba`）/ AFTER v0.36.20（`278c92e`）
- 采集：本机真实 Chrome，既有管理员账号，生产实例；LAB 仅用于缺陷复现，单独标注
- 截图包：`runs/r18/KANJIA-UI-ROUND-18-v0.36.20.zip`（BEFORE + AFTER + 交互状态 + LAB + 对比图 + 索引 + SHA256SUMS）

## 一、本轮判断的三件事

1. **相机页不是「排版不好看」，是同一路镜头说了两个相反的结论。** 摘要「1 路在录像」与标签「等待画面」并列时，操作员会以为录像坏了。这类矛盾比缺一个功能更贵：它让人不再相信页面上的任何数字。
2. **截图可信度是产品能力的一部分。** 上一轮的脱敏没有生效（伪元素不会在 `<video>` 内渲染），交付包里是真实画面。这一轮把脱敏从「加个 CSS」改成「画完再盖 + 采样校验」，并且每张图记录遮罩矩形数与校验结果。
3. **被一个真实缺陷卡住时，不要用「LAB 环境限制」糊过去。** 视频-only RTSP 源出不了画面（KJ-R18-001），四项验收因此做不了；本轮把它们记成 BLOCKED 并写明原因，而不是换一个「看起来能跑」的场景凑数据。

## 二、相机管理：从巨卡到一屏看完（延续 KJ-UI-R17-001）

| 维度 | R16（巨卡） | R17（紧凑行） | R18（本轮） |
|---|---|---|---|
| 桌面 | 单镜头设备占满整行，右侧大片空白 | 行式布局，缩略图 72×54 | 行式不变，**摘要改为「N 路已开启录像（M 路正在写入）」** |
| 手机 390 | 长页 3,579 px | 折叠 844 px（一屏） | 折叠仍 844 px，行高 122 px，`overflow_px=0` |
| 录像状态 | 摘要按开关、标签按新鲜度，互相矛盾 | 同样矛盾 | 统一为「有没有真的写下去」，并区分 已停用/未开录像/状态未知/已开启·未写入/正在写入/停写 |
| 详情 | 全部平铺 | 按需展开（`.cam-detail`） | 展开后才出现镜头开关与诊断，折叠时不可见（`visible_lens_switch: false`） |

保留的能力：启用/停用、编辑、删除（危险动作仍需确认）、查看（展开并滚动到该设备）、镜头级 录像/检测/画质/码流、RTSP 复制、缩略图预览弹窗。

## 三、这一轮真正新增/变化的入口

| 入口 | 位置 | 用户路径 | 证据 |
|---|---|---|---|
| 相机摘要新文案 | 相机页顶部 | 打开相机页即见 | `production/after/desktop/cameras.png`、`mobile/cameras.png` |
| 镜头状态词表 | 每个镜头 chip | 同上 | 同上 |
| 状态未知 | 健康接口失败时 | 同上（异常态） | LAB 断开健康接口时截取 |
| 播放模式切换 | 回放页 / 多镜头页 | 回放 ⇄ 多镜头，日期随之携带 | `interaction-states/mobile-playback-multi.png`、`#/sync?day=` |
| 实时诊断开关 | 实时页工具栏「诊断」 | 默认关闭，点开才显示尺寸/字节/丢帧 | `desktop/live-diag.png`、`mobile/live.png` |

## 四、手机端与窄屏（390 / 320）

- 390：相机页折叠 844 px（= 一屏），行高 122 px，`overflow_px=0`；展开后 1,107 px。
- 320：总览/设置/回放/相机四页 `overflow_px` 见索引；回放窄屏溢出在 R14 已修，本轮无回归。
- 底部五个 tab 仍在，多镜头从回放页一次点击可达（不再需要进「更多」）。

## 五、一致性检查

- 状态词表：`正在写入` / `已开启·未写入` / `停写` 与总览页「录像健康」表用词一致；`状态未知` 只出现在健康接口失败时。
- 危险动作：删除仍在二次确认内；启用/停用是即时生效但可逆，不弹确认。
- 深链：`#/playback?day=`、`#/sync?day=` 双向可用，浏览器前进/后退正常。

## 六、没做到 / 未验证

| 项 | 状态 | 说明 |
|---|---|---|
| 相机增删改在 LAB 的完整回归 | NOT_RUN | 时间被 KJ-R18-001 占用 |
| 回放跨零点（12/12 选中 vs OSD 12/11 23:59:09） | NOT_RUN | 需要构造跨零点分段，本轮未做 |
| 键盘/读屏/axe | NOT_RUN | 同上 |
| 更多菜单在 320 宽度下的命中测试 | 部分 | 有截图，未做 `elementFromPoint` 断言 |

## 七、截图包内容

```
KANJIA-UI-ROUND-18-v0.36.20.zip
├── README.md
├── screenshot-index.json          # 每张图的版本/commit/时间/DPR/尺寸/溢出/遮罩校验/问题 ID
├── SHA256SUMS.txt
├── production/
│   ├── before/{desktop,tablet,mobile,narrow,interaction-states}/
│   └── after/{desktop,tablet,mobile,narrow,interaction-states}/
├── before-after/                  # 同页对照合成图（derived_from + generated_at）
├── laboratory/                    # LAB 缺陷复现（KJ-R18-001），明确标 LAB
└── contact-sheets/                # 每类一张缩略总览（derived）
```

索引字段（逐张）：`path/source/version/commit/captured_at/timezone/viewport/dpr/image_w/image_h/scroll_w/scroll_h/overflow_px/type/state/issue_ids/assertions/masked_rects/masked_px/masked_label_px/mask_verify/bytes/sha256`。
尺寸从 PNG 读，DPR 从浏览器读，遮罩结果来自像素采样，不是手填 0。

## 八、下一轮 UI 顺序

1. 先修 KJ-R18-001（无画面 = 所有实时相关 UI 状态都无法验收）。
2. 修好后立刻补：实时首帧/缓冲/重连/恢复四态的真实截图 + 恢复耗时；导出取消的浏览器证据。
3. 再做回放跨零点与 320 宽度命中测试，然后才是无障碍扫描。
