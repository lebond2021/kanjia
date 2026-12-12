#!/usr/bin/env python3
"""Regression tests for scripts/tools/rotate_backups.py (KJ-R18-004).

Plain Python, no test framework: `py -3 scripts/tools/test_rotate_backups.py`.
Every case asserts two things: the tool's exit code, and that every file the
protection set claims to keep is still on disk afterwards.
"""

import io
import json
import os
import shutil
import sqlite3
import sys
import tempfile
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import rotate_backups as rb  # noqa: E402

FAILURES = []


def check(name, cond, detail=""):
    if cond:
        print("  ok   %s" % name)
    else:
        print("  FAIL %s %s" % (name, detail))
        FAILURES.append(name)


def make_db(path, cameras=5, segments=100, with_lenses=True):
    conn = sqlite3.connect(path)
    conn.execute("create table cameras (id text primary key)")
    conn.execute("create table segments (id integer primary key, lens text)")
    if with_lenses:
        conn.execute("create table lenses (id text primary key)")
    conn.executemany("insert into cameras values (?)", [("c%d" % i,) for i in range(cameras)])
    conn.executemany("insert into segments (lens) values (?)", [("c0",)] * segments)
    conn.commit()
    conn.close()


def touch(path, mtime):
    os.utime(path, (mtime, mtime))


def run(args):
    return rb.main(args)


def case(fn):
    print(fn.__name__)
    tmp = tempfile.mkdtemp(prefix="kjrot-")
    try:
        fn(tmp)
    finally:
        shutil.rmtree(tmp, ignore_errors=True)
    return fn


@case
def test_original_incident_input(tmp):
    """The Round 18 input: three backups, keep the two newest. None of them may vanish."""
    names = ["kanjia-20261212-000143.db", "kanjia-20261212-012216.db", "kanjia-20261212-234354.db"]
    base = time.time() - 86400
    for i, n in enumerate(names):
        p = os.path.join(tmp, n)
        make_db(p)
        touch(p, base + i * 3600)
    rc = run(["--root", tmp, "--keep", "2", "--apply"])
    check("exit 0", rc == 0, rc)
    check("newest kept", os.path.exists(os.path.join(tmp, names[2])))
    check("second kept", os.path.exists(os.path.join(tmp, names[1])))
    check("oldest rotated", not os.path.exists(os.path.join(tmp, names[0])))


@case
def test_zero_files(tmp):
    rc = run(["--root", tmp, "--apply"])
    check("empty root is a no-op", rc == 0, rc)


@case
def test_one_file(tmp):
    p = os.path.join(tmp, "kanjia-20261212-000143.db")
    make_db(p)
    rc = run(["--root", tmp, "--apply"])
    check("single backup: no candidates, no refusal", rc == 0, rc)
    check("single backup kept", os.path.exists(p))


@case
def test_many_files_keep_two(tmp):
    base = time.time() - 86400
    paths = []
    for i in range(6):
        p = os.path.join(tmp, "kanjia-2026121%d-00000%d.db" % (i, i))
        make_db(p)
        touch(p, base + i * 60)
        paths.append(p)
    rc = run(["--root", tmp, "--keep", "2", "--apply"])
    check("exit 0", rc == 0, rc)
    check("newest two survive", all(os.path.exists(p) for p in paths[-2:]))
    check("four older removed", not any(os.path.exists(p) for p in paths[:-2]))


@case
def test_names_with_spaces(tmp):
    base = time.time() - 86400
    a = os.path.join(tmp, "kanjia-2026 01 01-000000.db")
    b = os.path.join(tmp, "kanjia-2026 01 02-000000.db")
    for p, t in ((a, base), (b, base + 60)):
        make_db(p)
        touch(p, t)
    rc = run(["--root", tmp, "--keep", "1", "--min-valid", "1", "--apply"])
    check("space names handled", rc == 0, rc)
    check("newest survives", os.path.exists(b))
    check("older removed", not os.path.exists(a))


