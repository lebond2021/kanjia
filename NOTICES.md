# Third-party notices / 第三方声明

本项目（kanjia）以 MIT 许可发布。下列组件与资料被使用或参考，按各自条款归属原作者。

## 代码依赖（随二进制分发）

| 组件 | 许可 | 用法 |
|---|---|---|
| [AlexxIT/go2rtc](https://github.com/AlexxIT/go2rtc) `pkg/*` | MIT | 复用 RTSP 服务端/客户端、MP4/fMP4 封装原语、H.264/H.265/Opus/AAC 码流工具、MQTT 与 Home Assistant 客户端、小米 legacy/MISS 取流（纯 Go 回退路径） |
| [modernc.org/sqlite](https://gitlab.com/cznic/sqlite) | BSD-3-Clause | 纯 Go SQLite 驱动 |
| [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto) | BSD-3-Clause | argon2id 口令散列 |
| [gopkg.in/yaml.v3](https://gopkg.in/yaml.v3) | Apache-2.0 / MIT | 配置解析 |
| [yalue/onnxruntime_go](https://github.com/yalue/onnxruntime_go) | MIT | ONNX Runtime 的 cgo 绑定（AI 推理） |
| [eclipse/paho.mqtt.golang](https://github.com/eclipse/paho.mqtt.golang) | EPL-2.0 / EDL-1.0 | MQTT 客户端 |
| [Microsoft ONNX Runtime](https://github.com/microsoft/onnxruntime)（`libonnxruntime.so`） | MIT | 推理运行时；由使用者自行获取，见下 |
| [mpegts.js](https://github.com/xqq/mpegts.js)（若前端采用） | Apache-2.0 | 浏览器 MPEG-TS 播放回退 |

完整依赖树以 `go.mod` / `go.sum` 与前端 `package.json` 为准；构建产物内 `kanjiad -version` 可打印本表摘要。

## 未随包分发、由使用者自行获取

**小米 Miloco 摄像头库 `libmiot_camera_lite.so`**

- 版权归小米科技，适用 *Xiaomi Miloco License Agreement*（非 OSI 许可，禁止随第三方产品再分发）。
- 本项目**不包含、不打包、不镜像**该文件。运行时由使用者自行放置，或执行 `scripts/fetch_miloco_lib.sh` 从官方发布渠道拉取到本地。
- 本项目仅提供自研的 cgo 动态绑定（`internal/miotlib`）与自有协议/媒体实现，未复制小米 SDK 源码。
- 缺失该文件时程序仍可启动（Web UI、历史回放、事件可用），但不会建立摄像头会话；纯 Go 的 MISS 取流回退尚未实现（`go2rtc/pkg/xiaomi` 已在依赖里，接线属后续里程碑）。

**AI 模型文件（`models/*.onnx`、`lib/libonnxruntime.so`）**

仓库与发布资产都**不包含**任何 `.onnx` 模型（`.gitignore` 里的 `models/*.onnx`、`lib/*.so` 即为此约定），模型由使用者自行放置到 `models/` 目录。因此模型本身的许可**不随本项目分发**，但使用者仍需自行遵守：

| 模型 | 来源 | 许可要点 |
|---|---|---|
| `yolo11n.onnx` / `yolov8n.onnx`（检测） | Ultralytics YOLO 系列导出 | Ultralytics 的代码与模型默认按 AGPL-3.0 发布，商用或闭源分发需另行取得其商业许可。模型由使用者自行获取，本项目不分发 |
| `yunet.onnx`（找脸）、`sface.onnx`（128 维特征） | OpenCV Zoo | 每个模型在 OpenCV Zoo 中各自附带许可声明，以该目录下的声明为准 |
| `buffalo_l` 内的 `det_10g.onnx` / `w600k_r50.onnx`（SCRFD + ArcFace R50） | InsightFace 官方模型包 | **代码与权重的许可不同**：InsightFace 仓库代码为 MIT，官方预训练权重声明为仅限非商业研究用途。将权重用于商业产品需另行获得授权 |

工程上要注意的是：**"InsightFace 是 MIT" 只对代码成立，不对权重成立**。本项目只调用 ONNX 文件、不重新分发权重，所以仓库本身不构成对权重的再分发；一旦有人把 `buffalo_l` 打进镜像或发布包，那一步就需要自行取得授权。

`libonnxruntime.so` 属于 Microsoft ONNX Runtime（MIT），同样由使用者自行获取。

## 仅参考设计、未复制代码的项目

以下项目与本项目**没有代码继承关系**（`git log` 与本仓库文件可证），仅在架构决策上参考了公开文档与公开源码中的设计思路：

| 项目 | 许可 | 参考内容 |
|---|---|---|
| [zsunny6658/ai-nvr](https://github.com/zsunny6658/ai-nvr)（基于 IndSvr/i-nvr） | GPL-2.0 | 单上游引用计数、GOP 缓存与代际重置、IDR 对齐分段、水位清理、运动检测阈值、事件与通知语义、不透明会话 token |
| [AmigaMeow/micam](https://github.com/AmigaMeow/micam) | AGPL-3.0 | 小米云签名流程、二次验证流程、扫码授权链路、多通道注册时 `channel_count+1` 终止符、残留分段封装 |
| FnDepot `miNVR` 1.7.1（闭源分发包） | 商业许可 | 仅通过公开可观察行为与包内声明分析工程取舍：一次解码喂多消费者、NAL 环事件切片、VAAPI/QSV 选型、fMP4 播放盒子解析、存储目录候选与水位、NAS 网关集成形态 |

若将来需要引入上述项目中的**代码**，必须先完成许可兼容性评估；GPL-2.0 与 AGPL-3.0 双向不兼容，二者与本项目的 MIT 组合分发亦有义务差异。

## 商标

小米、米家、Xiaomi、MIoT 等为其权利人商标。本项目为非官方第三方软件，与小米科技无隶属或背书关系。
