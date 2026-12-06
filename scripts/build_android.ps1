# Build the Android client locally: unit tests + signed release APK.
#
# The repository's GitHub Actions are disabled for this account, so this script
# is the supported way to produce an APK. It never touches the keystore unless
# KANJIA_KEYSTORE_FILE (or the default path) exists.
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File scripts\build_android.ps1
#   powershell -NoProfile -ExecutionPolicy Bypass -File scripts\build_android.ps1 -VersionName 1.0.1 -VersionCode 2

param(
    [string]$VersionName = "1.0.0",
    [int]$VersionCode = 1
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$android = Join-Path $root "android"

if (-not $env:JAVA_HOME) { $env:JAVA_HOME = "C:\Program Files\Microsoft\jdk-17.0.21.102-hotspot" }
if (-not $env:ANDROID_HOME) { $env:ANDROID_HOME = "C:\Android\sdk" }
if (-not (Test-Path $env:JAVA_HOME)) { throw "JAVA_HOME not found: $env:JAVA_HOME" }
if (-not (Test-Path $env:ANDROID_HOME)) { throw "ANDROID_HOME not found: $env:ANDROID_HOME" }

$keyStore = $env:KANJIA_KEYSTORE_FILE
if (-not $keyStore) { $keyStore = "C:\Android\keystore\kanjia-release.jks" }
if (Test-Path $keyStore) {
    $env:KANJIA_KEYSTORE_FILE = $keyStore
    if (-not $env:KANJIA_KEYSTORE_PASSWORD) {
        $pwFile = Join-Path $root "runs\android\keystore-password.txt"
        if (Test-Path $pwFile) { $env:KANJIA_KEYSTORE_PASSWORD = (Get-Content $pwFile -Raw).Trim() }
    }
    if (-not $env:KANJIA_KEY_ALIAS) { $env:KANJIA_KEY_ALIAS = "kanjia" }
    if (-not $env:KANJIA_KEY_PASSWORD) { $env:KANJIA_KEY_PASSWORD = $env:KANJIA_KEYSTORE_PASSWORD }
    if (-not $env:KANJIA_KEYSTORE_PASSWORD) { throw "keystore found but KANJIA_KEYSTORE_PASSWORD is empty" }
    Write-Host "signing with $keyStore"
} else {
    Write-Host "no keystore at $keyStore; the release APK will be unsigned"
}

Push-Location $android
try {
    & .\gradlew.bat :app:testDebugUnitTest :app:assembleRelease `
        "-PversionName=$VersionName" "-PversionCode=$VersionCode"
    if ($LASTEXITCODE -ne 0) { throw "gradle failed with exit code $LASTEXITCODE" }
} finally {
    Pop-Location
}

$apk = Join-Path $android "app\build\outputs\apk\release\app-release.apk"
if (-not (Test-Path $apk)) { $apk = Join-Path $android "app\build\outputs\apk\release\app-release-unsigned.apk" }
if (-not (Test-Path $apk)) { throw "no APK produced" }

$dist = Join-Path $root "dist"
New-Item -ItemType Directory -Force -Path $dist | Out-Null
$out = Join-Path $dist "kanjia-android-$VersionName.apk"
Copy-Item $apk $out -Force

$size = [math]::Round((Get-Item $out).Length / 1MB, 2)
Write-Host "APK: $out ($size MB)"

if ($env:JAVA_HOME -and (Test-Path "$env:ANDROID_HOME\build-tools\34.0.0\apksigner.bat")) {
    # Capture first, then slice: piping a native command into Select-Object -First
    # closes the pipe early and apksigner waits forever on the write.
    $certs = & "$env:ANDROID_HOME\build-tools\34.0.0\apksigner.bat" verify --print-certs $out
    $certs | Select-Object -First 3
}
