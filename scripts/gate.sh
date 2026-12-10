#!/usr/bin/env bash
# The local equivalent of .github/workflows/ci.yml.
#
# Why a script and not "just run the CI": the CI cannot be triggered from this
# machine, so the only honest claim is "these commands passed locally". Keeping
# them in one file means the claim names exactly what ran.
#
# Every step is recorded with its own exit code. A step whose tool is missing is
# reported as SKIP (and counted), never as a pass: `node` absent is not
# "the frontend is fine".
#
# Usage:
#   bash scripts/gate.sh              # build, vet, test, race, vuln, encoding, secrets
#   WITH_NODE=1 bash scripts/gate.sh  # + frontend syntax
#   WITH_FFMPEG=1 bash scripts/gate.sh # + real-media tests
#   WITH_DOCKER=1 bash scripts/gate.sh # + image build and no-camera smoke
set -u

cd "$(dirname "$0")/.." || exit 2
out=${GATE_LOG:-runs/gate.log}
mkdir -p "$(dirname "$out")"
: >"$out"

fail=0
skip=0

run() {
    name=$1
    shift
    printf -- '--- %s ---\n' "$name" >>"$out"
    if "$@" >>"$out" 2>&1; then
        printf -- '--- %s exit 0 ---\n' "$name" | tee -a "$out" >/dev/null
        echo "PASS $name"
    else
        code=$?
        printf -- '--- %s exit %s ---\n' "$name" "$code" >>"$out"
        echo "FAIL $name (exit $code)"
        fail=$((fail + 1))
    fi
}

skipped() {
    echo "SKIP $1 ($2)"
    printf -- '--- %s SKIP: %s ---\n' "$1" "$2" >>"$out"
    skip=$((skip + 1))
}

run encoding python3 scripts/check_encoding.py
run secrets python3 scripts/check_secrets.py
run build env CGO_ENABLED=1 go build ./...
run vet go vet ./...
run test go test -count=1 ./...
run race go test -race -count=1 ./internal/store/ ./internal/runtime/ ./internal/httpapi/ ./internal/hub/
run govulncheck bash -c 'go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...'

if [ "${WITH_NODE:-0}" = "1" ]; then
    run js-syntax python3 scripts/check_js_syntax.py
else
    skipped js-syntax "WITH_NODE=0 (node syntax check not requested)"
fi

if [ "${WITH_FFMPEG:-0}" = "1" ]; then
    run media go test ./internal/runtime/ -run 'TestFrameAt' -count=1 -v
else
    skipped media "WITH_FFMPEG=0 (ffmpeg media tests not requested)"
fi

if [ "${WITH_DOCKER:-0}" = "1" ]; then
    run docker-build docker build --build-arg VERSION="local-$(git rev-parse --short HEAD)" \
        --build-arg COMMIT="$(git rev-parse --short HEAD)" -t kanjia:gate .
    run docker-version docker run --rm kanjia:gate -version
else
    skipped docker "WITH_DOCKER=0 (image build not requested)"
fi

echo
echo "gate: fail=$fail skip=$skip log=$out"
[ "$fail" -eq 0 ] || exit 1
