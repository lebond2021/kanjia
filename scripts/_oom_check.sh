#!/bin/sh
# Look for kernel OOM kills in the last hour; print memory pressure too.
echo "--- oom lines (last 1h) ---"
dmesg -T 2>/dev/null | grep -iE 'out of memory|oom-kill|killed process' | tail -n 10 || true
echo "--- meminfo ---"
free -m
echo "--- kanjia rss ---"
ps -o pid,rss,etime,cmd -C kanjiad 2>/dev/null | head -5