@case
def test_zero_byte_file_refuses(tmp):
    p = os.path.join(tmp, "kanjia-20261212-000143.db")
    open(p, "wb").close()
    rc = run(["--root", tmp, "--apply"])
    check("zero-byte file refuses the run", rc == 2, rc)
    check("file untouched", os.path.exists(p))


@case
def test_corrupt_file_refuses(tmp):
    p = os.path.join(tmp, "kanjia-20261212-000143.db")
    with open(p, "wb") as fh:
        fh.write(b"not a database")
    rc = run(["--root", tmp, "--apply"])
    check("corrupt file refuses", rc == 2, rc)
    check("file untouched", os.path.exists(p))


@case
def test_missing_table_refuses(tmp):
    p = os.path.join(tmp, "kanjia-20261212-000143.db")
    make_db(p, with_lenses=False)
    rc = run(["--root", tmp, "--apply"])
    check("incompatible schema refuses", rc == 2, rc)


@case
def test_symlink_refuses(tmp):
    real = os.path.join(tmp, "kanjia-20261212-000143.db")
    make_db(real)
    link = os.path.join(tmp, "kanjia-20261212-000144.db")
    try:
        os.symlink(real, link)
    except (OSError, NotImplementedError):
        # Windows without the symlink privilege: a directory with a backup name
        # exercises the same "not a regular file" refusal.
        os.mkdir(link)
        rc = run(["--root", tmp, "--apply"])
        check("non-regular entry refuses", rc == 2, rc)
        check("target untouched", os.path.exists(real))
        return
    rc = run(["--root", tmp, "--apply"])
    check("symlink refuses", rc == 2, rc)
    check("target untouched", os.path.exists(real))


@case
def test_corrupt_index_refuses(tmp):
    p = os.path.join(tmp, "kanjia-20261212-000143.db")
    make_db(p)
    with io.open(os.path.join(tmp, "index.json"), "w", encoding="utf-8") as fh:
        fh.write("{not json")
    rc = run(["--root", tmp, "--apply"])
    check("corrupt index refuses", rc == 2, rc)
    check("backup untouched", os.path.exists(p))


@case
def test_purpose_is_protected(tmp):
    base = time.time() - 86400
    old = os.path.join(tmp, "kanjia-20261201-000000.db")
    mid = os.path.join(tmp, "kanjia-20261210-000000.db")
    new = os.path.join(tmp, "kanjia-20261212-000000.db")
    for p, t in ((old, base), (mid, base + 3600), (new, base + 7200)):
        make_db(p)
        touch(p, t)
    index = {"files": {os.path.basename(old): {"purpose": "pre-upgrade", "version": "v0.36.19"}}}
    with io.open(os.path.join(tmp, "index.json"), "w", encoding="utf-8") as fh:
        json.dump(index, fh)
    rc = run(["--root", tmp, "--keep", "2", "--apply"])
    check("exit 0", rc == 0, rc)
    check("pre-upgrade point survives", os.path.exists(old))


@case
def test_insufficient_restore_points_refuses(tmp):
    base = time.time() - 86400
    paths = []
    for i in range(3):
        p = os.path.join(tmp, "kanjia-2026121%d-000000.db" % i)
        make_db(p)
        touch(p, base + i * 60)
        paths.append(p)
    rc = run(["--root", tmp, "--keep", "1", "--min-valid", "3", "--apply"])
    check("refuses to drop below the minimum", rc == 2, rc)
    check("nothing deleted", all(os.path.exists(p) for p in paths))


