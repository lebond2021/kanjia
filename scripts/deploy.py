#!/usr/bin/env python3
"""Deploy kanjiad to the fnOS NAS and smoke-test it.

Usage:
    py -3 scripts/deploy.py --host 192.168.50.20 --user nick \
        --binary dist/kanjiad-linux-amd64 --password <pw> [--restart]
    py -3 scripts/deploy.py --password <pw> --docker [--tag v0.1.8]

It copies the binary to <remote>/bin/kanjiad, writes a default config when
missing, then starts it one of three ways: --docker rebuilds the Compose image
and restarts the container, --service uses the systemd unit, and the default
runs it with setsid+nohup. Finally it waits for /api/health and prints the
version plus the log tail, curl'ed from the NAS itself.
"""

from __future__ import annotations

import argparse
import getpass
import os
import sys
import time

import paramiko

REMOTE_ROOT = "/vol5/1000/kanjia"
REMOTE_BIN = f"{REMOTE_ROOT}/bin/kanjiad"
REMOTE_CONF = f"{REMOTE_ROOT}/config.yaml"
REMOTE_LOG = f"{REMOTE_ROOT}/kanjiad.log"


def connect(args):
    ssh = paramiko.SSHClient()
    ssh.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    ssh.connect(args.host, username=args.user, password=args.password, timeout=20)
    return ssh


def run(ssh, cmd: str, sudo: bool = False, timeout: int = 120, reconnect=None):
    """Run a command, reconnecting once if the transport dropped.

    Starting the daemon with setsid from a channel can close the session, so
    every later call goes through here.

    The sudo password is written to the channel's stdin instead of being pasted
    into the command line: a password inside the command string is visible in
    `ps` on the host for as long as the command runs, and it also ends up in the
    shell history of any login shell that records it.
    """
    if sudo:
        cmd = f"sudo -S -p '' bash -lc {cmd!r}"
    else:
        cmd = f"bash -lc {cmd!r}"
    try:
        stdin, out, err = ssh.exec_command(cmd, timeout=timeout)
    except Exception:
        if reconnect is None:
            raise
        ssh = reconnect()
        stdin, out, err = ssh.exec_command(cmd, timeout=timeout)
    if sudo:
        stdin.write(os.environ.get("KANJIA_SUDO_PASS", "") + "\n")
        stdin.flush()
    stdout = out.read().decode("utf-8", "replace")
    stderr = err.read().decode("utf-8", "replace")
    code = out.channel.recv_exit_status()
    return code, stdout.strip(), stderr.strip()


