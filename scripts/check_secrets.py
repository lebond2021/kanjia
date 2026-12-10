#!/usr/bin/env python3
"""Scan the repository for credentials that should never be committed.

Design notes
------------
* It prints locations, never values. A scanner that echoes the secret it found
  has just published it again — into the terminal, the CI log and the issue.
* It covers the working tree (tracked *and* untracked-but-not-ignored files), and
  optionally the Git history. The working tree is what a commit would publish;
  the history is what is already public.
* It is deliberately narrow. A rule that fires on every `password:` field in a
  test fixture gets muted within a week, and a muted scanner is worse than none.
  Fixtures are listed in scripts/secrets-allow.txt instead.
* Exit codes: 0 clean, 1 findings, 2 the scan could not run. "Could not run"
  must never look like "clean".

Scope note (Round 04): a scan of `git ls-files` only proves that *published*
sources are clean. The credential that actually leaked lived in a tracked file,
but the ones that could leak next live in the ignored corners: `runs/` probe
scripts, `dist/` binaries, container layers, deploy logs. Those are separate
opt-in modes so the default CI run stays fast and the wide sweep stays honest
about what it covered.

Usage:
    python3 scripts/check_secrets.py              # working tree
    python3 scripts/check_secrets.py --history    # + every commit (slow)
    python3 scripts/check_secrets.py --strict     # private addresses fail too
    python3 scripts/check_secrets.py --staged     # only what is staged
    python3 scripts/check_secrets.py --ignored    # + git-ignored debug scripts
    python3 scripts/check_secrets.py --assets     # + runs/ and dist/ artifacts
    python3 scripts/check_secrets.py --docker     # + local image history/env
    python3 scripts/check_secrets.py --sensitive  # report known secret file types
    python3 scripts/check_secrets.py --hook       # is the pre-commit hook live?
    python3 scripts/check_secrets.py --all        # everything above except --history
"""

from __future__ import annotations

import argparse
import os
import re
import subprocess
import sys

MAX_FILE_BYTES = 2 * 1024 * 1024  # a 200 MB model is not a text file
ALLOW_FILE = os.path.join("scripts", "secrets-allow.txt")

# Rules that identify a credential by shape. Each entry: (id, regex, note).
RULES = [
    ("private-key",
     re.compile(rb"-----BEGIN (?:RSA |EC |OPENSSH |PGP |DSA )?PRIVATE KEY-----"),
     "a private key block"),
    ("sshpass",
     re.compile(rb"sshpass\s+-p\s*\S+"),
     "a password on the command line"),
    ("sudo-stdin-echo",
     re.compile(rb"echo\s+['\"]?[^\s'\"|{$][^\s'\"|]{5,}['\"]?\s*\|\s*sudo\s+-S"),
     "a password piped into sudo (visible in ps)"),
    ("url-credentials",
     re.compile(rb"\b(?:https?|ftp|sftp|ssh)://[^\s:/@]{1,64}:[^\s:/@]{3,64}@"),
     "credentials embedded in a URL"),
    ("github-token",
     re.compile(rb"\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}\b"),
     "a GitHub token"),
    ("aws-key",
     re.compile(rb"\bAKIA[0-9A-Z]{16}\b"),
     "an AWS access key id"),
    ("openai-key",
     re.compile(rb"\bsk-[A-Za-z0-9]{32,}\b"),
     "an API key"),
    ("assigned-secret",
     re.compile(
         rb"(?i)\b(?:passwd|password|passphrase|secret|api[_-]?key|access[_-]?key|auth[_-]?token|token)\b"
         rb"\s*[:=]\s*[\"']([^\"'\s]{8,})[\"']"
     ),
     "a literal credential assignment"),
]

# Values that look like a secret to the rule above but are not one. Kept here
# rather than in the allowlist so a real password cannot hide behind the same
# shape: these are whole-value matches only.
PLACEHOLDER = re.compile(
    rb"(?i)^(?:"
    rb"\$\{[^}]*\}|%[A-Za-z_]+%|\{\{[^}]*\}\}|<[^>]*>|"
    rb"changeme|change-me|placeholder|example|dummy|redacted|your[-_]?password|"
    rb"test|testpass|test-password|password|pass|secret|token|"
    rb"x{6,}|\*{6,}|\.{3,}"
    rb")$"
)

# Advisory rules: not a committed secret, but a habit that leaks one. They are
# reported and only fail the run with --strict, because the value itself lives
# in a variable — what leaks is the mechanism (`ps` on the host, shell history).
ADVISORY = [
    ("sudo-echo-variable",
     re.compile(rb"echo\s+\S+\s*\|\s*sudo\s+-S"),
     "a variable piped into sudo (the value reaches ps on the host)"),
]

