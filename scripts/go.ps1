# Runs the Go toolchain inside a container so the host needs no Go install.
# Usage: powershell -ExecutionPolicy Bypass -File scripts/go.ps1 build ./...
# Arguments are forwarded verbatim to `go`, including flags such as -o or -ldflags.
$ErrorActionPreference = 'Stop'

$repo = Split-Path -Parent $PSScriptRoot
if (-not (Test-Path (Join-Path $repo 'go.mod'))) { throw "go.mod not found in $repo" }

$image = if ($env:KANJIA_GOIMAGE) { $env:KANJIA_GOIMAGE } else { 'golang:1.26-bookworm' }
$proxy = if ($env:GOPROXY) { $env:GOPROXY } else { 'https://goproxy.cn,direct' }

$dockerArgs = @(
    'run', '--rm',
    '-v', "${repo}:/src",
    '-w', '/src',
    '-v', 'kanjia-gomod:/go/pkg/mod',
    '-v', 'kanjia-gocache:/root/.cache/go-build',
    '-e', 'CGO_ENABLED=1',
    '-e', "GOPROXY=$proxy",
    '-e', 'GOFLAGS=-mod=mod',
    $image, 'go'
) + $args

& docker @dockerArgs
exit $LASTEXITCODE
