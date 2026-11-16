#!/usr/bin/env python3
"""Rootful integration tests for pika. Run with: sudo make integration."""

import json
import os
import re
import sys
import time
from pathlib import Path

from common import run_suite


def body(h):
    if os.geteuid() != 0:
        h.fail("integration tests need root: sudo make integration")
    if not Path("/sys/fs/cgroup/cgroup.controllers").is_file():
        h.fail("integration tests need cgroup v2")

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
    imgid = h.image_id(repo, tag)
    if not imgid:
        h.fail("image ID missing")
    out = h.must(
        "run by image ID",
        "run", "--rm", "--net", "none", imgid, "--", "sh", "-c", "echo id-run-ok",
    ).stdout
    if out.strip() != "id-run-ok":
        h.fail(f"run by image ID: {out}")
    h.ok("image available and ID references")

    h.go_build("build memhog", h.tmp / "memhog", "./testdata/memhog")
    h.go_build("build forkhog", h.tmp / "forkhog", "./testdata/forkhog")
    h.ok("test helpers built")

    out = h.must(
        "basic run",
        "run", "--rm", "--net", "none", "alpine:3.20", "--",
        "sh", "-c", "hostname; test -f /etc/alpine-release && echo rootfs-ok",
    ).stdout
    if not re.search(r"(?m)^pika-", out):
        h.fail("hostname isolation")
    if "rootfs-ok" not in out:
        h.fail("rootfs content")
    h.ok("basic run")

    n = h.name("aliases")
    h.names.append(n)
    h.must("alias run", "run", "-d", "--name", n, "--net", "none", "alpine:3.20", "--", "sleep", "300")
    if n not in h.must("container ps alias", "container", "ps").stdout:
        h.fail("container ps alias")
    data = json.loads(h.must("container inspect alias", "container", "inspect", n).stdout)
    if data["State"]["status"] != "running":
        h.fail("container inspect alias")
    h.must("container logs alias", "container", "logs", n)
    h.must("container stop alias", "container", "stop", "-t", "2", n)
    if n not in h.must("container ps -a alias", "container", "ps", "-a").stdout:
        h.fail("container ps -a alias")
    h.must("container start alias", "container", "start", n)
    h.must("container exec alias", "container", "exec", n, "--", "true")
    h.must("container rm alias", "container", "rm", "-f", n)

    n = h.name("attach")
    h.names.append(n)
    h.must(
        "attach run",
        "run", "-d", "--name", n, "--net", "none", "alpine:3.20", "--",
        "sh", "-c", "sleep 1; echo attach-ok; sleep 1",
    )
    out = h.must("container attach", "container", "attach", n).stdout
    if "attach-ok" not in out:
        h.fail(f"attach output: {out}")
    h.must("attach rm", "container", "rm", "-f", n)
    h.ok("container command aliases and attach")

    imgroot = json.loads(h.must("image inspect", "image", "inspect", "alpine:3.20").stdout)["rootfs"]
    out = h.must(
        "writable overlay rootfs",
        "run", "--rm", "--net", "none", "alpine:3.20", "--",
        "sh", "-c", "echo shared-write > /root/storage-marker; cat /root/storage-marker",
    ).stdout
    if "shared-write" not in out:
        h.fail("writable overlay rootfs")
    if (Path(imgroot) / "root" / "storage-marker").exists():
        h.fail("container write modified image snapshot")
    h.ok("overlay storage isolates writes")

    n = h.name("storage")
    h.names.append(n)
    h.must(
        "storage run",
        "run", "-d", "--name", n, "--net", "none", "alpine:3.20", "--",
        "sh", "-c", "echo persisted > /root/persist; sleep 300",
    )
    h.must("storage stop", "stop", "-t", "2", n)
    h.must("storage start", "start", n)
    out = h.must("storage exec", "exec", n, "--", "cat", "/root/persist").stdout.strip()
    if out != "persisted":
        h.fail("overlay upper did not persist across restart")
    h.must("storage rm", "rm", "-f", n)
    h.ok("container upper persists across restart")

    vn = h.name("volume")
    h.volumes.append(vn)
    h.must("volume create", "volume", "create", vn)
    out = h.must(
        "volume write",
        "run", "--rm", "--net", "none", "-v", f"{vn}:/data", "alpine:3.20", "--",
        "sh", "-c", "echo volume-ok > /data/marker; cat /data/marker",
    ).stdout
    if out.strip() != "volume-ok":
        h.fail(f"volume write: {out}")
    out = h.must(
        "named volume did not persist",
        "run", "--rm", "--net", "none", "--volume", f"{vn}:/data:ro", "alpine:3.20", "--",
        "cat", "/data/marker",
    ).stdout
    if out.strip() != "volume-ok":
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
    if not any(line.startswith(nn + " ") for line in h.must("network ls", "network", "ls").stdout.splitlines()):
        h.fail("network missing from ls")
    data = json.loads(h.must("network inspect", "network", "inspect", nn).stdout)
    if not data.get("Name") or data.get("DNS") != ["1.1.1.1"]:
        h.fail("network inspect")
    h.must("network rm", "network", "rm", nn)
    h.ok("user-defined network definitions")

    n = h.name("stats")
    h.names.append(n)
    h.must("stats run", "run", "-d", "--name", n, "--net", "none", "alpine:3.20", "--", "sleep", "300")
    time.sleep(1)
    if n not in h.must("stats output", "stats", "--no-stream", n).stdout:
        h.fail("stats output")
    out = h.inspect_format(n, "{{.State.Status}} {{.Config.Name}}")
    if out != f"running {n}":
        h.fail(f"formatted inspect: {out}")
    if not h.inspect_format(n, '{{index .Cgroup "memory.current"}}', check=False):
        h.fail("cgroup inspect")
    if '"action":"start"' not in h.must("start event", "events", "--since", "10m").stdout:
        h.fail("start event missing")
    h.must("stats stop", "stop", "-t", "2", n)
    h.must("stats rm", "rm", n)
    if '"action":"destroy"' not in h.must("destroy event", "events", "--since", "10m").stdout:
        h.fail("destroy event missing")
    h.ok("stats, events, and formatted inspect")

    n = h.name("restart")
    h.names.append(n)
    h.must(
        "restart run",
        "run", "-d", "--name", n, "--net", "none", "--restart", "on-failure:2", "alpine:3.20", "--",
        "sh", "-c", "if [ ! -f /root/marker ]; then touch /root/marker; exit 1; fi; sleep 300",
    )
    state = ""
    for _ in range(20):
        state = h.inspect_format(n, "{{.State.Status}} {{.Config.RestartCount}}", check=False)
        if state == "running 1":
            break
        time.sleep(0.5)
    if state != "running 1":
        h.fail(f"restart policy did not restart: {state}")
    h.must("restart stop", "stop", "-t", "2", n)
    h.must("restart rm", "rm", n)
    h.ok("restart policy")

    n = h.name("health")
    h.names.append(n)
    h.must(
        "health run",
        "run", "-d", "--name", n, "--net", "none",
        "--health-cmd", "test -f /tmp/healthy", "--health-interval", "1",
        "--health-timeout", "1", "--health-retries", "2", "alpine:3.20", "--",
        "sh", "-c", "sleep 2; touch /tmp/healthy; sleep 300",
    )
    health = ""
    for _ in range(20):
        health = h.inspect_format(n, "{{.State.Health}}", check=False)
        if health == "healthy":
            break
        time.sleep(0.5)
    if health != "healthy":
        h.fail(f"health check did not become healthy: {health}")
    h.must("health stop", "stop", "-t", "2", n)
    h.must("health rm", "rm", n)
    h.ok("health checks")

    n = h.name("unit")
    h.names.append(n)
    h.must("unit create", "create", "--name", n, "--net", "none", "alpine:3.20", "--", "true")
    unit = h.must("systemd unit", "generate", "systemd", "--name", n).stdout
    if f'start "{n}"' not in unit:
        h.fail("systemd ExecStart")
    if "PIDFile=" not in unit:
        h.fail("systemd PIDFile")
    if "WantedBy=multi-user.target" not in unit:
        h.fail("systemd target")
    h.must("unit rm", "rm", n)
    h.ok("systemd unit generation")

    data = json.loads(h.must("image metadata", "image", "inspect", "alpine:3.20").stdout)
    if not (data.get("size", 0) > 0 and data.get("architecture") and data.get("os")):
        h.fail("image metadata")
    h.must("image prune", "image", "prune")
    if not h.has_image(repo, tag):
        h.fail("image prune removed referenced image")
    h.ok("image metadata and prune")

    out = h.must(
        "read-only rootfs",
        "run", "--rm", "--read-only", "--net", "none", "alpine:3.20", "--",
        "sh", "-c", "touch /x 2>&1; touch /tmp/y && echo tmp-ok",
    ).stdout
    if "Read-only file system" not in out:
        h.fail("read-only rootfs")
    if "tmp-ok" not in out:
        h.fail("read-only tmpfs")
    h.ok("read-only rootfs")

    out = h.must(
        "user and capabilities",
        "run", "--rm", "--net", "none", "--user", "1000:1000", "alpine:3.20", "--",
        "sh", "-c", 'id -u; grep -E "CapEff|NoNewPrivs" /proc/self/status',
    ).stdout
    if not re.search(r"(?m)^1000$", out):
        h.fail("user namespace uid")
    if not re.search(r"CapEff:[ \t]*0000000000000000", out):
        h.fail("non-root caps")
    if not re.search(r"NoNewPrivs:[ \t]*1", out):
        h.fail("no_new_privs")
    h.ok("user and capabilities")

    out = h.must(
        "seccomp",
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
    out = h.must(
        "rlimits",
        "run", "--rm", "--net", "none", "alpine:3.20", "--",
        "sh", "-c", "ulimit -n; ulimit -c",
    ).stdout.strip()
    if out != "1024\n0":
        h.fail(f"unexpected rlimits: {out}")
    h.ok("seccomp and rlimits")

    out = h.must(
        "custom UID/GID mappings",
        "run", "--rm", "--net", "none",
        "--uidmap", "0:100000:65536", "--gidmap", "0:100000:65536",
        "alpine:3.20", "--",
        "sh", "-c", 'id -u; grep -E "^ *0 +100000 +65536$" /proc/self/uid_map >/dev/null && echo map-ok',
    ).stdout
    if not re.search(r"(?m)^0$", out):
        h.fail(f"mapped uid: {out}")
    if "map-ok" not in out:
        h.fail(f"uid_map not applied: {out}")
    h.ok("custom UID/GID mappings")

    code = h.pika(
        "run", "--rm", "--net", "none", "--memory", "32m",
        "--mount", f"{h.tmp}/memhog:/memhog:ro", "alpine:3.20", "--", "/memhog", "128",
    ).returncode
    if code != 137:
        h.fail(f"memory limit: exit {code}, want 137")
    h.ok("memory limit")

    controllers = Path("/sys/fs/cgroup/cgroup.controllers").read_text().split()
    if "memory" in controllers:
        n = h.name("cpu")
        h.names.append(n)
        h.must(
            "cpu run",
            "run", "-d", "--name", n, "--net", "none", "--cpus", "0.2", "alpine:3.20", "--",
            "sh", "-c", "while :; do :; done",
        )
        time.sleep(2)
        data = h.inspect_json(n)
        cpu_stat = data["Cgroup"]["cpu.stat"]
        usage = int(cpu_stat.split()[1])
        throttled = int(dict(line.split() for line in cpu_stat.strip().splitlines())["nr_throttled"])
        if usage <= 0:
            h.fail("cpu usage not accounted")
        if throttled <= 0:
            h.fail("cpu not throttled")
        h.must("cpu rm", "rm", "-f", n)
        h.ok("cpu limit")
    else:
        print("skip - cpu controller unavailable")

    if "pids" in controllers:
        n = h.name("pids")
        h.names.append(n)
        h.must(
            "pids run",
            "run", "-d", "--name", n, "--net", "none", "--pids-limit", "128",
            "--mount", f"{h.tmp}/forkhog:/forkhog:ro", "alpine:3.20", "--", "/forkhog",
        )
        time.sleep(2)
        data = h.inspect_json(n)
        if data["State"]["status"] != "running":
            h.fail("pids workload exited")
        current = int(data["Cgroup"]["pids.current"])
        events = dict(line.split() for line in data["Cgroup"]["pids.events"].strip().splitlines())
        if current > 160:
            h.fail(f"pids.current {current} exceeds limit+headroom")
        if int(events["max"]) <= 0:
            h.fail("pids limit was never hit")
        h.must("pids rm", "rm", "-f", n)
        h.ok("pids limit")
    else:
        print("skip - pids controller unavailable")

    n = h.name("signal")
    h.names.append(n)
    h.must(
        "signal run",
        "run", "-d", "--name", n, "--net", "none", "alpine:3.20", "--",
        "sh", "-c", 'trap "echo got-term; exit 0" TERM; while :; do sleep 1; done',
    )
    time.sleep(1)
    h.must("signal stop", "stop", "-t", "5", n)
    if "got-term" not in h.must("signal logs", "logs", n).stdout:
        h.fail("SIGTERM was not forwarded")
    status = h.inspect_json(n)["State"]["status"]
    if status != "stopped":
        h.fail(f"signal state {status}")
    h.must("signal rm", "rm", "-f", n)
    h.ok("signal forwarding and lifecycle")

    print("skip - workload is PID 1 and no init process is injected yet")

    n = h.name("exec")
    h.names.append(n)
    h.must("exec run", "run", "-d", "--name", n, "--net", "none", "alpine:3.20", "--", "sleep", "300")
    time.sleep(1)
    out = h.must("exec command", "exec", n, "--", "sh", "-c", "id -u; echo exec-ok").stdout
    if not re.search(r"(?m)^0$", out):
        h.fail("exec uid")
    if "exec-ok" not in out:
        h.fail("exec command")
    h.must("exec rm", "rm", "-f", n)
    h.ok("exec")

    print("skip - rootful bridge networking is out of scope (rootless pasta bridge: make rootless-integration)")


if __name__ == "__main__":
    sys.exit(run_suite("it", "", body))
