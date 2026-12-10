#!/usr/bin/env python3
"""Record exactly which working tree produced a build.

A build is reproducible only if you can say what went into it. `git describe`
answers that for a clean checkout; this project's candidate is a dirty tree, so
the answer has to be the file list plus a hash per file. This script writes that
list — nothing else, and no file contents.

Usage:
    python3 scripts/source_snapshot.py                    # to stdout
    python3 scripts/source_snapshot.py --out snapshot.json

What it records: HEAD, branch, `git describe`, the diffstat, every modified
tracked file with its SHA256, and every untracked file that is not ignored. It
does not record whether the tree is *good* — only what it is.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import subprocess
import sys

MAX_HASH_BYTES = 64 * 1024 * 1024


def git(*args: str) -> str:
    return subprocess.run(["git", *args], check=True, capture_output=True,
                          text=True).stdout


def sha256_file(path: str) -> tuple[str, int]:
    h = hashlib.sha256()
    total = 0
    with open(path, "rb") as fh:
        while True:
            chunk = fh.read(1 << 20)
            if not chunk:
                break
            total += len(chunk)
            if total <= MAX_HASH_BYTES:
                h.update(chunk)
    if total > MAX_HASH_BYTES:
        # Hashing a 200 MB binary per run is not worth it; say so instead of
        # pretending the digest covers the whole file.
        return f"partial-sha256:{h.hexdigest()}", total
    return h.hexdigest(), total


def entry(path: str) -> dict:
    info = {"path": path}
    try:
        digest, size = sha256_file(path)
        info["sha256"] = digest
        info["bytes"] = size
    except OSError as exc:
        info["error"] = exc.__class__.__name__
    return info


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default="")
    args = ap.parse_args()

    try:
        head = git("rev-parse", "HEAD").strip()
        describe = git("describe", "--tags", "--always", "--dirty").strip()
        branch = git("rev-parse", "--abbrev-ref", "HEAD").strip()
        status = git("status", "--short").splitlines()
        diffstat = git("diff", "--stat").strip().splitlines()
        untracked = [p for p in git("ls-files", "--others", "--exclude-standard").splitlines() if p]
        changed = [p for p in git("diff", "--name-only").splitlines() if p]
    except subprocess.CalledProcessError as exc:
        print(f"source_snapshot: git failed: {exc}", file=sys.stderr)
        return 2

    snap = {
        "head": head,
        "branch": branch,
        "describe": describe,
        "dirty": describe.endswith("-dirty"),
        "tracked_changes": [entry(p) for p in changed],
        "untracked": [entry(p) for p in untracked],
        "diffstat_tail": diffstat[-1] if diffstat else "",
        "status_lines": len(status),
        "note": ("working tree snapshot; this is not a commit. A release asset "
                 "must be built from a commit whose id is recorded here, not "
                 "from this manifest."),
    }
    text = json.dumps(snap, indent=2, ensure_ascii=False)
    if args.out:
        os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
        with open(args.out, "w", encoding="utf-8", newline="\n") as fh:
            fh.write(text + "\n")
        print(f"source_snapshot: {len(snap['tracked_changes'])} modified, "
              f"{len(snap['untracked'])} untracked -> {args.out}")
    else:
        print(text)
    return 0


if __name__ == "__main__":
    sys.exit(main())
