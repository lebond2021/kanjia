#!/usr/bin/env python3
"""Print miloco SDK OAuth constants."""
import glob
import re

pat = re.compile(r"^(OAUTH2_CLIENT_ID|PROJECT_CODE|OAUTH2_REDIRECT[A-Z_]*|OAUTH2_API_HOST_DEFAULT|MIHOME_HTTP_USER_AGENT|MIHOME_HTTP_X_CLIENT_BIZID|MIHOME_HTTP_X_ENCRYPT_TYPE|TOKEN_EXPIRES_TS_RATIO)\s*[:=]")
for p in glob.glob("/tmp/minvr_sdk/miloco-sdk-main/miloco_sdk/**/*.py", recursive=True):
    for line in open(p, encoding="utf-8", errors="ignore"):
        if pat.match(line):
            print(p.split("miloco_sdk/")[-1], "|", line.strip()[:140])
