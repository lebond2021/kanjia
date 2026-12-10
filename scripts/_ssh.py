#!/usr/bin/env python3
"""Shared SSH helper for the maintenance scripts.

Why this file exists
--------------------
The old scripts built a shell pipeline that echoed the password into `sudo -S`
as part of the remote command string. On the host that string is visible to every
user through `ps`, so the password leaked to anyone with a shell — and it also
ended up in shell history and in logs that echo the command. Here the password
travels on the channel's stdin instead: `sudo -S` reads it from the same stream,
and nothing on the host ever holds it as an argument.

`exec_sudo` returns (stdout, stderr) as bytes. It never prints the password and
never puts it into an exception message.
"""
from __future__ import annotations

import shlex
from typing import Tuple

import paramiko


def connect(host: str, user: str, password: str, timeout: int = 20) -> paramiko.SSHClient:
    client = paramiko.SSHClient()
    client.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    client.connect(host, username=user, password=password, timeout=timeout)
    return client


def exec_sudo(
    client: paramiko.SSHClient,
    password: str,
    cmd: str,
    *,
    sudo: bool = True,
    timeout: int = 300,
) -> Tuple[bytes, bytes]:
    """Run `cmd` on the remote host, optionally through sudo, without echoing
    the password anywhere it can be read by another process."""
    if not sudo:
        _, out, err = client.exec_command(cmd, timeout=timeout)
        return out.read(), err.read()

    # -p '' so sudo does not print a prompt we would then have to scrape.
    remote = f"sudo -S -p '' bash -lc {shlex.quote(cmd)}"
    _, out, err = client.exec_command(remote, timeout=timeout)
    stdin = out.channel.makefile_stdin("wb", -1)
    stdin.write(password.encode() + b"\n")
    stdin.flush()
    stdout = out.read()
    stderr = err.read()
    try:
        stdin.close()
    except Exception:  # noqa: BLE001 - the channel may already be closed
        pass
    return stdout, stderr