# Private addresses are reported, not failed by default: a fixed LAN address in a
# one-off probe script is a housekeeping problem, not a leaked credential.
PRIVATE_ADDR = re.compile(
    rb"\b(?:10\.\d{1,3}\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}"
    rb"|172\.(?:1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3})\b"
)

SKIP_DIRS = {".git", "node_modules", "dist", "runs", ".cache"}
SKIP_SUFFIX = (".onnx", ".so", ".apk", ".png", ".jpg", ".jpeg", ".webp",
               ".mp4", ".zip", ".gz", ".bin", ".db", ".db-wal", ".db-shm")


def git(*args: str) -> bytes:
    return subprocess.run(["git", *args], check=True, capture_output=True).stdout


def load_allow() -> set[tuple[str, str]]:
    """Allowlist entries are 'path:rule' or 'path:rule:line-sha'. No values."""
    allowed: set[tuple[str, str]] = set()
    if not os.path.exists(ALLOW_FILE):
        return allowed
    with open(ALLOW_FILE, "r", encoding="utf-8") as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            parts = line.split(":", 2)
            if len(parts) >= 2:
                allowed.add((parts[0], parts[1]))
    return allowed


def candidates(staged: bool) -> list[str]:
    if staged:
        out = git("diff", "--cached", "--name-only", "--diff-filter=ACMR", "-z")
    else:
        tracked = git("ls-files", "-z")
        untracked = git("ls-files", "-z", "--others", "--exclude-standard")
        out = tracked + untracked
    names = {n.decode("utf-8", "replace") for n in out.split(b"\0") if n}
    keep = []
    for name in sorted(names):
        if any(part in SKIP_DIRS for part in name.split("/")):
            continue
        if name.endswith(SKIP_SUFFIX):
            continue
        keep.append(name)
    return keep


def scan_bytes(name: str, data: bytes, allow: set[tuple[str, str]],
               strict: bool) -> list[str]:
    findings: list[str] = []
    for rule_id, pattern, note in RULES:
        for m in pattern.finditer(data):
            line_no = data.count(b"\n", 0, m.start()) + 1
            if rule_id == "assigned-secret":
                value = m.group(1)
                if PLACEHOLDER.match(value):
                    continue
            if (name, rule_id) in allow:
                continue
            findings.append(f"{name}:{line_no}: {rule_id} ({note})")
    if strict:
        for rule_id, pattern, note in ADVISORY:
            if (name, rule_id) in allow:
                continue
            for m in pattern.finditer(data):
                line_no = data.count(b"\n", 0, m.start()) + 1
                findings.append(f"{name}:{line_no}: {rule_id} (advisory: {note})")
        for m in PRIVATE_ADDR.finditer(data):
            line_no = data.count(b"\n", 0, m.start()) + 1
            if (name, "private-address") in allow:
                continue
            findings.append(f"{name}:{line_no}: private-address")
    return findings


def scan_tree(allow: set[tuple[str, str]], strict: bool) -> tuple[list[str], int]:
    findings: list[str] = []
    scanned = 0
    for name in candidates(staged=False):
        try:
            if os.path.getsize(name) > MAX_FILE_BYTES:
                continue
            with open(name, "rb") as fh:
                data = fh.read()
        except OSError:
            continue
        if b"\0" in data[:4096]:
            continue
        scanned += 1
        findings.extend(scan_bytes(name, data, allow, strict))
    return findings, scanned


def scan_staged(allow: set[tuple[str, str]], strict: bool) -> tuple[list[str], int]:
    findings: list[str] = []
    scanned = 0
    for name in candidates(staged=True):
        try:
            blob = git("show", f":{name}")
        except subprocess.CalledProcessError:
            continue
        if b"\0" in blob[:4096]:
            continue
        scanned += 1
        findings.extend(scan_bytes(name, blob, allow, strict))
    return findings, scanned


def scan_history(allow: set[tuple[str, str]], strict: bool) -> tuple[list[str], int]:
    """Walk every commit's diff. Slow, so it is opt-in; the point is to learn
    whether a secret was ever published, not to gate every commit on it."""
    findings: list[str] = []
    commits = 0
    proc = subprocess.run(
        ["git", "log", "--all", "--no-color", "--no-ext-diff", "--unified=0",
         "--format=%H", "-p"],
        capture_output=True, check=True,
    )
    data = proc.stdout
    # Split per commit so the report can name the commit that introduced a hit.
    parts = re.split(rb"(?m)^([0-9a-f]{40})$", data)
    for i in range(1, len(parts) - 1, 2):
        sha = parts[i].decode()
        body = parts[i + 1]
        commits += 1
        for rule_id, pattern, note in RULES:
            for m in pattern.finditer(body):
                if rule_id == "assigned-secret" and PLACEHOLDER.match(m.group(1)):
                    continue
                # The path is the line above the hunk header; the line number is
                # the hunk's, which is enough to locate the commit.
                findings.append(f"{sha[:12]}: history: {rule_id} ({note})")
                break
    return findings, commits


