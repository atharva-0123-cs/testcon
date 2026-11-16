#!/usr/bin/env python3
"""Shared helpers for Pika integration tests."""

import json
import os
import pwd
import shutil
import signal
import subprocess
import sys
import tempfile
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PIKA = "./bin/pika"


class Failure(Exception):
    pass


class Harness:
    def __init__(self, prefix):
        self.prefix = prefix
        self.passes = 0
        self.names = []
        self.volumes = []
        self.networks = []
        self.tmp = Path(tempfile.mkdtemp(prefix=f"pika-{prefix}-"))
        os.chdir(ROOT)
        signal.signal(signal.SIGTERM, lambda *_: sys.exit(1))
        if not Path(PIKA).is_file():
            raise Failure("bin/pika is missing; run make build")

    def pika(self, *args):
        argv = [PIKA, *(str(a) for a in args)]
        return subprocess.run(
            argv,
            cwd=ROOT,
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )

    def must(self, message, *args):
        proc = self.pika(*args)
        if proc.returncode != 0:
            detail = (proc.stderr or proc.stdout or f"exit {proc.returncode}").strip()
            raise Failure(f"{message}: {detail}")
        return proc

    def go_build(self, message, output, package):
        env = os.environ.copy()
        env["CGO_ENABLED"] = "0"
        proc = subprocess.run(
            ["go", "build", "-o", str(output), package],
            cwd=ROOT,
            env=env,
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )
        if proc.returncode != 0:
            detail = (proc.stderr or proc.stdout or f"exit {proc.returncode}").strip()
            raise Failure(f"{message}: {detail}")
        return proc

    def name(self, suffix):
        return f"pika-{self.prefix}-{os.getpid()}-{suffix}"

    def ok(self, message):
        self.passes += 1
        print(f"ok {self.passes} - {message}", flush=True)

    def fail(self, message):
        raise Failure(message)

    def image_rows(self, command=("images",)):
        proc = self.must("list images", *command)
        rows = []
        for line in proc.stdout.splitlines():
            fields = line.split()
            if len(fields) >= 5 and fields[0] != "REPOSITORY":
                rows.append(fields)
        return rows

    def has_image(self, repository, tag, command=("images",)):
        return any(row[0] == repository and row[1] == tag for row in self.image_rows(command))

    def image_id(self, repository, tag, command=("images",)):
        for row in self.image_rows(command):
            if row[0] == repository and row[1] == tag:
                return row[2]
        return ""

    def inspect_json(self, ident):
        return json.loads(self.must(f"inspect {ident}", "inspect", ident).stdout)

    def inspect_format(self, ident, template, check=True):
        proc = self.pika("inspect", "--format", template, ident)
        if proc.returncode != 0:
            if check:
                detail = (proc.stderr or proc.stdout or f"exit {proc.returncode}").strip()
                raise Failure(f"inspect {ident}: {detail}")
            return ""
        return proc.stdout.strip()

    def cleanup(self):
        for name in self.names:
            self.pika("rm", "-f", name)
        for volume in self.volumes:
            self.pika("volume", "rm", "-f", volume)
        for network in self.networks:
            self.pika("network", "rm", "-f", network)
        shutil.rmtree(self.tmp, ignore_errors=True)


def state_root():
    if value := os.environ.get("PIKA_ROOT"):
        return Path(value)
    if os.geteuid() == 0:
        return Path("/run/pika")
    if value := os.environ.get("XDG_RUNTIME_DIR"):
        return Path(value) / "pika"
    return Path(tempfile.gettempdir()) / f"pika-{os.geteuid()}"


def subid(path, user=None):
    if user is None:
        user = pwd.getpwuid(os.getuid()).pw_name
    try:
        lines = Path(path).read_text().splitlines()
    except OSError:
        return ""
    for line in lines:
        fields = line.split(":")
        if len(fields) >= 2 and fields[0] == user:
            return fields[1]
    return ""


def process_matching(pattern):
    proc = subprocess.run(
        ["pgrep", "-f", pattern],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        check=False,
    )
    return proc.returncode == 0


def fetch(port):
    with urllib.request.urlopen(f"http://127.0.0.1:{port}/", timeout=2) as response:
        return response.read().decode().strip()


def run_suite(prefix, label, body):
    try:
        harness = Harness(prefix)
    except Failure as exc:
        print(f"FAIL - {exc}", file=sys.stderr)
        return 1
    try:
        body(harness)
    except Failure as exc:
        print(f"FAIL - {exc}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        return 130
    else:
        suffix = f" {label}" if label else ""
        print(f"all {harness.passes}{suffix} integration tests passed")
        return 0
    finally:
        harness.cleanup()
