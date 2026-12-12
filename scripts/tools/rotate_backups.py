#!/usr/bin/env python3
"""Rotate automatic database backups without ever deleting a needed restore point.

Round 18 lost every automatic backup because the old shell loop matched
newline-joined names with `case " $KEEP " in *" $f "*)`: a name surrounded by
newlines never matches a pattern that requires spaces, so both "kept" files
were deleted too (KJ-R18-004). This tool replaces that logic.

Design rules, in order of importance:

1. Dry run is the default. Deleting needs --apply.
2. The protection set is built from structured data, never from string
   matching: the newest valid file, the newest file per version, files whose
   index entry carries a protected purpose, and every file the index marks as
   the restore point of a rollback image.
3. Anything unexpected stops the run: unreadable directory, symlink, path
   outside the root, zero-byte file, failed integrity check, missing table,
   empty protection set, or a plan that would leave fewer than --min valid
   files.
4. Deletion is one exact path at a time, re-validated immediately before the
   unlink, and the run stops at the first failure. Nothing is deleted by
   wildcard.

Usage:
  rotate_backups.py --root DIR [--apply] [--keep N] [--min N]
  rotate_backups.py --root DIR --create --src DB --version V --commit C --purpose P
"""

import argparse
import hashlib
import io
import json
import os
import sqlite3
import sys
import time

NAME_PREFIX = "kanjia-"
NAME_SUFFIX = ".db"
INDEX_NAME = "index.json"

# Purposes that must never be rotated away, even when they are old.
PROTECTED_PURPOSES = {"pre-upgrade", "rollback", "manual", "disaster-recovery"}

REQUIRED_TABLES = ("cameras", "segments", "lenses")


class Refused(Exception):
    """A condition that must stop the run before anything is deleted."""


