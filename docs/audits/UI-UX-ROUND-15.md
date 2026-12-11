# Round 15 UI/UX 审计

- 版本：v0.36.15（`73c4dec`），生产 2026-12-11 20:41:55 CST 部署
- 截图：`runs/r15/KANJIA-UI-ROUND-15-v0.36.15.zip`（35 137 601 B，sha256 `e1b8fd0321609c65dda97a01d5d31b0dfeafa27be4521ce55c179d40552e7532`）
- 依据：生产 BEFORE（v0.36.14，39 张）与 AFTER（v0.36.15，39 张）同页同视口，加 3 张生产交互状态

## 一、本轮的判断

界面问题这一轮只改四处，原因不是“看着不顺眼”，而是三处**在真实使用路径上说了假话或挡住了路**：

1. **概览页在手机上把“录没录像”藏起来了**。390 px 下 5 列表格横向滚动，第一屏只能看到镜头名与连接状态，录像状态要滑屏；用户打开手机最想知道的就是“在不在录”。
2. **后台播放胶囊压在内容上**。它是 `position:fixed` 的页面底部条，压住播放器控件、事件列表与相机卡片。给页面加 padding 治不了对 viewport 定位的元素——这是上一轮遗留的错误修法。
3. **320 px 整页横移 10 px**。`.top-right` 右边缘到 330，页面在窄屏上左右晃。
4. **预览把“还没出画面”说成“没有画面”**。重启后的空窗期在设置页显示 404，控制台跟着报错。

## 二、页面结构变化

| 页面 | BEFORE（v0.36.14） | AFTER（v0.36.15） | 动作 |
| --- | --- | --- | --- |
| 概览（手机） | 5 列表格，横向滚动，录像列在屏外 | 每路两行卡片：名称/摄像头；连接 + 录像；24 小时事件列隐藏 | SIMPLIFY |
| 顶栏 | 底部固定胶囊，压住内容 | 胶囊在顶栏 `#pillHost`，随顶栏布局 | RELOCATE |
| 顶栏（≤400 px） | 品牌与右侧信息同行，整页横移 | 两行，页面不再横移 | SIMPLIFY |
| 设置 → 运动检测预览 | 失败即显示“没有画面” | 425 后 1.2 秒重试两次，仍失败才提示 | ADD（重试） |

## 三、元素级改动

新增：
- `#pillHost`（顶栏内的胶囊容器）
- 设置页预览的两次重试与 `preview_not_ready` 提示

移除：
- `body.has-pill` 及其页面 padding
- 胶囊的 `position:fixed` / `backdrop-filter` / 阴影

合并 / 收拢：
- 手机端镜头健康表的 5 列合并为 2 行 4 个信息点（24 小时事件列在手机上不显示，仍在平板/桌面显示）

未动（有意保留）：
- 桌面端镜头健康表仍是表格，列多但一屏能看全
- 事件页的筛选与密度条
- 播放页控制条的“更多”收纳（Round 13 已做）

## 四、移动端实测

| 项 | 390×844 | 320×720 |
| --- | --- | --- |
| 整页横向溢出（8 个路由） | 0 px | 0 px（修复前 playback/cameras/sync/settings 各 10 px） |
| 胶囊位置 | `#pillHost`，y=8 | 同左 |
| 胶囊与导航重叠 | 0 px² | 0 px² |
| `elementFromPoint` 命中胶囊中心 | `pill` | `pill` |
| 底部可见标签 | 5 | 5 |
| 镜头健康行 | 2 行 × 2 枚胶囊 | 同左 |

证据：`runs/r15/phone-check.json`、`runs/r15/overflow320.json` 与 `-after.json`。

## 五、一致性

- 颜色与间距只用 `tokens.css` / `app.css` 变量；本轮没有引入新的硬编码色值。
- 状态词沿用既有词表：连接用「在线 / 离线 / 上游卡住 / 重连 N」，录像用「录像中 / 等待关键帧 / 未写入 / 不录像 / 未知」。
- 图标按钮仍都有可访问名称（Round 12 的检查结果未回退）。

## 六、没有解决、留给下一轮

| 项 | 现状 | 建议 |
| --- | --- | --- |
| 事件页手机详情 | 卡片信息密度高，展开后要滚很久 | 详情改为抽屉，保留筛选条吸顶 |
| 多镜头页与概览重复 | 两页都能看多路画面 | 合并入口，概览只留状态与最近事件 |
| 相机详情与云台 | 无生产截图（需额外凭据） | 下一轮补截图并做一次可用性检查 |
| 无障碍自动化 | 只做人工核对 | 引入 axe 跑主要页面，把违例数纳入门禁 |

## 七、截图清单

```
production/before/desktop|tablet|mobile|narrow   39 张（v0.36.14）
production/after/desktop|tablet|mobile|narrow    39 张（v0.36.15）
before-after/<页面>.png                          39 张左右对照
interaction-states/desktop/playback-export-dialog.png
interaction-states/mobile/more-sheet.png
interaction-states/mobile/playback-more-row.png
derived/after-desktop.png / after-mobile.png / after-narrow.png / before-after.png
```

脱敏：画面与缩略图高斯模糊；DOM 文本里的内网地址、`rtsp://`、28 位以上不透明串、邮箱整段模糊；输入框有值时模糊。未脱敏：页面结构、按钮文案、状态词、计数、时间。
