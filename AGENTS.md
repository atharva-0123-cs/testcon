# AGENTS.md

## Project state

Pika is a daemonless container manager in Go (`github.com/atharva/pika`). It
owns image/state/lifecycle management, delegates execution to **crun**, and
delegates monitoring to **conmon**. There is no in-tree runtime or manager
daemon.

- The only hidden CLI command is `__supervise`, a per-container restart/health
  helper; every other command is short-lived.
- Implemented: OCI bundles, conmon lifecycle/logs/attach plumbing, bbolt state,
  containers/storage image and container layers (overlay rootful, vfs
  rootless), legacy content-addressed migration, images and volumes,
  rootless pasta bridge + DNS/publish, stats/events/formatted inspect,
  restart/health, and systemd generation.
- Not implemented / out of scope: go-containerregistry (still an in-tree
  registry client), LSM profiles/custom seccomp, rootful bridge networking,
  pods/Compose/REST API, and image build/push.
- Dispatch is Cobra: `internal/cli/root.go` owns the command tree and exit-code
  bridge; `Run` delegates to it. `container` and `image` noun-first groups are
  thin aliases over the existing top-level commands; `container.go` holds the
  container group dispatcher. Cobra/pflag parses leaf flags and forwards a
  canonical flag list to the existing stdlib `flagSet` command implementations
  in this migration phase.
- `DOCS.md` is the detailed reference; `README.md` is the quick start;
  `man/pika.1` is the manual page.

## Commands

```sh
make build          # rebuild bin/pika
make check          # vet -> unit tests -> build
make fmt            # go fmt ./...
make test           # go test ./...
make vet            # go vet ./...
sudo make integration
make rootless-integration   # run as a normal user, not root
```

Run a focused test with:

```sh
go test ./internal/cli -run TestExpandShortFlags
```

Always run `make build` before manual CLI checks; `bin/pika` goes stale after
source edits. Finish code changes with `make check`. CI runs vet/test/build and
`sudo -E make integration`; `make rootless-integration` is not in CI.

## Current architecture

- `cmd/pika/main.go`: dispatch entrypoint to `internal/cli.Run`.
- `internal/cli/root.go`: Cobra command tree, aliases, help, exit-code bridge.
- `internal/cli/cli.go`: commands, flags, lifecycle, output.
  `supervise.go`: hidden `__supervise`, restart policy, health loops.
  `container.go`, `stats.go`, `events.go`, `network.go`, `generate.go`,
  `image.go`: subcommands and noun-first aliases.
- `internal/oci/bundle.go`: converts `internal/spec.Config` to OCI
  `config.json` (spec 1.0.2). `internal/spec/`: Pika's internal config.
- `internal/runtime/backend.go`: runtime interface. `runtime/crun/`: crun
  wrapper. `runtime/conmon/`: create handshake, attach, exit status.
- `internal/state/`: bbolt state, legacy `state.json` migration, health and
  supervisor fields, dead-process reconciliation.
- `internal/storage/`: `containers/storage` image and container layers (vfs
  rootless, overlay rootful), lazy migration of legacy content-addressed
  snapshots, and named volumes under `volumes/<name>/_data`. `containers.go`
  owns the containers/storage adapter; the rest of the package keeps blobs and
  volumes.
- `internal/image/`: in-tree OCI registry client, layer download, image
  metadata, and `Pull`/`Import`/`List`/`Remove`/`Prune` over the
  containers/storage image store.
- `internal/archive/`: tar/layer extraction and whiteouts. `internal/caps/`:
  capability sets. `internal/idmap/`, `internal/seccomp/`,
  `internal/cgroupfs/`, `internal/event/`: supporting packages.
- `internal/network/`: publish parsing, pasta command construction, the rootless
  netns helper used by conmon, and named network profiles at
  `<storage-root>/networks/<name>.json`.
- Each container has two configs: `<dir>/config.json` is Pika's spec;
  `<dir>/bundle/config.json` is the generated OCI config. Do not confuse them.

conmon owns detached containers (stdio, logs, attach socket, exit status).
Foreground `run` dials conmon's attach socket for stdio, and `logs` reads
`container.log`. `start` calls `crun start`. Detached containers with
`--restart` or a health check launch `__supervise`; foreground `run` runs its
own restart/health loop. Named networks are pasta/DNS profiles, not shared L2
networks.

## Runtime paths and environment

- Rootless state: `$XDG_RUNTIME_DIR/pika` (normally `/run/user/<uid>/pika`);
  falls back to `/tmp/pika-<uid>`.
