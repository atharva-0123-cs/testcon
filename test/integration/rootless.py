#!/usr/bin/env python3
"""Rootless integration tests for pika. Run as a normal user: make rootless-integration."""

import json
import os
import re
import shutil
import socket
import sys
import time
from common import fetch, process_matching, run_suite, state_root, subid


def body(h):
    if os.geteuid() == 0:
        h.fail("rootless integration tests must run as a non-root user")
    for tool in ("pasta", "unshare", "nsenter", "ip", "newuidmap", "newgidmap", "python3"):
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

    out = h.must(
        "default bridge DNS",
        "run", "--rm", "--net", "bridge", "alpine:3.20", "--", "cat", "/etc/resolv.conf",
    ).stdout
    if not re.search(r"(?m)^nameserver 169\.254\.1\.1$", out):
        h.fail(f"default bridge DNS: {out}")
    out = h.must(
        "custom bridge DNS",
        "run", "--rm", "--net", "bridge", "--dns", "1.1.1.1", "alpine:3.20", "--", "cat", "/etc/resolv.conf",
    ).stdout
    if not re.search(r"(?m)^nameserver 1\.1\.1\.1$", out):
        h.fail(f"custom bridge DNS: {out}")
    h.ok("bridge DNS")

    n = h.name("user")
    h.names.append(n)
    h.must(
        "create user",
        "create", "--name", n, "--net", "bridge", "--user", "1000:1000", "alpine:3.20", "--",
        "sh", "-c", "id -u; id -g; touch /tmp/user-ok && echo user-ok",
    )
    h.must("start user", "start", n)
    out = re.sub(r"(?m)^.*stdout F ", "", h.must("logs user", "logs", n).stdout)
    if not re.search(r"(?m)^1000$", out):
        h.fail(f"bridge user uid: {out}")
    if "user-ok" not in out:
        h.fail(f"bridge user write: {out}")
    h.must("user rm", "rm", "-f", n)
    h.ok("bridge non-root user")

    out = h.must(
        "plain rootless user",
        "run", "--rm", "--user", "1000:1000", "alpine:3.20", "--",
        "sh", "-c", "id -u; touch /tmp/user-ok && echo user-ok",
    ).stdout
    if not re.search(r"(?m)^1000$", out):
        h.fail(f"plain rootless user uid: {out}")
    if "user-ok" not in out:
        h.fail(f"plain rootless user write: {out}")
    h.ok("non-root user without bridge")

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

    nn = h.name("network")
    h.networks.append(nn)
    h.must("network create", "network", "create", "--dns", "1.1.1.1", nn)
    out = h.must(
        "network DNS",
        "run", "--rm", "--network", nn, "alpine:3.20", "--", "cat", "/etc/resolv.conf",
    ).stdout
    if not re.search(r"(?m)^nameserver 1\.1\.1\.1$", out):
        h.fail(f"network DNS: {out}")
    n = h.name("netuser")
    h.names.append(n)
    h.must("network run", "run", "-d", "--name", n, "--network", nn, "alpine:3.20", "--", "sleep", "300")
    if h.pika("network", "rm", nn).returncode == 0:
        h.fail("removed network in use by container")
    h.must("network rm container", "rm", "-f", n)
    h.must("network rm", "network", "rm", nn)
    h.ok("user-defined networks")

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

    out = h.must(
        "seccomp defaults",
        "run", "--rm", "--net", "none", "alpine:3.20", "--",
        "sh", "-c", "busybox unshare -U true 2>&1; echo rc=$?",
    ).stdout
    if "Operation not permitted" not in out:
        h.fail(f"seccomp did not deny unshare: {out}")
    if "rc=1" not in out:
        h.fail(f"unshare unexpectedly succeeded: {out}")
    out = h.must(
        "seccomp unconfined",
        "run", "--rm", "--net", "none", "--security-opt", "seccomp=unconfined", "alpine:3.20", "--",
        "sh", "-c", "busybox unshare -U true && echo unshare-ok",
    ).stdout
    if "unshare-ok" not in out:
        h.fail(f"seccomp=unconfined did not allow unshare: {out}")
    h.ok("seccomp defaults")

    uid = os.getuid()
    gid = os.getgid()
    subuid = subid("/etc/subuid")
    subgid = subid("/etc/subgid")
    if not subuid or not subgid:
        h.fail(f"no subordinate UID/GID range for {os.environ.get('USER', uid)}")
    out = h.must(
        "custom UID/GID mappings",
        "run", "--rm", "--net", "bridge", "--user", "1:1",
        "--uidmap", f"0:{uid}:1", "--uidmap", f"1:{subuid}:1000",
        "--gidmap", f"0:{gid}:1", "--gidmap", f"1:{subgid}:1000",
        "alpine:3.20", "--",
        "sh", "-c", "id -u; id -g; touch /tmp/map-ok && echo map-ok",
    ).stdout
    if not re.search(r"(?m)^1$", out):
        h.fail(f"mapped uid/gid: {out}")
    if "map-ok" not in out:
        h.fail(f"mapped user write: {out}")
    h.ok("custom UID/GID mappings")

    code = h.pika(
        "run", "--rm", "--net", "none", "--memory", "32m",
        "--mount", f"{h.tmp}/memhog:/memhog:ro", "alpine:3.20", "--", "/memhog", "128",
    ).returncode
    if code != 137:
        h.fail(f"rootless memory limit: exit {code}, want 137")
    out = h.must(
        "systemd cgroup manager",
        "run", "--rm", "--net", "none", "--cgroup-manager", "systemd", "alpine:3.20", "--", "id", "-u",
    ).stdout.strip()
    if out != "0":
        h.fail(f"systemd cgroup manager: {out}")
    h.ok("rootless cgroups")

    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    n = h.name("publish")
    h.names.append(n)
    h.must(
        "publish run",
        "run", "-d", "--name", n, "--net", "bridge", "-p", f"127.0.0.1:{port}:8000", "alpine:3.20", "--",
        "sh", "-c", 'while :; do printf "HTTP/1.0 200 OK\\r\\nContent-Length: 7\\r\\n\\r\\npub-ok\\n" | nc -l -p 8000; done',
    )
    ready = ""
    for _ in range(10):
        try:
            ready = fetch(port)
            break
        except Exception:
            time.sleep(0.5)
    if ready != "pub-ok":
        h.fail(f"published port: {ready}")
    ident = h.inspect_json(n)["State"]["id"]
    h.must("publish stop", "stop", "-t", "2", n)
    h.must("publish rm", "rm", "-f", n)
    if (state_root() / "netns" / ident).exists():
        h.fail("netns handle left behind")
    if process_matching(f"{ident}/pasta.pid"):
        h.fail("pasta process left behind")
    h.ok("bridge port publishing and cleanup")


if __name__ == "__main__":
    sys.exit(run_suite("rt", "rootless", body))
