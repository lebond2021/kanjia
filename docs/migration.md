# 迁移：从 micam + go2rtc + Frigate 切到 kanjia

目标：同一台飞牛（192.168.50.20）上，把「micam 录像 + go2rtc 取流 + Frigate 检测」三件套换成单个 `kanjiad`。
迁移期间两套可以并存（micam 走 MIoT 库、go2rtc 走 CS2，互不占同一会话槽位），所以可以**先并行验证，再拆旧**。

## 0. 迁移前留底

```bash
# 配置与数据库
sudo cp /vol5/1000/camstack/docker-compose.yml /vol5/1000/camstack/docker-compose.yml.bak
sudo cp /vol5/1000/camstack/frigate/config/config.yml /vol5/1000/camstack/frigate/config/config.yml.bak
sudo cp /vol3/@appconf/micam/config.json /vol3/@appconf/micam/config.json.bak

# kanjia 自己的库
sqlite3 /vol5/1000/kanjia/data/kanjia.db ".backup '/vol5/1000/kanjia/data/kanjia.db.bak-$(date +%Y%m%d-%H%M%S)'"
```

记下当前占用：`docker ps --format '{{.Names}}\t{{.Status}}'`、`systemctl list-timers | head`、`sudo crontab -l`。

## 1. 装 kanjia 并接一台机（不动旧栈）

```bash
sudo ./deploy/install.sh --binary dist/kanjiad-linux-amd64 --dir /vol5/1000/kanjia \
  --miloco-lib /vol3/@appdata/micam/lib/libmiot_camera_lite.so \
  --ort-lib /vol3/@appdata/micam/ai-py/onnxruntime/capi/libonnxruntime.so.1.32.0 \
  --model /vol3/@appdata/micam/models/yolov11n.onnx
```

推 token（从 micam 侧车命令行取，避免重新登录小米账号）：

```bash
TOKEN=$(sudo tr '\0' ' ' </proc/$(pgrep -f miot_camera.py | head -1)/cmdline | sed -n 's/.*--token \([^ ]*\).*/\1/p')
curl -s -X POST http://127.0.0.1:8600/api/system/xiaomi -H "Authorization: Bearer $T" \
  -H 'Content-Type: application/json' -d "{\"token\":\"$TOKEN\"}"
```

先只加 indoor（单摄，风险最低）：

```bash
curl -s -X POST http://127.0.0.1:8600/api/cameras -H "Authorization: Bearer $T" \
  -H 'Content-Type: application/json' \
  -d '{"name":"indoor","did":"1036357973","model":"chuangmi.camera.039a01","host":"192.168.50.18","channels":1}'
```

验收（3 分钟内）：

```bash
curl -s http://127.0.0.1:8600/api/system/info -H "Authorization: Bearer $T" | jq '.live'
# running=true、frames 递增、drops=0
```

再补 yard（双摄，一条会话两路）：

```bash
curl -s -X POST http://127.0.0.1:8600/api/cameras -H "Authorization: Bearer $T" \
  -H 'Content-Type: application/json' \
  -d '{"name":"yard","did":"1066217603","model":"isa.camera.hlmax","host":"192.168.50.14","channels":2}'
```

此时 `/api/system/info` 的 `counts.lenses` 应为 3，`live` 里 yard 的 `lenses` 显示 `#1/#2`。

## 2. 并行跑一天，比对

| 指标 | 旧栈 | 新栈怎么看 |
|---|---|---|
| 码率 | Frigate 18.5 GB/天 | `GET /api/recordings/stats` 的 `bytes` 按天算 |
| 段可播 | Frigate UI | `GET /media/{id}?t=` 或 UI 回放页 |
| 事件 | Frigate alerts | `GET /api/events?limit=5`，看 `has_person`、`detections` |
| CPU | `docker stats frigate` | `top -p $(pgrep kanjiad)` |

已知预期差异：

- kanjia 录的是**相机原码流**（HEVC 2560×1440，≈650 kbps/镜头），不重编码，所以同画质下体积略高于 Frigate 的 H.264 转码流；
- 事件合并窗口 15–20 秒，同一目标持续停留只产生一条事件行（`events` 计数是命中次数）；
- 浏览器播 HEVC 依赖客户端（Safari/Edge 硬解可以；Chrome 可能只有声音），此时用 HLS 页或下载段播放。

