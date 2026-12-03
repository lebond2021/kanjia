# 用 Docker Compose 部署

同一份数据目录既能被 systemd 起，也能被容器起 —— 两种方式可以来回切换，录像和
数据库不用搬。

## 为什么这样挂载

镜像里**只有二进制和 ffmpeg**（约 571 MB，其中 ffmpeg 占大头）。`data/`（录像 +
SQLite）、`models/`（ONNX）、`lib/`（miotlib、onnxruntime）都留在磁盘上，容器启动
时把整个安装目录**按原绝对路径**挂回去：

```
-v /vol5/1000/kanjia:/vol5/1000/kanjia
```

因为 `config.yaml` 里的 `data_dir`、`storage.recordings_dir`、`xiaomi.lib_dir`、
`face.model_path` 全是绝对路径，这样挂载之后**一个路径都不用改**。同时所有写入
（录像、WAL、缩略图）都落在真实文件系统上，不会写进 overlay 层 —— SQLite 的 WAL
放在 overlayfs 上会明显变慢，这是容器化这个项目最容易踩的坑。

## 关键参数

| 参数 | 为什么 |
|---|---|
| `network_mode: host` | 小米摄像头是局域网 UDP 发现 + TCP 直连，8600 还兼着实时预览；bridge 网络会丢发现、多一层 NAT |
| `devices: /dev/dri` | VAAPI/QuickSync 硬解硬编三路 1080p |
| `cap_add: SYS_NICE` | 进程要 `Nice=-5`（原来写在 systemd unit 里），容器默认 nice 0 |
| `ulimits: nofile 65536` | 录像时大量文件句柄，和原 unit 一致 |
| 不设内存上限 | memcg 会把 73 GB 目录的 page cache 算进去，硬上限会在 4×4 Mbps 写入时触发回收 |
| `logging` 20m×5 | 容器日志走 json-file，加轮转免得撑爆系统盘 |

`docker/entrypoint.sh` 负责把 `nice -5`、`ionice -c2 -n4` 套上去（缺 capability
时自动降级），然后 `exec` 守护进程，PID 1 就是它，信号能正常直达。

## 硬件编码要额外装驱动

`devices: /dev/dri` 只把设备节点交进来，**驱动要装在镜像里**。Debian 的 `ffmpeg`
包只依赖 `libva2`（加载器），不带任何厂商驱动；裸机之所以能用，是因为宿主机装了
`intel-media-va-driver`。容器里缺这一层时，VAAPI 探测会报：

```
Failed to initialise VAAPI connection: -1 (unknown libva error)
Device creation failed: -5
```

所以 `Dockerfile` 里显式装了 `intel-media-va-driver`（iHD，Gen9 及以上）、
`i965-va-driver`（老核显）和 `vainfo`（排查用），并设 `LIBVA_DRIVER_NAME=iHD`。
自检：

```bash
docker exec kanjia vainfo | grep -E 'driver name|H264.*EncSlice'
docker exec kanjia ffmpeg -hide_banner -vaapi_device /dev/dri/renderD128 \
  -f lavfi -i testsrc=d=1:s=1280x720 -vf 'format=nv12|vaapi,hwupload' -c:v h264_vaapi -f null -
```

注意 bookworm 里没有 `libva-utils` 这个包名，提供 `vainfo` 的包就叫 `vainfo`。

## 切换到容器

```bash
# 1) 装文件（仓库里的 deploy/docker → 机器的安装目录）
scp deploy/docker/{Dockerfile,docker-compose.yml,.dockerignore,entrypoint.sh} \
    user@nas:/vol5/1000/kanjia/docker/

# 2) 停掉 systemd 版本（留着 unit，随时能回滚）
sudo systemctl disable --now kanjia

# 3) 构建并启动
cd /vol5/1000/kanjia/docker && docker compose up -d --build

# 4) 验证
docker compose ps                       # 应为 healthy
curl -s localhost:8600/api/health       # {"ok":true,...}
docker exec kanjia cat /proc/1/stat | awk '{print "nice=" $19}'   # nice=-5
```

升级只需要换 `bin/kanjiad` 再 `docker compose up -d --build`，数据不受影响。

仓库里有一条命令做完这件事（上传二进制 → 同步 compose 文件 → 重新构建 → 重启 →
等健康检查 → 打印版本和日志尾）：

```powershell
.\scripts\build.ps1                                        # 产出 dist/kanjiad-linux-amd64
py -3 .\scripts\deploy.py --password <ssh密码> --docker      # 镜像 tag 默认 latest
py -3 .\scripts\deploy.py --password <ssh密码> --docker --tag v0.1.8   # 想留版本 tag 时
py -3 .\scripts\deploy.py --password <ssh密码> --docker --restart      # 二进制没变也要重启容器
```

它会把 `.dockerignore` 装到**安装根目录**（`/vol5/1000/kanjia/.dockerignore`）：构建
上下文是 `..`，而 Docker 只读上下文根目录下的 ignore 文件，放在 `docker/` 里不生效，
构建就会把 73 GB 录像打包进去。

## 回滚

```bash
cd /vol5/1000/kanjia/docker && docker compose down
sudo systemctl enable --now kanjia
```

## 实测开销

同一台机器（12 核 / 15 GB，fnOS Debian 12，三路 1080p 解码 + AI）：

| 指标 | 裸机 systemd | Docker Compose |
|---|---|---|
| CPU（含 3 个 ffmpeg） | 约 96–100%（约 1 核） | 103.7%（90 秒 cgroup 实测，约 1 核） |
| `kanjiad` RSS | 352 MB | 245–304 MB |
| ffmpeg RSS 合计 | 约 855 MB | 859–902 MB |
| `/api/preview`（本机回环） | 16.0 ms | 16.3 ms（best） |
| `/api/events?limit=50` | 8.2 ms | 8.3 ms（best） |

差异在测量噪声内。容器不额外消耗 CPU：没有用户态代理进程，网络是 host，磁盘是
bind mount，硬件加速直通。

## 注意

- Docker 服务必须在存储卷挂载之后启动，否则 bind mount 会失败。fnOS 的
  `docker.service` 在卷就绪后启动，正常开机不会出问题；如果是自己排的 systemd
  顺序，要显式 `RequiresMountsFor=/vol5/1000`。
- 在飞牛的应用中心里看不到这个容器（它不是 fpk），但 Docker 管理工具里能看到
  `kanjia`，日志、重启、停止都在那儿操作。
- `restart: unless-stopped` 意味着手动 `docker stop` 之后重启机器不会自己起来；
  想让它永远跟着 Docker 走，用 `restart: always`。
- 2xx 的 HTTP 访问日志是 debug 级，容器日志里默认只有启动、告警和 5xx。要临时看
  请求，`docker compose exec kanjia` 改不了配置，得改 `config.yaml` 的 `log.level`
  再重启。
