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
