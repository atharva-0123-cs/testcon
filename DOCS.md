# Pika - Custom Container Engine

Pika is a small, daemonless container manager written in Go. It owns image
storage, container state, lifecycle, networking profiles, and observability, and
delegates execution to [`crun`](https://github.com/containers/crun) and
monitoring to [`conmon`](https://github.com/containers/conmon).

Pika is intentionally not a fork of Podman. Like Podman, it uses `crun` for the
OCI runtime step and `conmon` for stdio, logs, attach, and exit status. Unlike
the earlier in-tree runtime, the current code has no builtin namespace or
`pivot_root` implementation; `crun` is required.

This document describes the current crun/conmon implementation. See
[README.md](./README.md) for quick-start commands.

## 1. Scope

Implemented:

- OCI bundle generation and `crun` execution.
- `conmon` monitoring, logs, attach, TTY, and exit status.
- Rootless and rootful lifecycle management.
- Content-addressed layer storage, image snapshots, overlay or
  `fuse-overlayfs` container storage, and named volumes.
- Rootless pasta networking, DNS forwarding, port publishing, and named network
  profiles.
- cgroup v2 resource limits and rootless systemd/cgroupfs selection.
- Capability control, `no_new_privs`, masked paths, rlimits, and a default
  seccomp denylist.
- Restart policies, command health checks, and per-container supervision.
- `stats`, JSON-lines `events`, formatted `inspect`, and systemd unit
  generation.
- Image metadata inspection and pruning.

Not implemented or intentionally out of scope:

- Pods, Kubernetes CRI, Docker-compatible REST API, and Compose.
- Image building or registry push.
- Rootful bridge/netavark networking.
- Rootless shared L2 networking or direct container-to-container addressing.
- LSM profiles (AppArmor/SELinux), custom seccomp profiles, and image-defined
  health checks.
- Volume driver plug-ins, log rotation/logging drivers, checkpoint/restore, and
  daemon-managed auto-start.

## 2. Process model

The user-facing command is short-lived. A detached container is kept alive by
its `conmon` process, not by a manager daemon.

```text
pika CLI
  |
  | create handshake, start, attach/detach
  v
conmon                         per-container monitor
  |
  | crun create / create+start
  v
crun                           OCI runtime, short-lived
  |
  | clone/exec with namespaces, cgroups, mounts, seccomp
  v
container process
```

Optional processes:

- `pika __supervise` is a hidden per-container helper used for restart policies
  and health checks. It is not a global daemon.
- `pasta` and a short-lived shell network helper prepare rootless bridge
  networking.
- `fuse-overlayfs` is used when rootless kernel overlay mounts are unavailable.
- `fusermount3`/`fusermount` unmount fuse-overlayfs.

`pika create` starts `conmon` with a create handshake and leaves the container
created. `pika start` asks `crun` to start it. Detached `run` starts `conmon`,
starts the workload, and releases the monitor so the CLI can exit. Foreground
`run` dials the conmon attach socket before starting so early output is not
lost, then streams stdio and waits for the exit code.

## 3. Container lifecycle

### 3.1 `create`

1. Generate a 16-character hexadecimal ID and create
   `<state-root>/<id>/`.
2. Resolve either an image or `--rootfs`.
3. For images, pull if missing, prepare the container storage rootfs, and apply
   image metadata such as entrypoint, command, environment, working directory,
   and user.
4. Resolve binds and named volumes; create missing named volumes.
5. Parse user mappings, cgroup manager, restart policy, health check, network
   mode, DNS, and published ports.
6. Write the internal spec to `<container-dir>/config.json` and save the initial
   `created` state.
7. Generate the OCI bundle at `<container-dir>/bundle/config.json`.
8. Start `conmon`, which invokes `crun create` through the sync handshake.
9. Update runtime metadata and lifecycle events, and optionally launch
   `__supervise` for restart/health handling.

### 3.2 `run` and `start`

`run` performs the create preparation and then starts the workload immediately.
`start` starts an existing created or stopped container:

- If the existing monitor is alive, `crun start` is called against the created
  runtime container.
- If the monitor is gone, Pika stops any stale supervisor, cleans the old
  network namespace and runtime state, recreates `conmon`, and starts again.
- The state transitions to `running`, and a `start` event is recorded.

Foreground `run` enters conmon's attach socket and returns the workload exit
code. Detached `run` prints the container ID and exits.

### 3.3 `stop`, `kill`, and `restart`

`pika stop [-t SECONDS] ID`:

1. Writes a `no-restart` marker.
2. Sends `SIGTERM` through `crun`.
3. Waits for the conmon exit file or a stopped runtime state.
4. Sends `SIGKILL` after the stop timeout if needed.
5. Marks state `stopped`, records `stop`, and prints the ID.

`pika kill [-s SIGNAL] ID` signals a running container. `SIGKILL`, `SIGTERM`,
and `SIGINT` also write the no-restart marker. The default signal is `SIGKILL`.
The state is updated to `stopped` after `SIGKILL` or `SIGTERM`.

`pika restart ID` writes a no-restart marker, stops a running container, stops
the old supervisor, deletes stale crun state and network resources, resets the
restart counter, removes the marker, records `restart`, and starts a new
monitor.

`pika exec [-it] ID -- COMMAND [ARGS...]` runs a command in a running
container through `crun exec`, optionally with TTY and stdin, and forwards the
command's exit status.

### 3.4 `rm` and reconciliation

`pika rm [-f] ID` refuses to remove a running container unless `--force` is
used. Removal writes a no-restart marker, records `destroy`, force-kills a
running workload when needed, deletes the crun container, unmounts storage,
stops pasta, removes the netns handle, deletes bbolt state, and removes the
container directory.

`ps`, `inspect`, `stats`, and `events` reconcile state. If a container is marked
`running` but both its workload/init PID and monitor PID are gone, Pika marks it
`stopped`, reads the conmon exit file when available, records a `die` event, and
reports a runtime-process failure when no exit code exists.

## 4. OCI bundle generation

`internal/spec.Config` is Pika's manager-level model. `internal/oci/bundle.go`
converts it to an OCI Runtime Spec 1.0.2 `config.json`.

- `Root.Path` is the absolute prepared rootfs.
- `Process` carries argv, environment, working directory, UID/GID, TTY,
  capabilities, `NoNewPrivileges`, OOM score adjustment, and rlimits.
- Default rlimits are `RLIMIT_NOFILE=1024` and `RLIMIT_CORE=0`.
- A user namespace is added when explicit UID/GID mappings are configured.
- PID, IPC, UTS, mount, and cgroup namespaces are always requested.
- A network namespace is requested unless `--net host` is used. Rootless bridge
  containers receive a prepared netns path.
- Default mounts include `/proc`, a private `/dev` tmpfs, `/dev/pts`,
  `/dev/shm`, `/dev/mqueue`, `/tmp`, read-only `/sys`, and read-only
  `/sys/fs/cgroup`.
- Bind mounts and named volumes are bind mounts into the prepared rootfs.
  Mount target files/directories are created beneath the rootfs safely.
- `/etc/hostname`, `/etc/hosts`, and `/etc/resolv.conf` are generated. Bridge
  DNS defaults to `169.254.1.1`.
- cgroup resources are emitted from `--memory`, `--memory-swap`, `--cpus`,
  `--cpu-shares`, and `--pids-limit`.
- The default seccomp denylist is attached unless
  `--security-opt seccomp=unconfined` is used.
- Device cgroup access is denied by default.
- Annotations record the Pika container ID and name.

## 5. Storage

Persistent storage is separate from runtime state because images and container
writes are much larger than the per-user runtime tmpfs.

Default roots:

| User | State | Storage |
|---|---|---|
| rootless | `$XDG_RUNTIME_DIR/pika`, falling back to `/tmp/pika-<uid>` | `$XDG_DATA_HOME/pika/storage`, falling back to `~/.local/share/pika/storage` |
| rootful | `/run/pika` | `/var/lib/pika/storage` |

Overrides:

- `PIKA_ROOT` changes the runtime state root.
- `PIKA_STORAGE_ROOT` changes the persistent storage root.
- `PIKA_CRUN`, `PIKA_CONMON`, and `PIKA_PASTA` select binaries.

Layout:

```text
<storage-root>/
├── blobs/sha256/          compressed OCI layers
├── snapshots/sha256/      extracted read-only image snapshots
├── images/                image metadata
├── containers/<id>/       upper, work, merged writable rootfs
├── volumes/<name>/_data   named volume data
└── tmp/                   temporary downloads and builds
```

Image snapshots are built by applying layers in order. OCI whiteouts are
handled by the in-tree archive package. A container uses one of:

- kernel overlay mount with the image snapshot as `lowerdir`;
- `fuse-overlayfs` for rootless systems that cannot mount overlay;
- a private rootfs copy as the last resort.

Rootless containers running as a non-root user use the copy driver because
`fuse-overlayfs` is not safely accessible from subordinate UIDs without
`user_allow_other`.

Named volumes are created implicitly by `-v` and persist after container
removal. `volume rm` refuses to remove a volume referenced by a container;
`-f/--force` only ignores a missing volume. Named volume directories are
created mode `0755`, so non-root container users may need the image to fix
ownership.

`rmi` removes image references, then prunes unreferenced snapshots and blobs.
`image prune` performs the same garbage collection; `image prune -a` also
removes image references unused by containers before pruning.

## 6. State, events, and paths

State is stored in bbolt at `<state-root>/state.db` with a `containers` bucket.
Legacy per-container `state.json` files are migrated when the database is first
opened. State records include status, runtime IDs, PIDs, exit code, cgroup path,
health fields, storage driver/paths, network handles, and timestamps.

Statuses are `created`, `running`, and `stopped`.

Per-container directory:

```text
<state-root>/<id>/
├── config.json        manager spec
├── bundle/            OCI bundle, including config.json and attach socket
├── container.log      conmon stdout/stderr
├── pid                runtime/workload PID
├── conmon.pid         conmon PID
├── sockets/           conmon sockets
├── exit/<id>          exit code
├── supervisor.log     restart/health helper log, when used
├── no-restart         stop/remove/restart marker
└── pasta.pid/.log     rootless bridge helper state, when used
```

The crun runtime root is `<state-root>/crun`. Network namespace handles live
under `<state-root>/netns/<id>`. Lifecycle events are appended to
`<state-root>/events.jsonl` with file locking. Event actions include `create`,
`start`, `die`, `stop`, `kill`, `restart`, `restart-failed`, and `destroy`.

## 7. Networking

| Mode | Behavior |
|---|---|
| `--net none` | new network namespace with loopback only |
| `--net host` | no network namespace; share the host network |
| `--net bridge` | rootless pasta networking with DNS and published ports |
| `--network NAME` | named rootless bridge profile; implies bridge |

Rootful `--net bridge`, `--network`, and port publishing on a non-bridge
network are rejected.

Rootless bridge setup runs conmon inside an unshared user and mount namespace.
A short-lived shell helper then:

1. creates a network namespace with `unshare --net`;
2. starts `pasta --config-net` against that namespace;
3. configures DNS forwarding at `169.254.1.1`;
4. mounts the namespace handle under `<state-root>/netns/<id>`;
5. execs conmon.

Pasta handles published ports natively through its `-t`/`-u` rules, so there is
no `rootlessport` helper. `-p/--publish` accepts
`[hostIP:]hostPort:containerPort[/tcp|/udp]`. The netns handle and pasta process
are removed with the container.

Named networks are stored as JSON under
`<storage-root>/networks/<name>.json`. They contain a name, driver (`pasta`),
optional DNS servers, and creation time. The built-in `bridge` profile is
always listed. A named network does not create a shared L2 segment; it does not
provide direct container-to-container addressing. Use published ports, host
networking, or an external network service instead.

Rootless bridge networking requires `pasta`, `unshare`, `nsenter`, `ip`,
`mount`, subordinate UID/GID ranges, and `newuidmap`/`newgidmap`.

## 8. Security and cgroups

Security defaults:

- Reduced capability set for rootful UID 0; non-root users start with no
  capabilities. `--cap-add`/`--cap-drop` accept `ALL`.
- `no_new_privs` is always set.
- Masked paths include parts of `/proc` and `/sys`; additional paths are
  read-only.
- Seccomp denylist blocks mount, namespace, tracing, keyring, BPF, io_uring,
  and other high-risk syscalls. `clone3` returns `ENOSYS` for compatibility.
- `RLIMIT_NOFILE=1024`, `RLIMIT_CORE=0`.
- Private `/tmp`, `/dev/shm`, and `/dev` mounts.
- Device cgroup access denied by default.
- Read-only rootfs and read-only bind mounts are available.
- OOM score adjustment is supported.

Cgroup v2 selection:

- Rootless containers use the user systemd cgroup manager when a session bus
  and `/run/user/<uid>/systemd/private` are available.
- Otherwise rootless mode uses cgroupfs; `crun` places the workload in the
  current delegated cgroup.
- Rootful mode uses `pika/<id>` by default.
- `--cgroup-manager auto|cgroupfs|systemd` forces a mode. Systemd mode uses
  `user.slice:pika:<id>` for rootless and `system.slice:pika:<id>` for rootful,
  plus `conmon --systemd-cgroup` and `crun --systemd-cgroup`.

A memory limit defaults to no swap unless `--memory-swap` is set. CPU quota,
CPU shares/weight, and pids limits map to OCI resources and are applied by
`crun`.

Known gaps: no LSM labeling, the seccomp policy is a denylist rather than a
full allowlist, rootful custom mappings do not remap rootfs ownership, and
resource limits depend on a delegated cgroup in rootless environments.

## 9. Rootless behavior

Rootless state and storage use the invoking user's runtime and data
directories. Rootless `--net bridge` and non-root container users use helper
namespaces around conmon.

Default rootless user-namespace handling is delegated to `crun`. Explicit
`--uidmap`/`--gidmap` mappings are repeatable
`containerID:hostID:size` entries. Both flags are required together and must
cover the container user. Rootless mappings are translated into the outer
helper namespace using `/etc/subuid` and `/etc/subgid` when a helper namespace
is used; rootful mappings are written as host IDs.

Rootless containers running as a non-root user use the storage copy driver.
Without `user_allow_other`, `fuse-overlayfs` access from subordinate UIDs is not
reliable.

Do not inspect rootless containers with `sudo ./bin/pika`; rootful and rootless
have separate state and storage trees.

## 10. Restart policies and health checks

Restart policies:

| Policy | Behavior |
|---|---|
| `no` | never restart |
| `always` | restart after every exit until explicitly stopped/removed |
| `unless-stopped` | same as `always` for the lifetime of this implementation |
| `on-failure[:max]` | restart nonzero exits; `max` omitted or `0` means unlimited |

`--restart` cannot be combined with `--rm`. `--rm` is only supported by a
foreground `run`; it is rejected with `--detach` or `create`. A stop, kill,
remove, or explicit restart writes a no-restart marker so an old supervisor does
not fight the requested operation.

Detached containers with a restart policy or health check launch
`pika __supervise`. The helper polls state, records `die`, applies the restart
policy, increments the restart counter, emits `restart`, waits one second,
recreates the monitor, and emits `restart-failed` on failure. It exits on an
explicit stop/remove marker or when no restart is due. Foreground runs use a
CLI loop for restarts; a helper may run health checks while the container is
alive.

Health checks are command-based. The command runs via `crun exec ID /bin/sh -c
CMD` with a timeout. The state reports `starting`, `healthy`, or `unhealthy`;
`ps` shows the health suffix. Start period suppresses unhealthy reporting.
Only the last 512 bytes of output are retained in `State.HealthLog` and are
available through `inspect`. `--no-healthcheck` suppresses a supplied
`--health-cmd`; image-defined health checks are not imported yet.

## 11. Observability

`pika stats [--no-stream] [ID...]` reads cgroup v2 counters through
`/proc/<pid>/cgroup`:

- CPU usage from `cpu.stat` (`usage_usec`), sampled over time;
- memory current and max;
- pids current.

It streams every two seconds by default, or takes a 200 ms sample with
`--no-stream`.

`pika events [--since VALUE] [--until VALUE] [--follow]` reads
`events.jsonl`. Values are Go durations or timestamps. `--follow` polls, calls
state reconciliation, and continues until interrupted or until `--until`
passes.

`pika inspect [-f TEMPLATE] ID` prints a manager view with `State`, `Config`,
`Cgroup`, and `OCIRuntime` where available. Templates support `json`, `join`,
`lower`, and `upper`, for example:

```sh
./bin/pika inspect --format '{{.State.Status}} {{.Config.RestartCount}}' ID
./bin/pika inspect --format '{{json .}}' ID
```

## 12. systemd units

```sh
./bin/pika generate systemd --name web
./bin/pika generate systemd --files web
```

The container must already exist. The unit uses `Type=forking`, conmon's PID
file, and Pika start/stop/reload commands. Without `--name`, the container ID is
used as the reference. `--files` writes
`pika-<sanitized-container-name>.service` in the current directory. Rootless
units target `default.target`; rootful units target `multi-user.target`.

Lingering is required for a rootless user manager to run without an active
login:

```sh
loginctl enable-linger "$USER"
```

Generated units manage an existing container; they do not recreate one. The
default state roots are runtime directories that are cleared on reboot, so
these units are not a boot-time container-recreation mechanism. Container
metadata must survive for `pika start` to work.

## 13. CLI reference

```text
pika run [options] --rootfs DIR -- COMMAND [ARGS...]
pika run [options] IMAGE [COMMAND [ARGS...]]
pika create [options] --rootfs DIR -- COMMAND [ARGS...]
pika create [options] IMAGE [COMMAND [ARGS...]]
pika start ID
pika restart ID
pika ps [-a]
pika logs [-f] ID
pika attach [-i] ID
pika inspect [-f TEMPLATE] ID
pika stop [-t SECONDS] ID
pika kill [-s SIGNAL] ID
pika rm [-f] ID
pika exec [-it] ID -- COMMAND [ARGS...]
pika pull [-f] IMAGE
pika images
pika image ls
pika image inspect IMAGE
pika image prune [-a]
pika rmi [-f] IMAGE
pika import TARBALL [NAME]
pika volume create NAME
pika volume ls
pika volume inspect NAME
pika volume rm [-f] NAME...
pika network create [--dns IP] NAME
pika network ls
pika network inspect NAME
pika network rm [-f] NAME...
pika stats [--no-stream] [ID...]
pika events [--since DURATION] [--until DURATION] [--follow]
pika generate systemd [--name] [--files] ID...
pika version
pika help
```

Run/create options:

| Flag | Purpose |
|---|---|
| `--rootfs PATH` | use a rootfs directory instead of an image |
| `--name NAME` | container name |
| `--hostname NAME` | UTS hostname |
| `--memory SIZE` | memory limit |
| `--memory-swap SIZE` | memory+swap limit; `0` disables swap |
| `--cpus FLOAT` | CPU quota |
| `--cpu-shares N` | relative CPU shares/weight |
| `--pids-limit N` | process limit |
| `--mount SRC:DST[:ro]` | bind mount |
| `-v, --volume SRC:DST[:ro]` | named volume or bind mount |
| `--network NAME` | named rootless network profile; implies bridge |
| `--restart POLICY` | `no`, `always`, `unless-stopped`, or `on-failure[:max]` |
| `--health-cmd CMD` | command health check |
| `--health-interval SEC` | health interval in seconds |
| `--health-timeout SEC` | health timeout in seconds |
| `--health-retries N` | failures before unhealthy |
| `--health-start-period SEC` | health grace period in seconds |
| `--no-healthcheck` | suppress a supplied health command |
| `-e, --env KEY=VALUE` | environment variable |
| `--user UID[:GID]` | numeric user inside the container |
| `--cap-add`, `--cap-drop` | capability control, including `ALL` |
| `--security-opt seccomp=unconfined` | disable the default seccomp filter |
| `--oom-score-adj N` | OOM score adjustment |
| `--uidmap`, `--gidmap` | repeatable `containerID:hostID:size` mappings |
| `--cgroup-manager MGR` | `auto`, `cgroupfs`, or `systemd` |
| `--net none\|host\|bridge` | network mode; bridge is rootless |
| `-p, --publish SPEC` | publish `[hostIP:]hostPort:containerPort[/tcp\|udp]`; requires rootless bridge |
| `--dns IP` | nameserver |
| `--rootless` | run in rootless mode |
| `-t, --tty` | allocate a pseudo-terminal |
| `-i, --interactive` | keep stdin attached |
| `-d, --detach` | run in the background |
| `--rm` | remove the foreground container when it exits |
| `--read-only` | make the rootfs read-only |
| `--stop-timeout SECONDS` | graceful stop budget |

## 14. Testing and debugging

```sh
make test                  # unit tests, no privileges
make check                 # vet, unit tests, build
sudo make integration      # rootful integration suite
make rootless-integration  # rootless pasta and manager suite
```

The rootful suite has 22 cases and covers lifecycle, storage, volumes, network
definitions, stats/events/formatted inspect, restart/health, systemd generation,
image metadata, security limits, exec, and cleanup. It skips rootless bridge
tests.

The rootless suite has 15 cases and covers pasta bridge DNS, port publishing,
non-root `--user`, named volumes and networks, stats/events, restart/health,
image metadata, seccomp, custom mappings, rootless cgroups, and cleanup.

Useful checks:

```bash
./bin/pika ps -a
./bin/pika inspect --format '{{json .}}' ID
./bin/pika events --since 10m
./bin/pika stats --no-stream ID
cat /proc/<pid>/cgroup
./bin/pika inspect -f '{{index .Cgroup "memory.current"}}' ID
./bin/pika inspect -f '{{.State.HealthLog}}' ID
```

For rootless bridge failures, inspect `<container-dir>/pasta.log`; for
restart/health failures, inspect `supervisor.log`, `inspect` health fields, and
`State.HealthLog`.

## 15. Troubleshooting

| Symptom | Likely cause | Fix |
|---|---|---|
| `crun not found` / `conmon not found` | missing dependency | install them or set `PIKA_CRUN`/`PIKA_CONMON` |
| Rootless create fails with `newuidmap`/`newgidmap` | missing helper tools | install uidmap/subuid tooling |
| Rootless bridge fails | pasta/tools missing, no subuid ranges, or helper failure | check `pasta.log`; verify pasta, unshare, nsenter, ip, and subordinate ranges |
| `rootful bridge networking is not supported` | rootful bridge requested | use rootless mode, `--net none`, or `--net host` |
| `publishing ports requires --net bridge` | `-p` used with another mode | use `--net bridge` or remove `-p` |
| Container exits immediately after `start` | workload failure or stale crun state | run foreground, check `container.log`, recreate with `pika rm` then `run` |
| `stop` leaves the container running | workload ignores `SIGTERM` and timed out | inspect logs; use `kill`/`rm -f` |
| State says `running` but no process exists | monitor or host failure | any `ps`/`inspect` reconciles; remove stale state with `rm -f` |
| Volume permission denied | `_data` is owned by container root or mode `0755` | adjust ownership in the image or use a non-root mapping that can write |
| `fuse-overlayfs` errors | rootless overlay unavailable | install `fuse-overlayfs`/`fusermount3`; non-root users fall back to copy |
| cgroup limits not applied | rootless cgroup not delegated | enable user systemd delegation or run rootful |
| health stays `starting` | start period not elapsed or command failing | inspect `.State.HealthLog` and container logs |
| systemd unit fails at boot | metadata cleared from the runtime state root, or no lingering | units do not recreate containers; use a persistent `PIKA_ROOT` and enable lingering where needed |

## 16. Roadmap

- Replace the in-tree registry client with go-containerregistry.
- Add LSM labeling and custom seccomp profiles.
- Improve rootless network isolation and shared-L2 support without a daemon.
- Add pods, a Compose subset, and a Docker-compatible REST API.
- Add image building/push if required.
- Add checkpoint/restore via CRIU.

Rootful bridge networking remains intentionally out of scope.

## 17. Glossary

- **OCI bundle:** a rootfs plus a `config.json` describing how to run it.
- **crun:** the OCI runtime that creates and starts the container.
- **conmon:** the per-container monitor that owns stdio, logs, attach, and exit
  status.
- **`__supervise`:** Pika's hidden per-container restart/health helper.
- **pasta:** rootless networking and port-forwarding helper.
- **snapshot:** extracted read-only image rootfs shared by containers.
- **overlay:** copy-on-write rootfs using a shared lower layer and a private
  upper/work pair.
- **named volume:** persistent data under `<storage-root>/volumes/<name>/_data`.
- **named network:** stored rootless pasta/DNS profile, not a shared L2
  segment.

## References

- Podman: <https://github.com/containers/podman>
- OCI runtime specification: <https://github.com/opencontainers/runtime-spec>
- crun: <https://github.com/containers/crun>
- conmon: <https://github.com/containers/conmon>
- pasta: <https://passt.top/>
- cgroup v2: <https://www.kernel.org/doc/html/latest/admin-guide/cgroup-v2.html>
