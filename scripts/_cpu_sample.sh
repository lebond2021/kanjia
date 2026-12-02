#!/bin/sh
# Sample kanjiad CPU ticks and RSS so the effect of a deploy can be compared
# without holding an SSH channel open for minutes.
# Usage: sh /tmp/_cpu.sh <samples> <interval_sec> <out>
n=${1:-10}
iv=${2:-20}
out=${3:-/tmp/cpu.log}
pid=$(pgrep -x kanjiad)
if [ -z "$pid" ]; then
  echo "kanjiad not running" >&2
  exit 1
fi
: > "$out"
i=0
while [ "$i" -lt "$n" ]; do
  ticks=$(awk '{print $14+$15}' /proc/"$pid"/stat)
  rss=$(awk '/VmRSS/{print $2}' /proc/"$pid"/status)
  echo "$(date +%s) $ticks $rss" >> "$out"
  i=$((i + 1))
  [ "$i" -lt "$n" ] && sleep "$iv"
done
echo "done pid=$pid samples=$n" >> "$out"
