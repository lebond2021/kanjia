# 安装

kanjia 是单二进制：一个 `kanjiad` + 一份 `config.yaml` + 两个运行时库 + 一个模型。没有 Python、没有 Node、没有数据库服务。

## 前置条件

| 依赖 | 说明 |
|---|---|
| Linux x86_64 | 开发与验证环境为 fnOS（Debian 12，内核 6.18） |
| `ffmpeg` | 用于 HLS/直播封装、解码取帧、事件切片。Debian 上 `apt install ffmpeg`；fnOS 自带 8.1 |
| `libmiot_camera_lite.so` | 小米闭源库，BYOB（见下） |
| `libonnxruntime.so` | ORT 1.32.x；可从任意带 ORT 的 Python 环境复制 |
| `yolo11n.onnx` / `yolov8n.onnx` | 80 类 COCO 检测模型，约 10–12 MB |

## 一键安装

```bash
sudo ./deploy/install.sh \
  --binary dist/kanjiad-linux-amd64 \
  --dir /vol5/1000/kanjia \
  --miloco-lib /path/to/libmiot_camera_lite.so \
  --ort-lib /path/to/libonnxruntime.so \
  --model /path/to/yolo11n.onnx
```

脚本做的事（可重复执行，升级即重跑）：

1. 建目录 `bin/ data/ lib/ models/ logs/`，安装二进制 0755；
2. 复制三个可选运行时文件（不传则跳过，保留已有文件）；
3. 只在 `config.yaml` 不存在时写默认配置（0600），已存在则原样保留；
4. 写 `/etc/systemd/system/kanjia.service`（`Restart=on-failure`、`LimitNOFILE=65536`、`Nice=-5`、`TimeoutStopSec=20`），`enable` + `restart`；
5. 轮询 `/api/health`，首次启动时打印 `initial-admin.txt` 里的初始口令。

只想装文件不装服务：加 `--no-service`。

## BYOB：小米摄像头库

`libmiot_camera_lite.so` 版权属小米，适用 *Xiaomi Miloco License Agreement*，**仓库与安装包都不含**。

合法来源：

- 已装 `micam` 的机器：`/vol3/@appdata/micam/lib/libmiot_camera_lite.so`（8.6 MB，已 strip）
- 已装 `miNVR` 的机器：`/vol3/@appcenter/minvr/minvr/.venv/lib/python3.12/site-packages/miloco_sdk/libs/linux/x86_64/libmiot_camera_lite.so`（9.9 MB，带调试符号）
- 上游 `XiaoMi/xiaomi-miloco` 或社区封装 `dairoot/miloco-sdk` 的 `libs/linux/x86_64/`

放置后启动日志应出现：

```
msg="MIoT library loaded" version=v0.1.7 path=/vol5/1000/kanjia/lib/libmiot_camera_lite.so
```

库缺失时进程照常启动（Web UI、历史回放、事件都能用），但不会建立摄像头会话，日志会 Warn。

## 首次登录与相机

1. 浏览器打开 `http://<host>:8600/`，用 `initial-admin.txt` 里的口令登录，按提示改密（≥10 位），删掉该文件。
2. 推 MIoT access token（程序用它向小米云申请设备凭据）：

   ```bash
   curl -s -X POST http://<host>:8600/api/system/xiaomi \
     -H "Authorization: Bearer <token>" -H 'Content-Type: application/json' \
     -d '{"token":"<MIoT access_token>"}'
   ```

   token 来源：已登录的 `micam`（`miot_camera.py` 进程命令行里带 `--token`）或 miloco OAuth 流程。
3. 添加相机（UI 或 API）：

   ```bash
   curl -s -X POST http://<host>:8600/api/cameras \
     -H "Authorization: Bearer <token>" -H 'Content-Type: application/json' \
     -d '{"name":"indoor","did":"1036357973","model":"chuangmi.camera.039a01","host":"192.168.50.18","channels":1}'
   ```

   `channels: 2` 用于双摄机型（`isa.camera.hlmax`、`xiaomi.camera.082ac1`、`chuangmi.camera.068ac1/111ac1/72ac1`、`mxiang.camera.c500ch`、`isa.camera.cw501d`）。
4. 30 秒内 `GET /api/system/info` 的 `live` 应显示 `running: true`、`frames` 递增；5 分钟后 `GET /api/recordings` 出现段。

## 目录与权限

默认数据目录 `/vol5/1000/kanjia`，root 运行。fnOS 的 fuse 卷会显示 `d---------` 权限，属正常现象；若要降权运行，需先确认 `recordings/`、`data/`、`cache/` 对该用户可写。

## 升级与回滚

```bash
# 升级：重跑 install.sh（保留配置与数据）
sudo ./deploy/install.sh --binary dist/kanjiad-linux-amd64

# 回滚：旧二进制仍在？直接换回
sudo install -m 0755 kanjiad.prev /vol5/1000/kanjia/bin/kanjiad && sudo systemctl restart kanjia
```

数据库 schema 只做增量迁移，旧版本读新库会失败——回滚二进制时若跨过 schema 变更，需同时回滚 `data/kanjia.db`（升级前 `sqlite3 kanjia.db ".backup kanjia.db.bak"` 留一份）。