# --- Round 04: the corners a `git ls-files` scan cannot see ------------------

ASSET_DIRS = ("runs", "dist")
ASSET_MAX_BYTES = 64 * 1024 * 1024  # an image or binary is still worth grepping
# Media and model blobs are large and cannot hold a shell password; scanning
# them wastes minutes and produces nothing.
ASSET_SKIP_SUFFIX = (".onnx", ".so", ".apk", ".mp4", ".mkv", ".jpg", ".jpeg",
                     ".png", ".webp", ".gz", ".zip", ".db", ".db-wal", ".db-shm")

# Files whose very name says "this holds a credential". Reported by --sensitive
# whether or not a pattern matched: a `.netrc` with a short password can slip
# through the shape rules, but the file has no business being in a repo.
SENSITIVE_NAME = re.compile(
    rb"(?i)(?:^|/)(?:"
    rb"\.env(?:\.[^/]*)?|\.netrc|_netrc|\.npmrc|\.pypirc|\.pgpass|\.my\.cnf|"
    rb"\.dockercfg|credentials(?:\.json)?|id_rsa|id_dsa|id_ecdsa|id_ed25519|"
    rb"[^/]*\.(?:pem|key|p12|pfx|kdbx|ovpn|jks|keystore)"
    rb")$"
)


def _walk_files(root: str):
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = [d for d in dirnames if d not in (".git", "node_modules", ".cache")]
        for fn in filenames:
            yield os.path.join(dirpath, fn).replace("\\", "/")


def scan_ignored(allow: set[tuple[str, str]], strict: bool) -> tuple[list[str], int]:
    """Git-ignored files: the one-off probe scripts, local configs and scratch
    notes that never reach a commit but do sit on the same disk and get copied
    into reports and archives."""
    findings: list[str] = []
    scanned = 0
    out = git("ls-files", "-z", "--others", "--ignored", "--exclude-standard")
    for raw in out.split(b"\0"):
        if not raw:
            continue
        name = raw.decode("utf-8", "replace")
        if name.endswith(ASSET_SKIP_SUFFIX) or name.endswith(SKIP_SUFFIX):
            continue
        try:
            if os.path.getsize(name) > MAX_FILE_BYTES:
                continue
            with open(name, "rb") as fh:
                data = fh.read()
        except OSError:
            continue
        if b"\0" in data[:4096]:
            continue
        scanned += 1
        findings.extend(scan_bytes(name, data, allow, strict))
    return findings, scanned


def scan_assets(allow: set[tuple[str, str]], strict: bool) -> tuple[list[str], int]:
    """Local release assets and probe output: `runs/` and `dist/`. Binaries are
    included on purpose — a password baked into a build with `-ldflags -X` or a
    shell script copied next to the binary is exactly the kind of leak a text
    scan of the repo misses."""
    findings: list[str] = []
    scanned = 0
    for root in ASSET_DIRS:
        if not os.path.isdir(root):
            continue
        for name in _walk_files(root):
            if name.endswith(ASSET_SKIP_SUFFIX):
                continue
            try:
                if os.path.getsize(name) > ASSET_MAX_BYTES:
                    continue
                with open(name, "rb") as fh:
                    data = fh.read()
            except OSError:
                continue
            scanned += 1
            findings.extend(scan_bytes(name, data, allow, strict))
    return findings, scanned


def scan_sensitive_names() -> tuple[list[str], int]:
    findings: list[str] = []
    seen = 0
    names = set()
    for args in (("ls-files", "-z"),
                 ("ls-files", "-z", "--others", "--exclude-standard"),
                 ("ls-files", "-z", "--others", "--ignored", "--exclude-standard")):
        for raw in git(*args).split(b"\0"):
            if raw:
                names.add(raw.decode("utf-8", "replace"))
    for name in sorted(names):
        if SENSITIVE_NAME.search(name.encode()):
            seen += 1
            findings.append(f"{name}: sensitive-file (a credential file type is present)")
    return findings, seen