@case
def test_delete_failure_stops_and_keeps_protection(tmp):
    base = time.time() - 86400
    old = os.path.join(tmp, "kanjia-20261210-000000.db")
    new = os.path.join(tmp, "kanjia-20261212-000000.db")
    for p, t in ((old, base), (new, base + 3600)):
        make_db(p)
        touch(p, t)
    real_unlink = os.unlink

    def failing_unlink(path, *a, **kw):
        raise OSError("simulated failure")

    os.unlink = failing_unlink
    try:
        rc = run(["--root", tmp, "--keep", "1", "--apply"])
    finally:
        os.unlink = real_unlink
    check("delete failure returns 1", rc == 1, rc)
    check("protected file still exists", os.path.exists(new))
    check("candidate still exists", os.path.exists(old))


@case
def test_repeat_run_is_stable(tmp):
    base = time.time() - 86400
    for i in range(3):
        p = os.path.join(tmp, "kanjia-2026121%d-000000.db" % i)
        make_db(p)
        touch(p, base + i * 60)
    check("first run ok", run(["--root", tmp, "--keep", "2", "--apply"]) == 0)
    check("second run ok", run(["--root", tmp, "--keep", "2", "--apply"]) == 0)
    check("two remain", len([n for n in os.listdir(tmp) if n.endswith(".db")]) == 2)


@case
def test_create_then_rotate(tmp):
    src = os.path.join(tmp, "live.db")
    make_db(src, cameras=5, segments=9696)
    rc = run(["--root", tmp, "--create", "--src", src, "--version", "v0.36.20",
              "--commit", "278c92e", "--purpose", "automatic"])
    check("create ok", rc == 0, rc)
    made = [n for n in os.listdir(tmp) if n.startswith("kanjia-") and n.endswith(".db")]
    check("one backup created", len(made) == 1, made)
    index = json.load(io.open(os.path.join(tmp, "index.json"), encoding="utf-8"))
    entry = index["files"][made[0]]
    check("index records the version", entry["version"] == "v0.36.20", entry)
    check("index records the purpose", entry["purpose"] == "automatic", entry)
    check("index records sha256", len(entry["sha256"]) == 64, entry.get("sha256"))
    check("index records segments", entry["segments"] == 9696, entry)


@case
def test_create_refuses_overwrite(tmp):
    src = os.path.join(tmp, "live.db")
    make_db(src)
    stamp = time.strftime("%Y%m%d-%H%M%S")
    existing = os.path.join(tmp, "kanjia-%s.db" % stamp)
    make_db(existing)
    rc = run(["--root", tmp, "--create", "--src", src, "--version", "v1", "--purpose", "automatic"])
    check("refuses to overwrite", rc == 2, rc)
    check("existing file untouched", os.path.exists(existing))


@case
def test_create_from_corrupt_source_leaves_nothing(tmp):
    src = os.path.join(tmp, "live.db")
    with open(src, "wb") as fh:
        fh.write(b"garbage")
    rc = run(["--root", tmp, "--create", "--src", src, "--version", "v1", "--purpose", "automatic"])
    check("create fails", rc == 2, rc)
    leftovers = [n for n in os.listdir(tmp) if n.startswith("kanjia-")]
    check("no partial file left", leftovers == [], leftovers)


@case
def test_create_failure_means_no_deletion(tmp):
    """1 existing backup + a failed second creation must not delete the first."""
    old = os.path.join(tmp, "kanjia-20261210-000000.db")
    make_db(old)
    touch(old, time.time() - 86400)
    src = os.path.join(tmp, "live.db")
    with open(src, "wb") as fh:
        fh.write(b"garbage")
    check("create fails as expected", run(["--root", tmp, "--create", "--src", src,
                                           "--version", "v1", "--purpose", "automatic"]) == 2)
    check("existing backup still there", os.path.exists(old))
    check("nothing else created", [n for n in os.listdir(tmp)
                                   if n.startswith("kanjia-") and n.endswith(".db")] == [os.path.basename(old)])


def main():
    print("%d case(s)" % len([k for k in globals() if k.startswith("test_")]))
    print("")
    if FAILURES:
        print("FAILED: %s" % ", ".join(FAILURES))
        return 1
    print("all cases passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
