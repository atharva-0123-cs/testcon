# AGENTS.md

## Project state

Pika is a daemonless container manager written in Go (`github.com/atharva/pika`).
It uses **crun** as the OCI runtime and **conmon** for monitoring.

- `README.md`, `DOCS.md`, and current code describe the crun-based manager and
  its Phase 7 features.
- The builtin runtime (`internal/runtime/supervisor.go`, `internal/runtime/init.go`,
  `internal/cgroup`, `internal/rootfs`, and `internal/network`) has been removed.
  `cmd/pika/main.go` no longer has hidden runtime entry points. The only hidden
  CLI command is `__supervise`, a per-container restart/health helper.

### Migration status

- Done: OCI bundle generation, crun client, conmon monitoring, bbolt state,
  content-addressed storage with overlay/fuse-overlayfs,
  `run`/`create`/`start`/`stop`/`kill`/`rm`/`exec`/`logs`/`attach`/`rmi`,
  named volumes, user-defined network profiles, rootless bridge networking with
  pasta, DNS forwarding, `-p/--publish`, `stats`, `events`, formatted `inspect`,
  restart policies, health checks, `generate systemd`, and image
  metadata/pruning.
- Not done: go-containerregistry (still an in-tree registry client) and LSM
  profiles. Rootful bridge networking is intentionally out of scope.

## Commands

```sh
make build          # rebuild bin/pika
make check          # vet -> unit tests -> build
make fmt            # gofmt all Go packages
make test           # go test ./...
make vet            # go vet ./...
sudo make integration
make rootless-integration   # rootless pasta and Phase 7 manager suite
```

Run a focused test with:

```sh
go test ./internal/cli -run TestExpandShortFlags
```

Always run `make build` before manual CLI checks; `bin/pika` is easy to leave
stale after source edits. Finish code changes with `make check`.

## Current architecture

- `cmd/pika/main.go`: dispatch.
- `internal/cli/cli.go`: commands, flags, lifecycle, output.
- `internal/oci/bundle.go`: converts `internal/spec.Config` to OCI `config.json`
  (spec version 1.0.2).
- `internal/runtime/backend.go`: runtime interface.
- `internal/runtime/crun/`: crun command wrapper.
- `internal/runtime/conmon/`: conmon create handshake, attach, and exit status.
- `internal/spec/`: Pika’s internal container config.
- `internal/idmap/`: `--uidmap`/`--gidmap` parsing, subordinate ID lookup, and
  translation for the rootless helper namespace.
- `internal/seccomp/`: default seccomp denylist; disabled with
  `--security-opt seccomp=unconfined`.
- `internal/cgroupfs/`: cgroup v2 lookup via `/proc/<pid>/cgroup` and stats
  reads.
- `internal/event/`: JSON-lines lifecycle event log at
  `<state-root>/events.jsonl`.
- `internal/state/`: bbolt state with legacy `state.json` migration, health and
  supervisor fields, and dead-process reconciliation.
- `internal/storage/`: content-addressed blobs and snapshots, overlay mounts,
  fuse-overlayfs fallback, per-container upper/work cleanup, and named volume
  directories under `volumes/<name>/_data`.
- `internal/image/`: in-tree registry client, layer download, snapshot
  metadata, and `Pull`/`Import`/`List`/`Remove`/`Prune`; not
  go-containerregistry yet.
- `internal/network/`: publish-spec parsing, pasta command construction, the
  rootless netns helper used by conmon, and named network profiles stored under
  `<storage-root>/networks/<name>.json`.
- `internal/cli/supervise.go`: hidden `__supervise` loop, restart policy,
  health checks, no-restart markers, and supervisor lifecycle.
- `internal/cli/stats.go`, `events.go`, `network.go`, `generate.go`, `image.go`:
  Phase 7 commands.

