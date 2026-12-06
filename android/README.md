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
