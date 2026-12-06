param(
    [string] $Out = 'dist/kanjiad-linux-amd64',
    [string] $Target = 'linux/amd64'
)

$ErrorActionPreference = 'Stop'

$repo = Split-Path -Parent $PSScriptRoot

# Fail before compiling if any text file stopped being clean UTF-8. Every check in
# that script exists because of a bug we shipped at least once.
$checker = Join-Path $PSScriptRoot 'check_encoding.py'
if (Test-Path $checker) {
    if (Get-Command py -ErrorAction SilentlyContinue) {
        & py -3 $checker
    } else {
        & python $checker
    }
    if ($LASTEXITCODE -ne 0) { throw "encoding check failed: $LASTEXITCODE" }
}
$commit = 'dev'
$version = 'dev'
if (Test-Path (Join-Path $repo '.git')) {
    $prev = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    $commit = (& git -C $repo rev-parse --short HEAD 2>$null)
    if (-not $commit) { $commit = 'dev' }
    # --match keeps the Android tags (android-v*) out of the server version:
    # without it `git describe` would stamp the server with the newest APK tag.
    $version = (& git -C $repo describe --tags --match 'v[0-9]*' --always --dirty 2>$null)
    if (-not $version) { $version = $commit }
    $ErrorActionPreference = $prev
}

New-Item -ItemType Directory -Force -Path (Join-Path $repo 'dist') | Out-Null

$ldflags = "-s -w -X kanjia/internal/version.Version=$version -X kanjia/internal/version.Commit=$commit"

Write-Host "building $Out ($Target) version=$version commit=$commit"

& (Join-Path $PSScriptRoot 'go.ps1') build -trimpath `
    -ldflags $ldflags `
    -o $Out ./cmd/kanjiad

if ($LASTEXITCODE -ne 0) { throw "build failed: $LASTEXITCODE" }

$path = Join-Path $repo $Out
$size = (Get-Item $path).Length
Write-Host ("ok -> {0} ({1:N1} MB)" -f $path, ($size / 1MB))