`pika create`, `run` (foreground and detached), `logs`, and `attach` use
conmon; foreground `run` attaches to conmon for stdio. `pika start` calls
`crun start`. conmon writes logs and exit status beneath the container
directory (`exit/`, `container.log`). Detached containers with `--restart` or a
health check launch `__supervise`; foreground `run` runs its own restart/health
loop. Named networks are profiles for pasta DNS and are not shared L2 networks.

## Runtime paths and environment

- Rootless state: `$XDG_RUNTIME_DIR/pika` (normally `/run/user/<uid>/pika`)
- Rootful state: `/run/pika`
- Rootless storage: `~/.local/share/pika/storage`
- Rootful storage: `/var/lib/pika/storage`
- crun runtime root: `<state-root>/crun`
- Netns handles: `<state-root>/netns/<id>`
- Events: `<state-root>/events.jsonl`
- Supervisors: `<container-dir>/supervisor.log`, `no-restart`; last health
  output is in `State.HealthLog`
- Overrides: `PIKA_ROOT`, `PIKA_STORAGE_ROOT`, `PIKA_CRUN`, `PIKA_CONMON`,
  `PIKA_PASTA`

Do not use `sudo ./bin/pika` to inspect rootless containers: it uses a separate
rootful state and image store. Use `./bin/pika` for rootless work.

## Testing and environment gotchas

- Unit tests need no privileges.
- `sudo make integration` requires root and cgroup v2; it mutates host cgroups
  and networking. CI gives it a 20-minute timeout. It covers lifecycle,
  storage, volumes, network definitions, stats/events/formatted inspect,
  restart/health, systemd generation, image metadata, and security limits, and
  skips rootless bridge tests.
- `test/integration/rootless.sh` (`make rootless-integration`) covers pasta
  bridge, DNS, publish, non-root `--user`, named network profiles,
  stats/events, restart/health, and image metadata as a normal user.
- New integration cases should assert cleanup of containers, volumes, networks,
  and supervisor processes. The rootful suite currently has 22 tests; the
  rootless suite has 15.
- Rootless `--net bridge` needs `pasta`, `unshare`, `nsenter`, `ip`, and
  subordinate UID/GID ranges (`newuidmap`/`newgidmap`). Rootful `--net bridge`
  is intentionally rejected; only rootless bridge networking is supported.
- Rootless bridge port publishing is handled by pasta; there is no rootlessport
  helper.
- `pika create`/detached `run`/`logs`/`attach` launch conmon inside
  `unshare --user --map-root-user --map-auto --mount`; rootless containers with
  a non-root `--user` use the same wrapper. Be careful when adding paths that
  must be visible in that mount namespace.
- Rootless non-root `--user` containers use the storage copy driver: without
  `user_allow_other`, fuse-overlayfs denies access from subordinate UIDs.
- Rootless containers use the user systemd cgroup manager when available and
  fall back to cgroupfs. `--cgroup-manager` forces either mode. Conmon gets
  `--systemd-cgroup` and passes the same flag to crun.
- Rootless custom mappings are translated to the outer helper namespace before
  being written to the OCI config; rootful mappings are written as host IDs.
- Rootful custom mappings can execute but the rootfs stays owned by the host
  root, so non-root mapped container users may not be able to write it.
- The built-in seccomp denylist lives in `internal/seccomp`; custom profiles and
  AppArmor/SELinux labeling are not implemented. `--security-opt
  seccomp=unconfined` disables the default filter.
- A memory limit defaults to no swap (`memory.swap.max=0`) unless
  `--memory-swap` is set.

## Conventions

- Go 1.25.9; `CGO_ENABLED=0` is exported by the Makefile. Do not add CGO
  dependencies.
- Keep dependencies minimal; use the standard library where practical.
- CLI parsing uses the stdlib `flag` package plus Pika’s `flagSet` wrapper,
  including combined short flags such as `-it`.
- Use `make fmt` on Go files.
- Default rootless user namespaces are delegated to crun; explicit
  `--uidmap`/`--gidmap` mappings are translated and written into the OCI config.
- Add a regression test for new lifecycle/state behavior. `make check` must pass
  before finishing.
