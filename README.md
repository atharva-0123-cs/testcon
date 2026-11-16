# Pika

A small, daemonless container manager written in Go. Pika owns the image,
state, and lifecycle management; it delegates container execution to
[**crun**](https://github.com/containers/crun) and monitoring to
[**conmon**](https://github.com/containers/conmon).

Pika is not a daemon. Every command is a short-lived CLI, while the conmon
process for a detached container keeps running and owns its stdio, logs,
attach socket, and exit status. Restart policies and health checks use a
short-lived `__supervise` helper per container; there is no manager daemon.

## Features

- OCI lifecycle: `run`, `create`, `start`, `restart`, `stop`, `kill`, `rm`,
  `ps`, `attach`, and `inspect`
- `crun` generates and runs OCI bundles; conmon provides detached-container
  survival, log collection, attach, and exit codes
- `logs`, `logs -f`, `attach`, and `exec`
- Image pull from OCI/Docker registries, local import, `images`, `rmi`, image
  metadata inspection, and unused-blob pruning
- `containers/storage` image and container layers with rootful overlay and
  rootless vfs backed by a private full copy
- bbolt-backed container state with automatic migration from the old
  `state.json` format
- Namespaces, cgroup v2 resource limits, capability add/drop, a default
  seccomp denylist, `noNewPrivileges`, rlimits, masked paths, read-only rootfs,
  bind mounts, named volumes (`volume create|ls|inspect|rm`), and TTY support
- Rootless operation with user namespaces, multi-range UID/GID mappings, and
  pasta networking
- `--net none`, `--net host`, and rootless `--net bridge` with pasta
- Bridge DNS forwarding, `-p/--publish` port mapping, and named network profiles
- Rootless cgroups through the user systemd manager when available, with a
  cgroupfs fallback
- `stats`, JSON-lines `events`, and `inspect --format` templates
- Restart policies, health checks, and per-container restart/health supervision
- `generate systemd` units for existing containers

## Requirements

- Linux with cgroup v2
- Go 1.25+
- `crun` and `conmon` in `PATH`
- Rootless user namespaces (`newuidmap`/`newgidmap` where required by your
  distribution)
- For rootless `--net bridge`: `pasta`, `unshare`, `nsenter`, `ip`, and
  subordinate UID/GID ranges

`PIKA_CRUN`, `PIKA_CONMON`, and `PIKA_PASTA` override the runtime, monitor, and
pasta binaries.

## Build

```sh
make build          # CGO_ENABLED=0 go build -o bin/pika ./cmd/pika
make check          # vet + unit tests + build
sudo make integration
make rootless-integration
```

The manual page is available at [`man/pika.1`](./man/pika.1):

```sh
man ./man/pika.1
```

## Quick start

```sh
./bin/pika pull alpine:3.20
./bin/pika run --rm --net none alpine:3.20 -- sh -c 'echo hello from $(hostname)'
./bin/pika run --rm --net bridge alpine:3.20 -- sh -c 'wget -qO- https://example.com'

./bin/pika run -d --name web --net bridge -p 8080:80 \
  busybox:latest httpd -f -p 80
curl http://127.0.0.1:8080/
./bin/pika logs web
./bin/pika exec web -- id
./bin/pika stop web
./bin/pika rm web

./bin/pika run --rm -v appdata:/data alpine:3.20 -- sh -c 'echo hello > /data/note'
./bin/pika run --rm -v appdata:/data:ro alpine:3.20 -- cat /data/note
./bin/pika volume ls
./bin/pika volume rm appdata

./bin/pika network create --dns 1.1.1.1 dev
./bin/pika run --rm --network dev alpine:3.20 -- cat /etc/resolv.conf
./bin/pika network rm dev

./bin/pika run -d --name worker --net none --restart on-failure:3 \
  --health-cmd 'test -f /tmp/ready' --health-interval 2 \
  alpine:3.20 -- sh -c 'sleep 1; touch /tmp/ready; sleep 300'
./bin/pika stats --no-stream worker
./bin/pika inspect --format '{{.State.Status}} {{.State.Health}}' worker
./bin/pika events --since 10m
./bin/pika stop worker
./bin/pika generate systemd --name worker
./bin/pika rm worker

./bin/pika rmi alpine:3.20
```

Runtime state uses the per-user runtime directory; images and persistent
storage live under the data directory:

- rootless state: `$XDG_RUNTIME_DIR/pika` (normally `/run/user/<uid>/pika`)
- rootful state: `/run/pika`
- rootless storage: `~/.local/share/pika/storage`
- rootful storage: `/var/lib/pika/storage`

Override the runtime state root with `PIKA_ROOT` and persistent storage with
`PIKA_STORAGE_ROOT`. Do not inspect rootless containers with
`sudo ./bin/pika`: rootless and rootful use separate state and storage trees.

## Command groups

The existing top-level commands remain available. Pika also accepts
Podman-style noun-first aliases for containers and images:

```sh
./bin/pika container
./bin/pika container run -d --name web alpine:3.20 -- sleep 300
./bin/pika container ps
./bin/pika container ps -a
./bin/pika container inspect web
./bin/pika container attach web
./bin/pika container logs -f web
./bin/pika container exec -it web -- sh
./bin/pika container stop web

./bin/pika image
./bin/pika image list
./bin/pika image inspect alpine:3.20
./bin/pika image pull alpine:3.20
./bin/pika image rm alpine:3.20
```

`pika images` and `pika image list` use Podman-style repository, tag, image ID,
age, and size columns. `pika ps` and `pika container list` use container ID,
image, command, age, status, ports, and name columns. Commands that accept an
image can use a full image reference, full digest, or a unique short image ID.

## Architecture

```text
pika CLI
  |-- bbolt state             container metadata, bundle and process paths
  |-- image storage           containers/storage layers, blobs, metadata
  |-- network manager         named profiles, rootless netns, pasta, publish
  |-- event log               JSON-lines lifecycle events
  |-- supervisor              per-container restart and health helper
  `-- conmon                  stdio, logs, attach, exit status
          |
          v
        crun                  OCI create/start/exec/delete
          |
          v
      container
```

`pika create` starts conmon, which asks crun to create the container and then
waits. `pika start` asks crun to start the created container, while conmon keeps
collecting output and writes the workload exit code. Foreground `run` attaches
to conmon so stdout and stderr are streamed directly. Plain foreground output is
not replayed from the log file.

Each container directory contains its OCI bundle, `container.log`, `pid`,
`conmon.pid`, `sockets/`, and `exit/`. Detached containers with a restart policy
or health check get a per-container `__supervise` helper plus `supervisor.log`;
foreground runs use a CLI restart loop and may use the helper for health
checks. Lifecycle events are appended to
`<state-root>/events.jsonl`. Containers using bridge networking get a
persistent netns handle under `<state-root>/netns/<id>` and a
`pasta.pid`/`pasta.log` pair. The rootfs is a `containers/storage` layer mount
(overlay rootful, vfs rootless); `inspect` reports its path as `config.rootfs`.

## Resource limits

```sh
./bin/pika run --rm --memory 32m --cpus 0.2 --pids-limit 128 \
  --net none alpine:3.20 -- sh -c 'echo limited'
```

Limits are passed to crun as OCI resources. A memory limit also disables swap
unless `--memory-swap` is set. Rootless containers use the user systemd cgroup
manager automatically when it is available, falling back to the current
delegated cgroup. Force one with `--cgroup-manager cgroupfs|systemd`.

## Security defaults

Containers get a reduced capability set, `no_new_privs`, masked and read-only
`/proc` and `/sys` paths, `RLIMIT_NOFILE=1024`, `RLIMIT_CORE=0`, a private
`/tmp` tmpfs, and a seccomp denylist that blocks mount, namespace, tracing,
keyring, BPF, io_uring, and other high-risk syscalls. Override the seccomp
policy or tune the OOM score with:

```sh
./bin/pika run --rm --security-opt seccomp=unconfined --net none alpine:3.20 -- id
./bin/pika run --rm --oom-score-adj 100 --net none alpine:3.20 -- cat /proc/self/oom_score_adj
```

Custom user-namespace mappings use repeatable `--uidmap`/`--gidmap` flags
(`containerID:hostID:size`); both flags are required together:

```sh
./bin/pika run --rm --net none \
  --uidmap 0:100000:65536 --gidmap 0:100000:65536 \
  alpine:3.20 -- id
```

## Volumes

Named volumes persist across container removal and are stored beneath
`<storage-root>/volumes/<name>/_data`. `-v` creates a missing named volume
implicitly; sources starting with `/` or `.` are bind mounts instead.

```sh
./bin/pika volume create appdata
./bin/pika run --rm -v appdata:/data alpine:3.20 -- sh -c 'echo hello > /data/note'
./bin/pika run --rm --volume appdata:/data:ro alpine:3.20 -- cat /data/note
./bin/pika volume inspect appdata
./bin/pika volume rm appdata
```

`pika volume rm` refuses to remove a volume referenced by a container. Use
`-f/--force` to ignore a missing volume. Named volume directories are created
mode `0755`; non-root container users may need the image to fix ownership before
writing.

## Networking

Rootless `--net bridge` creates a network namespace and runs `pasta` to copy host
routes and DNS. The container resolver defaults to `169.254.1.1`; use `--dns` to
override it. Ports are published natively by pasta:

```sh
# [hostIP:]hostPort:containerPort[/tcp|/udp]
./bin/pika run --rm --net bridge -p 8080:80 busybox:latest -- nc -l -p 80
./bin/pika run --rm --net bridge -p 127.0.0.1:5353:53/udp alpine:3.20 -- ...
./bin/pika run --rm --net bridge --dns 1.1.1.1 alpine:3.20 -- nslookup example.com
```

Port publishing requires `--net bridge`. Rootful `--net bridge` is not
supported; bridge networking is rootless-only. Netns handles and pasta
processes are removed with the container.

Named networks are saved rootless bridge profiles with optional DNS servers:

```sh
./bin/pika network create --dns 1.1.1.1 dev
./bin/pika network ls
./bin/pika network inspect dev
./bin/pika run --rm --network dev alpine:3.20 -- cat /etc/resolv.conf
./bin/pika network rm dev
```

A named network does not create a shared L2 segment. Rootless containers still
cannot address one another directly; use published ports, `--net host`, or an
external network service for cross-container traffic. `network rm` refuses to
remove a network used by a container; `-f/--force` only ignores a missing
network.

## Observability

```sh
./bin/pika stats                 # streaming CPU, memory, and PIDs
./bin/pika stats --no-stream ID
./bin/pika inspect --format '{{.State.Status}} {{.Config.RestartCount}}' ID
./bin/pika inspect -f '{{json .}}' ID
./bin/pika events --since 10m
./bin/pika events --follow
```

`stats` reads cgroup v2 counters through the container's PID. `events` appends
JSON-lines lifecycle records (`create`, `start`, `die`, `stop`, `kill`,
`restart`, `restart-failed`, `destroy`) to `<state-root>/events.jsonl`; `--since`
and `--until` accept durations or timestamps, and `--follow` keeps streaming
while reconciling exited containers. `inspect --format` accepts Go templates and
the `json`, `join`, `lower`, and `upper` helpers.

## Restart and health

```sh
./bin/pika run -d --name app --restart always --net none alpine:3.20 -- sleep 300
./bin/pika run -d --name app --restart on-failure:3 --net none alpine:3.20 -- false
./bin/pika restart app

./bin/pika run -d --name app --net none \
  --health-cmd 'test -f /tmp/ready' \
  --health-interval 5 --health-timeout 2 --health-retries 3 \
  --health-start-period 10 alpine:3.20 -- sh -c 'touch /tmp/ready; sleep 300'
./bin/pika ps
```

Restart policies are `no`, `always`, `unless-stopped`, and `on-failure[:max]`.
Detached containers use a per-container supervisor for restarts and health;
foreground runs restart in the CLI loop while a helper performs health checks.
Pika remains daemonless. Health checks run through crun and report `starting`,
`healthy`, or `unhealthy` in `inspect`; `ps` shows the state as a suffix.
`--restart` cannot be combined with `--rm`. `--rm` is only supported by a
foreground `run`; it is rejected with `--detach` or `create`.
`--no-healthcheck` suppresses a supplied `--health-cmd`; image-defined health
checks are not imported yet.

## systemd units

`generate systemd` prints a unit by default, or writes it with `--files`:

```sh
./bin/pika generate systemd --name web
./bin/pika generate systemd --files web
```

The container must already exist; generated units use `Type=forking`, point at
conmon's PID file, and map start/stop/reload to Pika. Rootless units need
lingering for the user manager to run after logout:
`loginctl enable-linger "$USER"`. Units manage existing containers and do not
recreate them after reboot; default state roots are cleared at boot.

## Images and storage

Images are downloaded from registries with Pika's in-tree client, verified by
digest, and stored as `containers/storage` image layers. Layers are applied in
order into one flattened image layer. Each container also gets a writable
`containers/storage` layer, so image data is never modified.

Rootless image and container storage uses the vfs driver; rootful storage uses
overlay. Legacy Pika snapshots are migrated lazily. Rootful containers get an
overlay child layer whose parent is the image's top layer. Rootless containers
get an unparented vfs layer with a private full copy: Pika runs outside a user
namespace, so it cannot create parented vfs layers or use fuse-overlayfs to
chown files to subordinate IDs. `pika rmi` removes image references and their
storage images; pruning collects unreferenced layers and legacy blobs.

`images` lists repository, tag, image ID, age, and size. `image inspect`
reports architecture, OS, labels, layers, and the stored rootfs. Image metadata
is backfilled from stored blobs for older images:

```sh
./bin/pika images
./bin/pika images list
./bin/pika image inspect alpine:3.20
./bin/pika image inspect c64c687cbea9
./bin/pika image pull alpine:3.20
./bin/pika image rm alpine:3.20
./bin/pika image prune       # remove unreferenced layers and legacy blobs
./bin/pika image prune -a    # also remove images unused by containers
```

## Testing

Unit tests need no privileges:

```sh
make test
```

The rootful integration tests require root, cgroup v2, and a working container
host:

```sh
sudo make integration
```

The rootless suite runs as your normal user and covers pasta bridge networking,
DNS, port publishing, non-root `--user`, named networks/volumes, stats/events,
restart/health, and image metadata. The current suites contain 22 rootful and
16 rootless cases:

```sh
make rootless-integration
```
See [DOCS.md](DOCS.md) for the design.
