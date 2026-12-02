param(
    [Parameter(Mandatory = $true)][string] $Tag,
    [string] $Notes = ''
)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo

if ($Tag -notmatch '^v\d+\.\d+\.\d+$') { throw "tag must look like v1.2.3, got '$Tag'" }

$dirty = (& git status --porcelain) -join ''
if ($dirty) { throw "working tree is not clean; commit or stash first" }

$branch = (& git rev-parse --abbrev-ref HEAD).Trim()
if ($branch -ne 'main') { throw "release from main, currently on '$branch'" }

& git fetch --tags --quiet
if ((& git tag --list $Tag)) { throw "tag $Tag already exists" }

# Tag first so `git describe` stamps the release version into the binary,
# then build; drop the local tag again if the build fails.
& git tag -a $Tag -m "kanjia $Tag"
try {
    Write-Host "building dist/kanjiad-linux-amd64 ..."
    & (Join-Path $PSScriptRoot 'build.ps1')
    if (-not (Test-Path 'dist/kanjiad-linux-amd64')) { throw "build produced no binary" }
} catch {
    & git tag -d $Tag | Out-Null
    throw
}

$hash = (Get-FileHash 'dist/kanjiad-linux-amd64' -Algorithm SHA256).Hash.ToLower()
[IO.File]::WriteAllText((Join-Path $repo 'dist/kanjiad-linux-amd64.sha256'), "$hash  kanjiad-linux-amd64`n")
Write-Host "sha256 $hash"

& git push origin main
& git push origin $Tag

$title = "kanjia $Tag"
$tmp = New-TemporaryFile
if ($Notes) {
    [IO.File]::WriteAllText($tmp, $Notes)
} else {
    [IO.File]::WriteAllText($tmp, "首次发布：单二进制的小米摄像头 NVR。`n`n下载 ``kanjiad-linux-amd64``，校验 ``kanjiad-linux-amd64.sha256``，安装步骤见 README 的「部署」一节。`n")
}
& gh release create $Tag dist/kanjiad-linux-amd64 dist/kanjiad-linux-amd64.sha256 --title $title --notes-file $tmp
Remove-Item $tmp -Force
Write-Host "released: https://github.com/lebond2021/kanjia/releases/tag/$Tag"
