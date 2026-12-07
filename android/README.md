# 看家 Android 客户端

只读的直播客户端：打开 → 找服务端 → 登录 → 四宫格。手机和安卓 TV 用的是同一个 APK。

## 目录

```
app/src/main/java/com/lebond2021/kanjia/
  data/Urls.kt          地址归一化、路径段编码、HLS URL 拼装
  data/Prefs.kt         EncryptedSharedPreferences：服务器、token、档位、静音
  data/Api.kt           OkHttp + Bearer；probe 打 /api/version，login 打 /api/auth/login
  discover/Scanner.kt   /24 网段扫描（32 并发，250 ms 超时）
  discover/DiscoverActivity.kt
  login/LoginActivity.kt
  board/BoardActivity.kt   2×2 宫格、单画面全屏、重连退避、设置
  board/TileView.kt        PlayerView + 状态角标 + 焦点描边
app/src/test/java/...   UrlsTest、ScannerTest（纯 JVM，不碰网络）
```

## 本地构建

需要 JDK 17 与 Android SDK Platform 34（`local.properties` 里写 `sdk.dir=…`，这个文件被 gitignore）。

```powershell
# 仓库根目录，一条命令跑单测 + 签正式包 + 验签
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\build_android.ps1
```

或者手动：

```bash
cd android
./gradlew :app:testDebugUnitTest :app:assembleRelease
```

产物：

- `app/build/outputs/apk/debug/app-debug.apk`（debug 签名，包名带 `.debug` 后缀，可与正式包并存）
- `app/build/outputs/apk/release/app-release.apk`（给了密钥库才签得出来，否则是 `app-release-unsigned.apk`）

## 签名

密钥库与口令**不进仓库**（仓库是公开的）。四个环境变量：

```bash
export KANJIA_KEYSTORE_FILE=/path/kanjia-release.jks
export KANJIA_KEYSTORE_PASSWORD=…
export KANJIA_KEY_ALIAS=kanjia
export KANJIA_KEY_PASSWORD=…
./gradlew :app:assembleRelease
```

CI（`.github/workflows/android.yml`）从仓库 Secrets 读同名四个值，其中 `KANJIA_KEYSTORE_B64` 是密钥库的 base64。**这个账号的 Actions 目前是关闭的**（`Actions has been disabled for this user`），所以 CI 跑不起来，只能本机用上面的脚本构建、再 `gh release create` 手动挂 APK。Actions 恢复后那套流程可以直接用。离线备份在 NAS 的 `/vol5/1000/kanjia/android/`（`kanjia-release.jks` + `keystore-password.txt`）。

**换了密钥库就再也覆盖安装不了**——Android 只认同一个签名，升级只能卸载重装，登录态也会一起没。

## 和服务端的约定

- 发现：`GET /api/version`，公开接口，返回 `{"version":"v0.24.0",…}` 就算命中。没有 mDNS，扫网段是唯一不依赖额外协议的办法。
- 登录：`POST /api/auth/login {username,password,code?}` → `{token,username,must_change_password,role}`；`401 totp_required` 表示要动态码，`429 locked` 表示被限流。
- 镜头：`GET /api/cameras`，取 `enabled` 的镜头，`id` 里可能带 `#`（如 `14e50f073c83a0d2#2`），必须 `%23`。
- 播放：`GET /hls/{lens}/index.m3u8?codec=h264&height=720`，请求头 `Authorization: Bearer <token>`。默认 720p 是因为直通档是 HEVC，手机与多数电视盒子解不了。

## 版本

`versionCode` / `versionName` 默认 1 / `1.0.0`，可以在命令行覆盖：

```bash
./gradlew :app:assembleRelease -PversionCode=2 -PversionName=1.0.1
```
## 运行时的几个约定

- 冷启动：存着 token 就直接进看板，不再扫网段；token 被拒（401）才回登录页。
- 设置里的「换服务器」清掉登录态并回到扫描页，换机器、换地址都走这里。
- 焦点：窗口拿到焦点时先给第一格；格子在 touch mode 下也可焦点（isFocusableInTouchMode），遥控器第一次按方向键还会补一次。
- 看门狗：15 秒没进 STATE_READY 就当卡住，标「重连中…」并重试。服务端只等 6 秒关键帧，15 秒足以区分「慢」和「死」。
- 1080p：模拟器软解会落后，实体盒子有硬解一般没事；默认仍是 720p。
- 声音：宫格永远静音，只有 `expanded` 那一路在开关打开时出声（`applySound()` 是唯一改音量的地方）。四路同时出声是回声，电视盒子上也是四个解码器白干活。
- 喇叭角标来自 `Player.Listener.onTracksChanged` 里的 `C.TRACK_TYPE_AUDIO`，不是静音开关——没有麦克风的镜头 HLS 里就没有音轨，角标不该骗人。
