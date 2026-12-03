#!/bin/bash
# Inspect the kanjia container: process tree, nice level, IO priority, stats.
set -u
echo "== compose ps =="
cd /vol5/1000/kanjia/docker && docker compose ps
echo
echo "== procs inside =="
docker exec kanjia sh -c 'for d in /proc/[0-9]*; do printf "%s %s\n" "${d#/proc/}" "$(cat "$d/comm" 2>/dev/null)"; done' | sort -k2 | head -20
echo
echo "== pid 1 nice / threads =="
docker exec kanjia cat /proc/1/stat | awk '{print "nice=" $19 " threads=" $20}'
echo
echo "== ionice of pid 1 =="
docker exec kanjia sh -c 'ionice -p 1' 2>/dev/null || echo "ionice unavailable"
echo
echo "== stats =="
docker stats --no-stream --format 'cpu={{.CPUPerc}} mem={{.MemUsage}} pids={{.PIDs}}'
echo
echo "== host: nice of all kanjiad/ffmpeg =="
ps -eo pid,ni,pcpu,rss,comm --sort=-pcpu | grep -E "kanjiad|ffmpeg" | head -8
echo
echo "== api =="
curl -s localhost:8600/api/health
echo
curl -s -o /dev/null -w "preview %{http_code} %{time_total}s\n" "localhost:8600/api/preview?lens=4f83d53103567a43%231"
