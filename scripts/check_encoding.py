#!/usr/bin/env python3
"""Fail the build when a text file stops being clean UTF-8 Chinese.

Every check here corresponds to a bug this project has actually shipped:

  * release notes garble  -- a UTF-8 .ps1 read as GBK by Windows PowerShell 5.1
  * '鈥?' in comments      -- text saved through a GBK round trip
  * invalid bytes         -- a file written as UTF-16 or truncated mid-character
  * U+FFFD                -- a decode that used errors="replace" and kept it

Run directly (``py -3 scripts/check_encoding.py``) or via ``build.ps1``, which
calls it before compiling.

Exit code: 0 clean, 1 found problems, 2 nothing to check (wrong directory).
"""
import os
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SKIP_DIRS = {".git", "dist", "node_modules", ".idea", ".vscode", "runs",
             "__pycache__", ".venv", "build", ".gradle", ".kotlin"}
TEXT_EXT = {".go", ".js", ".mjs", ".cjs", ".ts", ".css", ".html", ".json", ".md",
            ".sql", ".yml", ".yaml", ".ps1", ".psm1", ".bat", ".cmd", ".sh",
            ".py", ".txt", ".mod", ".sum", ".toml", ".webmanifest", ".svg",
            ".conf", ".service", ".dockerignore", ".gitignore"}
TEXT_NAMES = {"Dockerfile", "Makefile", "LICENSE", "NOTICE", "ENTRYPOINT"}

BOM = b"\xef\xbb\xbf"
EM_DASH_LEAD = chr(0x9225)   # what GBK makes of the first two bytes of an em dash
GBK_PUNCT_LEADS = "".join(chr(c) for c in (0x951B, 0x9286, 0x935C, 0x93C4))
SELF = Path(__file__).resolve()


def is_text(path):
    if path.suffix.lower() in TEXT_EXT:
        return True
    if path.name in TEXT_NAMES:
        return True
    # an extension-less file is only worth checking if it is small and has no
    # NUL bytes; anything else is a stray binary, not source
    try:
        head = path.open("rb").read(8192)
    except OSError:
        return False
    if path.suffix == "" and path.stat().st_size < 1 << 20 and b"\x00" not in head:
        return True
    return False


def cjk_count(text):
    return sum(1 for ch in text if "\u4e00" <= ch <= "\u9fff")


def round_trip(line, encoding):
    """Return the repaired text if this line looks double-encoded, else None."""
    try:
        raw = line.encode(encoding)
    except (UnicodeEncodeError, LookupError):
        return None
    try:
        fixed = raw.decode("utf-8")
    except UnicodeDecodeError:
        return None
    if fixed == line or cjk_count(fixed) < 3 or cjk_count(fixed) < cjk_count(line) * 0.5:
        return None
    return fixed


def check_file(path):
    problems = []
    raw = path.read_bytes()
    try:
        text = raw.decode("utf-8")
    except UnicodeDecodeError as exc:
        return ["invalid UTF-8 at byte %d: %s" % (exc.start, exc.reason)]

    if raw.startswith(BOM):
        problems.append("starts with a UTF-8 BOM (PowerShell writes these; use "
                        "New-Object System.Text.UTF8Encoding($false))")

    for i, line in enumerate(text.splitlines(), 1):
        if "\ufffd" in line:
            problems.append("line %d: U+FFFD replacement character" % i)
        for lead in EM_DASH_LEAD + GBK_PUNCT_LEADS:
            if lead + "?" in line:
                problems.append("line %d: GBK mojibake '%s?'" % (i, lead))
                break
        if cjk_count(line) >= 2:
            for enc in ("gbk", "latin-1"):
                fixed = round_trip(line, enc)
                if fixed:
                    problems.append("line %d: double-encoded (%s), should read %r"
                                    % (i, enc, fixed.strip()[:60]))
                    break

    if path.suffix.lower() in {".ps1", ".psm1", ".bat", ".cmd"}:
        try:
            raw.decode("ascii")
        except UnicodeDecodeError:
            problems.append("non-ASCII bytes in a PowerShell script without a BOM: "
                            "PowerShell 5.1 will read them as the ANSI code page")
    return problems


def main():
    if not (ROOT / "go.mod").exists():
        print("check_encoding: %s does not look like the repo root" % ROOT)
        return 2

    scanned = 0
    failures = []
    for dirpath, dirnames, filenames in os.walk(ROOT):
        dirnames[:] = [d for d in dirnames if d not in SKIP_DIRS]
        for name in filenames:
            path = Path(dirpath) / name
            if path.resolve() == SELF or not is_text(path):
                continue
            scanned += 1
            problems = check_file(path)
            if problems:
                rel = path.relative_to(ROOT).as_posix()
                failures.append((rel, problems))

    for rel, problems in failures:
        for p in problems:
            print("%s: %s" % (rel, p))
    print("check_encoding: %d files scanned, %d with problems" % (scanned, len(failures)))
    return 0 if not failures else 1


if __name__ == "__main__":
    sys.exit(main())
