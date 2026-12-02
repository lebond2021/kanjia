#!/usr/bin/env python3
"""Locate miloco SDK token refresh implementation and print the relevant source."""
import os
import re
import subprocess


def sh(cmd, timeout=60):
    p = subprocess.run(["bash", "-lc", cmd], capture_output=True, text=True, timeout=timeout)
    return (p.stdout + p.stderr).strip()


print("== sdk tree")
print(sh("ls /tmp/minvr_sdk 2>/dev/null || ls /tmp/miloco-sdk-local-* 2>/dev/null | head"))
print(sh("find /tmp -maxdepth 3 -name 'miloco*' -o -maxdepth 3 -name 'MIoT*' 2>/dev/null | head -10"))

print("\n== refresh symbols")
print(sh("grep -rn --include=*.py -iE 'refresh_access_token|refresh_token|def refresh' /tmp/minvr_sdk /tmp/miloco-sdk-local-* 2>/dev/null | head -20"))
