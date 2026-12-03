param(
    [Parameter(Mandatory = $true)][string] $Tag,
    [string] $NotesFile = '',
    [string] $Notes = '',
    [switch] $DryRun
)

# This script is deliberately ASCII-only. Windows PowerShell 5.1 reads a
# BOM-less .ps1 as ANSI (GBK here), so a Chinese literal inside it reaches gh
# already garbled -- that is exactly what broke every v0.1.x release body.
# Notes come from a UTF-8 file instead, and are written back as UTF-8.

$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$OutputEncoding = New-Object System.Text.UTF8Encoding($false)

$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo

if ($Tag -notmatch '^v\d+\.\d+\.\d+$') { throw "tag must look like v1.2.3, got '$Tag'" }

$utf8 = New-Object System.Text.UTF8Encoding($false)
if ($Notes) {
    $text = $Notes
} else {
    if (-not $NotesFile) { $NotesFile = Join-Path $repo 'docs/release-template.md' }
    if (-not (Test-Path $NotesFile)) { throw "notes file not found: $NotesFile" }
    $text = [IO.File]::ReadAllText((Resolve-Path $NotesFile), [Text.Encoding]::UTF8)
}
if (-not $text.Trim()) { throw "release notes are empty" }

if ($DryRun) {
    $preview = ($text -split "`n")[0].Trim()
    Write-Host "notes: $($text.Length) chars, first line: $preview"
    Write-Host "encoding: UTF-8 without BOM"
    return
}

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
[IO.File]::WriteAllText((Join-Path $repo 'dist/kanjiad-linux-amd64.sha256'), "$hash  kanjiad-linux-amd64`n", $utf8)
Write-Host "sha256 $hash"

& git push origin main
& git push origin $Tag

$title = "kanjia $Tag"
$tmp = Join-Path ([IO.Path]::GetTempPath()) "kanjia-notes-$Tag.md"
[IO.File]::WriteAllText($tmp, $text, $utf8)
& gh release create $Tag dist/kanjiad-linux-amd64 dist/kanjiad-linux-amd64.sha256 --title $title --notes-file $tmp
Remove-Item $tmp -Force

# Round-trip check: gh hands the body back as UTF-8, and OutputEncoding above
# makes PowerShell decode it the same way, so a mismatch means the notes were
# mangled somewhere in between.
$first = ($text -split "`n")[0].Trim()
$body = (& gh release view $Tag --json body --jq .body) -join "`n"
if ($body -notlike "*$first*") {
    Write-Warning "release body does not match the notes file; re-run scripts/_fix_releases.py --tag $Tag"
}

Write-Host "released: https://github.com/lebond2021/kanjia/releases/tag/$Tag"