## 3. 拆旧栈

顺序很重要：先停 Frigate（它吃 CPU 和 iGPU），再停 go2rtc，最后停 micam 录像。

```bash
cd /vol5/1000/camstack
sudo docker compose stop frigate          # 释放 iGPU 与 27% CPU
sudo docker compose stop go2rtc           # 释放 CS2 会话（CW500 只接受一路）

# micam：停侧车（否则它还在写 /vol5/1000/Mi camera/micam）
sudo pkill -f miot_camera.py || true
# 顺手把 micam 的录像开关关掉，避免升级后又被拉起
sudo python3 - <<'PY'
import json,pathlib
p=pathlib.Path('/vol3/@appconf/micam/config.json'); c=json.loads(p.read_text())
c.setdefault('record',{})['enabled']=False
p.write_text(json.dumps(c,indent=2,ensure_ascii=False))
print('micam record.enabled = False')
PY
```

停掉 token 守护 cron（它守的是 go2rtc 的 token，已无意义）：

```bash
sudo crontab -l | grep -v token_guard.py | sudo crontab -
```

保留 `docker-compose.yml` 与 Frigate 配置备份，**不要立刻删录像**。

## 4. 保留策略

kanjia 默认 `retain_days: 10`、`water_percent: 85`、`min_free_gb: 20`：

- 每天按 `retain_days` 删过期段；
- 卷用量超过 85% 或剩余低于 20 GB 时，每轮删 20 条最旧段，直到回落；
- 事件缩略图/切片按 `event_retain_days`（默认 30 天）清理。

按两机三镜 ≈21 GB/天，10 天 ≈210 GB，`/vol5` 932 GB 余量充足。

## 5. 回滚

任何一步不满意都能退回去，因为旧栈只是 `stop`：

```bash
cd /vol5/1000/camstack
sudo docker compose start go2rtc frigate
sudo systemctl stop kanjia && sudo systemctl disable kanjia

# 恢复 micam 录像
sudo python3 - <<'PY'
import json,pathlib
p=pathlib.Path('/vol3/@appconf/micam/config.json'); c=json.loads(p.read_text())
c.setdefault('record',{})['enabled']=True
p.write_text(json.dumps(c,indent=2,ensure_ascii=False))
PY
sudo /vol3/@appcenter/micam/bin/micamd restart || sudo systemctl restart micam

# 恢复 token 守护
(sudo crontab -l; echo '*/5 * * * * /usr/bin/python3 /vol5/1000/camstack/token_guard.py') | sudo crontab -
```

回滚只影响「谁在录像」，不影响任何相机固件状态；kanjia 停止时会话自动释放（`TimeoutStopSec=20`，超时也会强退且不 `dlclose`，段是 crash-safe fMP4）。

## 6. 迁移后检查清单

- [ ] `systemctl is-enabled kanjia` = enabled，`is-active` = active
- [ ] `GET /api/system/info`：`counts.cameras=2`、`lenses=3`、`live[].running=true`、`drops=0`
- [ ] 三个镜头各有新段：`find /vol5/1000/kanjia/data/recordings -name '*.mp4' -newermt '-20 min' | wc -l` ≥ 3
- [ ] 任取一段 `ffprobe` 能解、`keyframes > 0`
- [ ] 事件页能看到最近一条 motion/person，缩略图有框
- [ ] `GET /api/events/{id}/clip` 返回 mp4（切片在段关闭后生成，最多等一个段长）
- [ ] MQTT（若启用）`mosquitto_sub -t 'kanjia/#'` 能看到 `status=online`、`camera/<id>/lenses`
- [ ] Home Assistant 里出现 `kanjia_<id>` 设备与 4 个 binary_sensor
- [ ] 拔网线 30 秒再插回：日志出现 `camera status 1 → 2 → 4`，无需人工干预
- [ ] `journalctl -u kanjia --since -1h | grep -c 'level=ERROR'` = 0