def scan_docker(allow: set[tuple[str, str]], strict: bool) -> tuple[list[str], int]:
    """Local images built from this repo. `docker history` keeps the build
    commands, and a `ENV PASSWORD=...` or an `ARG` with a default shows up
    there even when the Dockerfile in the tree has been cleaned."""
    findings: list[str] = []
    scanned = 0
    try:
        listing = subprocess.run(
            ["docker", "images", "--format", "{{.Repository}}:{{.Tag}}"],
            capture_output=True, check=True, timeout=60,
        ).stdout.decode("utf-8", "replace")
    except (OSError, subprocess.SubprocessError):
        return ["docker: unavailable (the image sweep did not run)"], 0
    images = [line.strip() for line in listing.splitlines()
              if line.strip() and "kanjia" in line.lower()]
    for image in images:
        for args, label in (
            (["docker", "history", "--no-trunc", "--format", "{{.CreatedBy}}", image], "history"),
            (["docker", "inspect", "--format", "{{json .Config.Env}}", image], "env"),
        ):
            try:
                out = subprocess.run(args, capture_output=True, check=True,
                                     timeout=120).stdout
            except (OSError, subprocess.SubprocessError):
                findings.append(f"{image}: {label}: could not read")
                continue
            scanned += 1
            # Never print the line: the layer command *is* the secret when it
            # carries one. Name the image and the rule only.
            for rule_id, pattern, note in RULES:
                for m in pattern.finditer(out):
                    if rule_id == "assigned-secret" and PLACEHOLDER.match(m.group(1)):
                        continue
                    findings.append(f"{image}: {label}: {rule_id} ({note})")
                    break
    return findings, scanned


def check_hook() -> tuple[list[str], int]:
    """Is the pre-commit hook actually wired up? A hook file nobody enabled is
    documentation, not a gate — Round 03 shipped exactly that."""
    path = subprocess.run(["git", "config", "--get", "core.hooksPath"],
                          capture_output=True).stdout.decode().strip()
    findings: list[str] = []
    if not path:
        findings.append("git: core.hooksPath is unset — .githooks/pre-commit never runs")
    elif path.rstrip("/") not in (".githooks", "./.githooks"):
        findings.append(f"git: core.hooksPath is {path!r}, not .githooks")
    elif not os.path.exists(os.path.join(".githooks", "pre-commit")):
        findings.append("git: core.hooksPath points at .githooks but pre-commit is missing")
    return findings, 1


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--history", action="store_true")
    ap.add_argument("--strict", action="store_true")
    ap.add_argument("--staged", action="store_true")
    ap.add_argument("--ignored", action="store_true")
    ap.add_argument("--assets", action="store_true")
    ap.add_argument("--docker", action="store_true")
    ap.add_argument("--sensitive", action="store_true")
    ap.add_argument("--hook", action="store_true")
    ap.add_argument("--all", action="store_true",
                    help="ignored + assets + docker + sensitive + hook")
    args = ap.parse_args()
    if args.all:
        args.ignored = args.assets = args.docker = args.sensitive = args.hook = True

    try:
        git("rev-parse", "--git-dir")
    except Exception as exc:  # noqa: BLE001 - any failure means "cannot scan"
        print(f"check_secrets: not a git checkout ({exc})", file=sys.stderr)
        return 2

    allow = load_allow()
    findings: list[str] = []
    skipped: list[str] = []
    scanned = 0
    scope: list[str] = []
    try:
        if args.staged:
            f, n = scan_staged(allow, args.strict)
            scope.append("staged files")
        else:
            f, n = scan_tree(allow, args.strict)
            scope.append("working tree")
        findings.extend(f)
        scanned += n
        if args.ignored:
            f, n = scan_ignored(allow, args.strict)
            findings.extend(f)
            scanned += n
            scope.append("ignored files")
        if args.assets:
            f, n = scan_assets(allow, args.strict)
            findings.extend(f)
            scanned += n
            scope.append("assets")
        if args.sensitive:
            f, n = scan_sensitive_names()
            findings.extend(f)
            scanned += n
            scope.append("sensitive names")
        if args.docker:
            f, n = scan_docker(allow, args.strict)
            # A missing docker CLI is a SKIP, not a finding: the gate rule is
            # "a tool that is not there is never a PASS" — and it is not a FAIL
            # either, because nothing was scanned and nothing was found.
            skipped.extend(x for x in f if x.startswith("docker: unavailable"))
            findings.extend(x for x in f if not x.startswith("docker: unavailable"))
            scanned += n
            scope.append("docker images" if n else "docker images skipped")
        if args.hook:
            f, n = check_hook()
            findings.extend(f)
            scanned += n
            scope.append("pre-commit hook")
        if args.history:
            hist, commits = scan_history(allow, args.strict)
            findings.extend(hist)
            scope.append(f"{commits} commits")
    except Exception as exc:  # noqa: BLE001
        print(f"check_secrets: scan failed: {exc}", file=sys.stderr)
        return 2

    label = " + ".join(scope)
    for s in skipped:
        print(f"check_secrets: SKIP {s}")
    if findings:
        print(f"check_secrets: {len(findings)} finding(s) in {label}")
        for f in findings:
            print(f"  {f}")
        print("check_secrets: remove the value (use an environment variable), or "
              f"add an entry to {ALLOW_FILE} if it is a reviewed fixture.")
        return 1
    print(f"check_secrets: {scanned} item(s) scanned ({label}), no findings")
    return 0


if __name__ == "__main__":
    sys.exit(main())