def sha256_of(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def load_index(root):
    path = os.path.join(root, INDEX_NAME)
    if not os.path.exists(path):
        return {}
    try:
        with io.open(path, encoding="utf-8") as fh:
            data = json.load(fh)
    except Exception as exc:  # noqa: BLE001 - any problem must stop the run
        raise Refused("index unreadable: %s" % exc)
    if not isinstance(data, dict) or not isinstance(data.get("files", {}), dict):
        raise Refused("index has an unexpected shape")
    return data


def save_index(root, index):
    path = os.path.join(root, INDEX_NAME)
    tmp = path + ".tmp"
    with io.open(tmp, "w", encoding="utf-8", newline="\n") as fh:
        json.dump(index, fh, ensure_ascii=False, indent=2, sort_keys=True)
        fh.write("\n")
    os.replace(tmp, path)


def inspect_db(path):
    """Return a description dict, or raise Refused when the file is not usable."""
    if os.path.islink(path):
        raise Refused("symlink: %s" % path)
    size = os.path.getsize(path)
    if size <= 0:
        raise Refused("zero bytes: %s" % path)
    try:
        conn = sqlite3.connect("file:%s?mode=ro" % path, uri=True)
        try:
            check = conn.execute("pragma integrity_check").fetchone()[0]
            if check != "ok":
                raise Refused("integrity check failed: %s (%s)" % (path, check))
            names = {row[0] for row in conn.execute(
                "select name from sqlite_master where type='table'")}
            missing = [t for t in REQUIRED_TABLES if t not in names]
            if missing:
                raise Refused("missing tables %s in %s" % (",".join(missing), path))
            cameras = conn.execute("select count(*) from cameras").fetchone()[0]
            segments = conn.execute("select count(*) from segments").fetchone()[0]
        finally:
            conn.close()
    except Refused:
        raise
    except Exception as exc:  # noqa: BLE001
        raise Refused("cannot read %s: %s" % (path, exc))
    return {"size": size, "cameras": cameras, "segments": segments}


def list_backups(root):
    if os.path.islink(root):
        raise Refused("backup root is a symlink: %s" % root)
    root_real = os.path.realpath(root)
    if not os.path.isdir(root_real):
        raise Refused("backup root is not a directory: %s" % root)
    try:
        names = sorted(os.listdir(root_real))
    except OSError as exc:
        raise Refused("cannot list %s: %s" % (root_real, exc))
    files = []
    for name in names:
        if not (name.startswith(NAME_PREFIX) and name.endswith(NAME_SUFFIX)):
            continue
        path = os.path.join(root_real, name)
        if os.path.islink(path) or not os.path.isfile(path):
            raise Refused("unexpected entry in the backup root: %s" % path)
        if os.path.dirname(os.path.realpath(path)) != root_real:
            raise Refused("path escapes the backup root: %s" % path)
        files.append(path)
    return root_real, files


def build_plan(root, keep, minimum):
    root_real, paths = list_backups(root)
    index = load_index(root_real)
    described = []
    for path in paths:
        info = inspect_db(path)
        entry = index.get("files", {}).get(os.path.basename(path), {})
        info.update({
            "path": path,
            "name": os.path.basename(path),
            "mtime": os.path.getmtime(path),
            "version": entry.get("version", ""),
            "purpose": entry.get("purpose", "automatic"),
        })
        described.append(info)

    if not described:
        return root_real, index, described, [], []

    described.sort(key=lambda d: (d["mtime"], d["name"]), reverse=True)

    protected = {}
    protected[described[0]["name"]] = "newest valid restore point"
    seen_versions = set()
    for item in described:
        version = item["version"] or "unknown"
        if version not in seen_versions:
            seen_versions.add(version)
            protected.setdefault(item["name"], "newest for version %s" % version)
    for item in described:
        if item["purpose"] in PROTECTED_PURPOSES:
            protected.setdefault(item["name"], "purpose=%s" % item["purpose"])

    keep_names = {d["name"] for d in described[:keep]}
    candidates = [d for d in described
                  if d["name"] not in protected and d["name"] not in keep_names]

    if not protected:
        raise Refused("protection set is empty")
    remaining = [d for d in described if d["name"] not in {c["name"] for c in candidates}]
    if candidates and len(remaining) < minimum:
        raise Refused("plan would leave %d valid backups, minimum is %d"
                      % (len(remaining), minimum))
    for cand in candidates:
        if cand["name"] in protected:
            raise Refused("candidate intersects the protection set: %s" % cand["name"])
    return root_real, index, described, protected, candidates


def cmd_rotate(args):
    root, index, described, protected, candidates = build_plan(
        args.root, args.keep, args.min_valid)
    print("backup root: %s" % root)
    print("valid backups: %d, keep=%d, minimum=%d" % (len(described), args.keep, args.min_valid))
    for item in described:
        mark = "PROTECT" if item["name"] in protected else "candidate"
        why = protected.get(item["name"], "")
        print("  %-8s %s  %d B  cameras=%d segments=%d  %s"
              % (mark, item["name"], item["size"], item["cameras"], item["segments"], why))
    if not candidates:
        print("nothing to delete")
        return 0
    if not args.apply:
        print("dry run: %d file(s) would be deleted; re-run with --apply" % len(candidates))
        return 0

    deleted = []
    for cand in candidates:
        # Re-validate right before the unlink: the file may have changed.
        inspect_db(cand["path"])
        try:
            os.unlink(cand["path"])
        except OSError as exc:
            print("FAILED to delete %s: %s" % (cand["path"], exc))
            print("stopped; deleted so far: %s" % (deleted or "none"))
            return 1
        deleted.append(cand["name"])
        index.get("files", {}).pop(cand["name"], None)
        print("deleted %s" % cand["name"])

    remaining = [p for p in list_backups(root)[1]]
    for path in remaining:
        inspect_db(path)
    if len(remaining) < args.min_valid:
        raise Refused("after deletion only %d valid backups remain" % len(remaining))
    save_index(root, index)
    print("remaining valid backups: %d" % len(remaining))
    return 0


def cmd_create(args):
    root = os.path.realpath(args.root)
    if not os.path.isdir(root):
        raise Refused("backup root is not a directory: %s" % root)
    if not os.path.isfile(args.src):
        raise Refused("source database missing: %s" % args.src)
    stamp = time.strftime("%Y%m%d-%H%M%S")
    name = "%s%s%s" % (NAME_PREFIX, stamp, NAME_SUFFIX)
    dest = os.path.join(root, name)
    if os.path.exists(dest):
        raise Refused("refusing to overwrite %s" % dest)
    tmp = dest + ".partial"
    if os.path.exists(tmp):
        raise Refused("temporary file already exists: %s" % tmp)
    conn = sqlite3.connect("file:%s?mode=ro" % args.src, uri=True)
    try:
        conn.execute("vacuum into ?", (tmp,))
    except Exception as exc:  # noqa: BLE001
        if os.path.exists(tmp):
            os.unlink(tmp)
        raise Refused("vacuum into failed: %s" % exc)
    finally:
        conn.close()
    try:
        info = inspect_db(tmp)
    except Refused:
        if os.path.exists(tmp):
            os.unlink(tmp)
        raise
    os.replace(tmp, dest)
    index = load_index(root)
    index.setdefault("files", {})[name] = {
        "version": args.version,
        "commit": args.commit,
        "purpose": args.purpose,
        "created_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        "sha256": sha256_of(dest),
        "size": info["size"],
        "cameras": info["cameras"],
        "segments": info["segments"],
    }
    save_index(root, index)
    print("created %s (%d B, cameras=%d, segments=%d, purpose=%s)"
          % (dest, info["size"], info["cameras"], info["segments"], args.purpose))
    return 0


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--root", required=True)
    ap.add_argument("--apply", action="store_true", help="actually delete (default is a dry run)")
    ap.add_argument("--keep", type=int, default=2)
    ap.add_argument("--min-valid", type=int, default=None,
                    help="minimum valid restore points to leave; defaults to --keep")
    ap.add_argument("--create", action="store_true")
    ap.add_argument("--src", help="database to copy with VACUUM INTO")
    ap.add_argument("--version", default="")
    ap.add_argument("--commit", default="")
    ap.add_argument("--purpose", default="automatic")
    args = ap.parse_args(argv)
    try:
        if args.create:
            return cmd_create(args)
        if args.min_valid is None:
            args.min_valid = args.keep
        return cmd_rotate(args)
    except Refused as exc:
        print("REFUSED: %s" % exc)
        return 2


if __name__ == "__main__":
    sys.exit(main())
