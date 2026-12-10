#!/bin/sh
# Container entrypoint. The systemd unit on the bare-metal install ran with
# Nice=-5 and best-effort IO priority 4 so the recorder is not starved by the
# AI inference threads or by fnOS VMs sharing this box; a container starts at
# nice 0, so apply the same settings here. Both are best-effort: if the
# capability is missing the daemon still starts, just at default priority.
set -e

CONFIG="${KANJIA_CONFIG:-/data/config.yaml}"
NICE_LEVEL="${KANJIA_NICE:--5}"

NICE_CMD=""
# coreutils' nice prints "cannot set niceness" but still exits 0 when the
# capability is missing, so exit status alone cannot tell whether the priority
# was applied. Judge by output instead: silence means it worked (KJ-R07-010).
if [ "$NICE_LEVEL" != "0" ] && [ -z "$(nice -n "$NICE_LEVEL" true 2>&1)" ]; then
    NICE_CMD="nice -n $NICE_LEVEL"
fi

IO_CMD=""
if [ -z "$(ionice -c 2 -n 4 true 2>&1)" ]; then
    IO_CMD="ionice -c 2 -n 4"
fi

# shellcheck disable=SC2086
if [ "$#" -gt 0 ]; then
    # Pass arguments through, so `docker run <image> -version` prints the
    # version instead of starting a daemon against a throwaway database
    # (that is what happened before: the smoke check silently booted a fresh
    # install and wrote a default config into the container layer).
    exec $NICE_CMD $IO_CMD /opt/kanjia/kanjiad "$@"
fi
exec $NICE_CMD $IO_CMD /opt/kanjia/kanjiad -config "$CONFIG"
