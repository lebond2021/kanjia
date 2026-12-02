#!/usr/bin/env python3
"""Show micam account store shape (masked) so we can adopt its refresh chain."""
import json

p = "/vol3/@appdata/micam/accounts.json"
d = json.load(open(p))


def walk(o, pre=""):
    if isinstance(o, dict):
        for k, v in o.items():
            if isinstance(v, (dict, list)):
                walk(v, pre + k + ".")
            else:
                s = str(v)
                if any(t in k.lower() for t in ("token", "expire", "userid", "uid", "name")):
                    print(f"{pre}{k} = " + (s[:18] + f"… len={len(s)}" if len(s) > 18 else s))
    elif isinstance(o, list):
        for i, v in enumerate(o[:3]):
            walk(v, pre + f"[{i}].")


walk(d)
