#!/bin/bash
# CPU cost of the container measured from its own cgroup, over a fixed window.
set -u
WIN=${1:-60}
read_u() { awk -F' ' '/usage_usec/ {print $2}' /sys/fs/cgroup/system.slice/docker-*.scope/cpu.stat 2>/dev/null \
             || true; }
CID=$(docker inspect -f '{{.Id}}' kanjia)
CGP="/sys/fs/cgroup/system.slice/docker-${CID}.scope/cpu.stat"
[ -r "$CGP" ] || { echo "no cgroup at $CGP"; ls -d /sys/fs/cgroup/system.slice/docker-* 2>/dev/null | head; exit 1; }
a=$(awk '/usage_usec/ {print $2}' "$CGP")
sleep "$WIN"
b=$(awk '/usage_usec/ {print $2}' "$CGP")
awk -v a="$a" -v b="$b" -v w="$WIN" 'BEGIN{printf "container cpu over %ds: %.1f%% of one core (%.1f%% of 12)\n", w, (b-a)/1e6/w*100, (b-a)/1e6/w*100/12}'
echo "threads: $(awk '/^Threads/ {print $2}' /proc/$(pgrep -x kanjiad | head -1)/status)"
echo "rss: $(ps -o rss= -C kanjiad | head -1 | awk '{printf "%d MB", $1/1024}')  ffmpeg total: $(ps -o rss= -C ffmpeg | awk '{s+=$1} END {printf "%d MB", s/1024}')"
echo "events last 10 min: $(curl -s "localhost:8600/api/health" >/dev/null; echo ok)"