def install_docker_files(ssh, rc) -> int:
    """Put the compose files on the host.

    The build context is the install root, so `.dockerignore` belongs there
    (Docker only reads the ignore file at the context root) while the compose
    file and Dockerfile live in <root>/docker.
    """
    here = os.path.dirname(os.path.abspath(__file__))
    local_dir = os.path.abspath(os.path.join(here, "..", "deploy", "docker"))
    remote_dir = f"{REMOTE_ROOT}/docker"
    code, out, err = run(ssh, f"mkdir -p {remote_dir}", sudo=True, reconnect=rc)
    if code != 0:
        print("mkdir docker dir failed:", out, err, file=sys.stderr)
        return 1

    sftp = ssh.open_sftp()
    for name in ("Dockerfile", "docker-compose.yml", ".dockerignore", "entrypoint.sh"):
        sftp.put(os.path.join(local_dir, name), f"/tmp/kj-{name}")
    sftp.close()

    code, out, err = run(
        ssh,
        f"install -m 0644 /tmp/kj-Dockerfile {remote_dir}/Dockerfile && "
        f"install -m 0644 /tmp/kj-docker-compose.yml {remote_dir}/docker-compose.yml && "
        f"install -m 0755 /tmp/kj-entrypoint.sh {remote_dir}/entrypoint.sh && "
        # Docker only reads the ignore file at the build-context root, and the
        # context here is the install root (context: .. next to the compose file).
        f"install -m 0644 /tmp/kj-.dockerignore {REMOTE_ROOT}/.dockerignore && "
        "rm -f /tmp/kj-Dockerfile /tmp/kj-docker-compose.yml /tmp/kj-entrypoint.sh /tmp/kj-.dockerignore",
        sudo=True, reconnect=rc,
    )
    if code != 0:
        print("install docker files failed:", out, err, file=sys.stderr)
        return 1
    print("compose files ->", remote_dir)
    return 0


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default="192.168.50.20")
    ap.add_argument("--user", default="nick")
    # Prefer the environment: a password passed as an argument is recorded in the
    # shell history and is readable from `ps` by every user on the machine while
    # the command runs.
    ap.add_argument("--password", default="", help="discouraged; prefer KANJIA_SSH_PASS or the prompt")
    ap.add_argument("--binary", default="dist/kanjiad-linux-amd64")
    ap.add_argument("--restart", action="store_true")
    ap.add_argument("--skip-upload", action="store_true")
    ap.add_argument("--service", action="store_true", help="install/enable the systemd unit and use it to run")
    ap.add_argument("--docker", action="store_true", help="rebuild the image and restart the compose service")
    ap.add_argument("--tag", default="latest", help="image tag for --docker (default: latest)")
    args = ap.parse_args()

    if args.password:
        print("warning: --password is visible in shell history and in `ps`; "
              "use KANJIA_SSH_PASS or the prompt instead", file=sys.stderr)
    args.password = args.password or os.environ.get("KANJIA_SSH_PASS", "")
    if not args.password and sys.stdin.isatty():
        args.password = getpass.getpass(f"password for {args.user}@{args.host}: ")
    if not args.password:
        print("missing password: set KANJIA_SSH_PASS or run interactively", file=sys.stderr)
        return 2
    os.environ["KANJIA_SUDO_PASS"] = args.password

    ssh = connect(args)
    rc = lambda: connect(args)  # one-shot reconnector after the session drops

    if not args.skip_upload:
        local = os.path.abspath(args.binary)
        if not os.path.exists(local):
            print(f"binary not found: {local}", file=sys.stderr)
            return 2
        sftp = ssh.open_sftp()
        tmp = "/tmp/kanjiad.upload"
        print(f"uploading {local} ({os.path.getsize(local)/1048576:.1f} MB) -> {tmp}")
        sftp.put(local, tmp)
        sftp.close()

    code, out, err = run(ssh, f"mkdir -p {REMOTE_ROOT}/bin", sudo=True)
    if code != 0:
        print("mkdir failed:", code, out, err, file=sys.stderr)
        return 1

    if not args.skip_upload:
        code, out, err = run(ssh, f"install -m 0755 /tmp/kanjiad.upload {REMOTE_BIN} && rm -f /tmp/kanjiad.upload", sudo=True)
        if code != 0:
            print("install failed:", code, out, err, file=sys.stderr)
            return 1
        print("installed ->", REMOTE_BIN)

    code, out, _ = run(ssh, f"test -f {REMOTE_CONF} && echo yes || echo no")
    if out == "no":
        conf = (
            "data_dir: /vol5/1000/kanjia\n"
            "http:\n  addr: \":8600\"\n"
            "rtsp:\n  enabled: true\n  addr: \":8654\"\n"
            "log:\n  level: info\n  format: text\n"
        )
        sftp = ssh.open_sftp()
        with sftp.file("/tmp/kanjia.config.yaml", "w") as fh:
            fh.write(conf)
        sftp.close()
        code, out, err = run(ssh, f"install -m 0600 /tmp/kanjia.config.yaml {REMOTE_CONF}", sudo=True)
        if code != 0:
            print("config write failed:", code, out, err, file=sys.stderr)
            return 1
        print("wrote", REMOTE_CONF)

    if args.docker:
        if install_docker_files(ssh, rc) != 0:
            return 1
        # systemd and compose would fight for :8600.
        run(ssh, "systemctl stop kanjia.service 2>/dev/null || true", sudo=True, reconnect=rc)
        run(ssh, "systemctl disable kanjia.service 2>/dev/null || true", sudo=True, reconnect=rc)
        cmd = f"cd {REMOTE_ROOT}/docker && KANJIA_TAG={args.tag} docker compose up -d --build"
        if args.restart:
            cmd += " --force-recreate"
        print("building image and restarting the service (this takes a few minutes)")
        code, out, err = run(ssh, cmd, sudo=True, timeout=900, reconnect=rc)
        tail = "\n".join((out + "\n" + err).strip().splitlines()[-12:])
        print(tail)
        if code != 0:
            print("compose up failed:", code, file=sys.stderr)
            return 1
        code, out, err = run(ssh, f"cd {REMOTE_ROOT}/docker && docker compose ps", sudo=True, reconnect=rc)
        print("compose ps:\n" + (out or err))
    elif args.service:
        unit_local = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "deploy", "kanjia.service")
        sftp = ssh.open_sftp()
        sftp.put(os.path.abspath(unit_local), "/tmp/kanjia.service")
        sftp.close()
        code, out, err = run(
            ssh,
            "install -m 0644 /tmp/kanjia.service /etc/systemd/system/kanjia.service && "
            "systemctl daemon-reload && systemctl enable kanjia.service",
            sudo=True, reconnect=rc,
        )
        print("unit installed:", out or err)
        # A nohup instance from an earlier run would hold :8600.
        run(ssh, "pkill -f '/bin/kanjiad -config' || true", sudo=True, reconnect=rc)
        time.sleep(1)
        code, out, err = run(ssh, "systemctl restart kanjia.service && sleep 2 && systemctl is-active kanjia.service",
                             sudo=True, reconnect=rc)
        print("systemctl:", out or err)
    else:
        code, out, _ = run(ssh, "pgrep -af kanjiad || true", reconnect=rc)
        running = "kanjiad" in out
        if args.restart and running:
            run(ssh, "pkill -f '/bin/kanjiad' || true", sudo=True, reconnect=rc)
            time.sleep(1)
            running = False

        if not running:
            cmd = (
                f"cd {REMOTE_ROOT} && "
                f"setsid nohup {REMOTE_BIN} -config {REMOTE_CONF} >> {REMOTE_LOG} 2>&1 < /dev/null & "
                "sleep 2; pgrep -af kanjiad"
            )
            code, out, err = run(ssh, cmd, sudo=True, reconnect=rc)
            print("started:", out or err)
        else:
            print("already running:", out)

    # The daemon inherits the channel; start a clean connection for probing.
    try:
        ssh.close()
    except Exception:
        pass
    ssh = rc()
    time.sleep(1.5)
    healthy = False
    for _ in range(20):
        code, out, err = run(ssh, "curl -sS --max-time 3 http://127.0.0.1:8600/api/health", reconnect=rc)
        if code == 0 and '"ok"' in out:
            healthy = True
            break
        time.sleep(1.5)
    if not healthy:
        print("health check did not come up; logs follow", file=sys.stderr)
    for path in ("/api/health", "/api/version"):
        code, out, err = run(ssh, f"curl -sS --max-time 5 http://127.0.0.1:8600{path}", reconnect=rc)
        print(f"GET {path} -> {out or err}")

    if args.docker:
        code, out, _ = run(ssh, "docker logs --tail 25 kanjia 2>&1", sudo=True, reconnect=rc)
    else:
        code, out, _ = run(ssh, f"tail -n 25 {REMOTE_LOG}", reconnect=rc)
    print("--- log tail ---")
    print(out)

    code, out, _ = run(ssh, f"cat {REMOTE_ROOT}/initial-admin.txt 2>/dev/null || echo '(no initial-admin.txt)'", sudo=True, reconnect=rc)
    print("--- initial admin ---")
    print(out)
    return 0


if __name__ == "__main__":
    sys.exit(main())
