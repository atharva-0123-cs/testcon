#!/usr/bin/env python3
"""Rootless integration tests for pika. Run as a normal user: make rootless-integration."""

import json
import os
import re
import shutil
import sys
import time
from common import run_suite


def body(h):
    if os.geteuid() == 0:
        h.fail("rootless integration tests must run as a non-root user")
    for tool in ("crun", "conmon", "python3"):
        if shutil.which(tool) is None:
            h.fail(f"rootless integration tests need {tool}")

    h.must("version", "version")
    h.ok("version")

    repo, tag = "docker.io/library/alpine", "3.20"
    if not h.has_image(repo, tag):
        h.must("pull alpine:3.20", "pull", "alpine:3.20")
    if not h.has_image(repo, tag):
        h.fail("image list output")
    if not h.has_image(repo, tag, ("images", "list")):
        h.fail("images list alias")
    if not h.has_image(repo, tag, ("image", "list")):
        h.fail("image list alias")
    h.ok("image available")

    h.go_build("build memhog", h.tmp / "memhog", "./testdata/memhog")
    h.ok("test helpers built")

    n = h.name("user")
    h.names.append(n)
    h.must(
        "create user",
        "create", "--name", n, "--net", "none", "--user", "1000:1000", "alpine:3.20", "--",
        "sh", "-c", "id -u; id -g; touch /tmp/user-ok && echo user-ok",
    )
    h.must("start user", "start", n)
    out = re.sub(r"(?m)^.*stdout F ", "", h.must("logs user", "logs", n).stdout)
    if not re.search(r"(?m)^1000$", out):
        h.fail(f"rootless user uid: {out}")
    if "user-ok" not in out:
        h.fail(f"rootless user write: {out}")
    h.must("user rm", "rm", "-f", n)
    h.ok("rootless non-root user")

    out = h.must(
        "plain rootless user",
        "run", "--rm", "--user", "1000:1000", "alpine:3.20", "--",
        "sh", "-c", "id -u; touch /tmp/user-ok && echo user-ok",
    ).stdout
    if not re.search(r"(?m)^1000$", out):
        h.fail(f"plain rootless user uid: {out}")
    if "user-ok" not in out:
        h.fail(f"plain rootless user write: {out}")
    h.ok("non-root user")

    out = h.must(
        "root chown",
        "run", "--rm", "--net", "none", "alpine:3.20", "--",
        "sh", "-c", "touch /tmp/chown-ok && chown 1000:1000 /tmp/chown-ok && echo chown-ok",
    ).stdout
    if "chown-ok" not in out:
        h.fail(f"rootless root chown: {out}")
    h.ok("rootless root chown")

    vn = h.name("volume")
    h.volumes.append(vn)
    h.must("volume create", "volume", "create", vn)
    out = h.must(
        "volume write",
        "run", "--rm", "--net", "none", "-v", f"{vn}:/data", "alpine:3.20", "--",
        "sh", "-c", "echo volume-ok > /data/marker; cat /data/marker",
    ).stdout
    if not re.search(r"(?m)^volume-ok$", out):
        h.fail(f"volume write: {out}")
    out = h.must(
        "named volume did not persist",
        "run", "--rm", "--net", "none", "--volume", f"{vn}:/data:ro", "alpine:3.20", "--",
        "cat", "/data/marker",
    ).stdout
    if not re.search(r"(?m)^volume-ok$", out):
        h.fail(f"named volume did not persist: {out}")
    if vn not in h.must("volume ls", "volume", "ls").stdout.splitlines():
        h.fail("volume missing from ls")
    data = json.loads(h.must("volume inspect", "volume", "inspect", vn).stdout)
    if not data.get("Name") or not data.get("Mountpoint"):
        h.fail("volume inspect")
    n = h.name("volume")
    h.names.append(n)
    h.must("volume run", "run", "-d", "--name", n, "--net", "none", "-v", f"{vn}:/data", "alpine:3.20", "--", "sleep", "300")
    if h.pika("volume", "rm", vn).returncode == 0:
        h.fail("removed volume in use by container")
    h.must("volume rm container", "rm", "-f", n)
    h.must("volume rm", "volume", "rm", vn)
    if vn in h.must("volume ls after rm", "volume", "ls").stdout.splitlines():
        h.fail("volume still listed after removal")
    h.ok("named volumes")

    n = h.name("stats")
    h.names.append(n)
    h.must("stats run", "run", "-d", "--name", n, "--net", "none", "alpine:3.20", "--", "sleep", "300")
    time.sleep(1)
    if n not in h.must("rootless container ps alias", "container", "ps").stdout:
        h.fail("rootless container ps alias")
    if n not in h.must("rootless stats", "stats", "--no-stream", n).stdout:
        h.fail("rootless stats")
    if "running" not in h.inspect_format(n, "{{.State.Status}}"):
        h.fail("rootless formatted inspect")
    if not h.inspect_format(n, '{{index .Cgroup "memory.current"}}', check=False):
        h.fail("rootless cgroup inspect")
    h.must("stats stop", "stop", "-t", "2", n)
    h.must("stats rm", "rm", n)
    if '"action":"stop"' not in h.must("rootless stop event", "events", "--since", "10m").stdout:
        h.fail("rootless stop event")
    h.ok("stats, events, and formatted inspect")

    n = h.name("restart")
    h.names.append(n)
    h.must(
        "rootless restart run",
        "run", "-d", "--name", n, "--net", "none", "--restart", "on-failure:1",
        "--health-cmd", "test -f /tmp/healthy", "--health-interval", "1",
        "--health-timeout", "1", "--health-retries", "2", "alpine:3.20", "--",
        "sh", "-c", "if [ ! -f /root/marker ]; then touch /root/marker; exit 1; fi; sleep 1; touch /tmp/healthy; sleep 300",
    )
    state = ""
    for _ in range(24):
        state = h.inspect_format(n, "{{.State.Status}} {{.Config.RestartCount}} {{.State.Health}}", check=False)
        if state == "running 1 healthy":
            break
        time.sleep(0.5)
    if state != "running 1 healthy":
        h.fail(f"rootless restart/health: {state}")
    h.must("rootless restart stop", "stop", "-t", "2", n)
    h.must("rootless restart rm", "rm", n)
    h.ok("restart policy and health checks")

    data = json.loads(h.must("rootless image metadata", "image", "inspect", "alpine:3.20").stdout)
    if not (data.get("size", 0) > 0 and data.get("architecture") and data.get("os")):
        h.fail("rootless image metadata")
    h.ok("image metadata")

    code = h.pika(
        "run", "--rm", "--net", "none", "--memory", "32m",
        "--mount", f"{h.tmp}/memhog:/memhog:ro", "alpine:3.20", "--", "/memhog", "128",
    ).returncode
    if code != 137:
        h.fail(f"rootless memory limit: exit {code}, want 137")
    h.ok("rootless cgroups")


if __name__ == "__main__":
    sys.exit(run_suite("rt", "rootless", body))
