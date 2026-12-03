#!/bin/bash
# Loopback latency of the hot endpoints, run on the NAS itself so the WAN-ish
# link between Windows and the box does not pollute the numbers.
set -u
BASE=http://127.0.0.1:8600
PASS="${KANJIA_PASS:?set KANJIA_PASS}"
TOK=$(curl -s -X POST "$BASE/api/auth/login" -H 'Content-Type: application/json' \
        -d "{\"username\":\"admin\",\"password\":\"$PASS\"}" \
      | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
[ -n "$TOK" ] || { echo "login failed"; exit 1; }

bench() {
    local name=$1 path=$2 n=${3:-15}
    local total=0 best=999999
    for i in $(seq 1 "$n"); do
        t=$(curl -s -o /dev/null -w '%{time_total}' -H "Authorization: Bearer $TOK" "$BASE$path")
        ms=$(awk -v t="$t" 'BEGIN{printf "%.1f", t*1000}')
        total=$(awk -v a="$total" -v b="$ms" 'BEGIN{print a+b}')
        best=$(awk -v a="$best" -v b="$ms" 'BEGIN{print (b<a)?b:a}')
    done
    awk -v n="$n" -v t="$total" -v b="$best" -v name="$name" \
        'BEGIN{printf "%-22s avg %6.1f ms   best %6.1f ms\n", name, t/n, b}'
}

bench "system/info"    "/api/system/info"
bench "events?limit=50" "/api/events?limit=50"
bench "preview"        "/api/preview?lens=4f83d53103567a43%231"
bench "cameras"        "/api/cameras"
bench "lenses/zones"   "/api/lenses/14e50f073c83a0d2%231/zones"