- Rootful state: `/run/pika`
- Rootless storage: `$XDG_DATA_HOME/pika/storage` (normally
  `~/.local/share/pika/storage`)
- Rootful storage: `/var/lib/pika/storage`
- Container dir: `config.json` (Pika spec), `bundle/config.json` (OCI),
  `container.log`, `exit/`, `sockets/`, `supervisor.log`, `no-restart`.
- crun runtime root: `<state-root>/crun`
- Netns handles: `<state-root>/netns/<id>`
- Events: `<state-root>/events.jsonl`
- Overrides: `PIKA_ROOT`, `PIKA_STORAGE_ROOT`, `PIKA_STORAGE_RUN_ROOT`,
  `PIKA_STORAGE_DRIVER`, `PIKA_CRUN`, `PIKA_CONMON`, `PIKA_PASTA`

Do not use `sudo ./bin/pika` to inspect rootless containers: it uses a separate
rootful state and image store. Use `./bin/pika` for rootless work.

## Testing and environment gotchas

- Unit tests need no privileges. Both integration suites are Python 3 scripts
  and pull `alpine:3.20` (registry network access).
- `sudo make integration` runs `test/integration/run.py`, requires root and
  cgroup v2, and mutates host cgroups and networking. It has 23 cases plus
  cpu/pids cases that skip when the controllers are unavailable.
- `make rootless-integration` runs `test/integration/rootless.py`, must run as
  non-root, and has 16 cases. It needs `pasta`, `unshare`, `nsenter`, `ip`,
  `newuidmap`, `newgidmap`, and `mount` (the harness does not check `mount`,
  but conmon does).
- New integration cases must append resources to the harness `names`,
  `volumes`, and `networks` lists so cleanup removes them; also assert
  supervisor, netns, and pasta cleanup. Shared helpers live in
  `test/integration/common.py`.
- Rootful `--net bridge` is intentionally rejected. Rootless bridge port
  publishing is handled by pasta; there is no rootlessport helper.
- Rootless bridge and non-root `--user` wrap conmon in
  `unshare --user --map-root-user --map-auto --mount --propagation private`;
  network mode additionally runs the netns script. Paths needed by that flow
  must exist in the wrapped mount namespace.
- Rootless container rootfs uses a containers/storage vfs layer with a private
  full copy of the image: Pika runs outside a user namespace, so it cannot
  create a parented layer or use fuse-overlayfs (which cannot chown upper-layer
  files to subordinate IDs). Without `user_allow_other`, subordinate UIDs also
  cannot access a FUSE mount.
- Rootless containers use the user systemd cgroup manager when available and
  fall back to cgroupfs; `--cgroup-manager` forces a mode. conmon gets
  `--systemd-cgroup` and passes it to crun.
- containers/storage uses `vfs` for rootless image layers because overlay's
  private mount setup needs CAP_SYS_ADMIN in the current mount namespace. Pika
  creates one flattened writable layer per image and mounts that layer, rather
  than using `MountImage`/ID-mapped copies. Rootful uses overlay with a vfs
  fallback; `PIKA_STORAGE_DRIVER` overrides the choice. `main` calls
  `reexec.Init` for containers/storage helper processes.
- Rootless uid/gid maps are translated into the outer helper namespace before
  being written to the OCI config; rootful maps are written as host IDs.
  Rootful custom maps run, but the rootfs stays owned by host root.
- Seccomp is a default denylist in `internal/seccomp`; `--security-opt
  seccomp=unconfined` disables it. Custom profiles and AppArmor/SELinux
  labeling are not implemented.
- A memory limit defaults to no swap (`memory.swap.max=0`) unless
  `--memory-swap` is set.

## Conventions

- Go 1.25 (`go.mod` pins 1.25.9); the Makefile exports `CGO_ENABLED=0`. Do not
  add CGO dependencies.
- Keep dependencies minimal; use the standard library where practical.
- The command tree uses Cobra (`github.com/spf13/cobra`) and pflag for leaf
  flags; `internal/cli/flags.go` registers them and `root.go` forwards canonical
  flags to the existing stdlib `flagSet` implementations. Combined short flags
  such as `-it` and legacy long spellings such as `--i` remain supported.
  Interspersed flags are disabled, so as before flags must come before the first
  positional argument. Later CLI work can move command implementations off the
  stdlib `flagSet` bridge.
- Default rootless user namespaces are delegated to crun; explicit
  `--uidmap`/`--gidmap` mappings are translated for the rootless helper and
  written into the OCI config.
- Add a regression test for new lifecycle/state behavior. `make check` must
  pass before finishing.
