#!/usr/bin/env python3
"""Syntax-check the frontend JavaScript that ships in internal/web/dist.

There is no bundler in this project: the files under internal/web/dist are the
source of truth and are embedded into the binary with go:embed. A syntax error
therefore reaches production without any build step noticing, which is why this
check exists as its own gate.

node --check is used because it parses without executing. The files are classic
scripts, but some use import/export, so each file is copied to a .mjs temporary
and checked as an ES module: the module grammar is a superset of the script
grammar for everything this project writes.

Exit code 0 means every file parsed. Any parse error is printed with the file
name and the interpreter's own message, and the exit code is 1.
"""

from __future__ import annotations

import pathlib
import shutil
import subprocess
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parent.parent
DIST = ROOT / "internal" / "web" / "dist"


def js_files() -> list[pathlib.Path]:
    if not DIST.is_dir():
        return []
    return sorted(p for p in DIST.rglob("*.js") if p.is_file())


def main() -> int:
    node = shutil.which("node")
    if node is None:
        # A missing interpreter is not a pass: silently skipping the gate is how a
        # broken bundle ships. The caller decides whether to install node.
        print("check_js_syntax: node not found in PATH", file=sys.stderr)
        return 2

    files = js_files()
    if not files:
        print("check_js_syntax: no JavaScript found under internal/web/dist", file=sys.stderr)
        return 2

    failed = 0
    with tempfile.TemporaryDirectory() as tmp:
        tmp_path = pathlib.Path(tmp) / "check.mjs"
        for src in files:
            tmp_path.write_bytes(src.read_bytes())
            proc = subprocess.run(
                [node, "--check", str(tmp_path)],
                capture_output=True,
                text=True,
            )
            if proc.returncode != 0:
                failed += 1
                rel = src.relative_to(ROOT)
                print(f"check_js_syntax: {rel}: {proc.stderr.strip()}", file=sys.stderr)

    print(f"check_js_syntax: {len(files)} files checked, {failed} with problems")
    return 1 if failed else 0


if __name__ == "__main__":
    raise SystemExit(main())
