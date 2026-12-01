# Pika CLI Command Coverage Report

Generated: 2026-11-18 11:48:34 

## Result

**154 / 154 checks passed** (0 failed). Every command and option listed in
`./bin/pika help` was executed against the locally built binary and the working
rootless environment.

## Environment

| Item | Value |
| --- | --- |
| Binary | `/home/atharva/code/pika/bin/pika` (rebuilt with `make build`) |
| User | uid 1000 (rootless) |
| OS / kernel | Fedora Linux 43 (WSL), 6.6.87.2-microsoft-standard-WSL2 |
| Go | go1.25.9 linux/amd64 |
| crun | 1.27 |
| conmon | 2.2.1 |
| pasta | 0^20260120.g386b5f5 |
| Images used | `alpine:3.20`, `busybox:latest` (plus temporary imported images) |

## Summary by area

| Area | Checks | Passed | Failed |
| --- | ---: | ---: | ---: |
| Info & help | 18 | 18 | 0 |
| Run (foreground) | 23 | 23 | 0 |
| Lifecycle | 22 | 22 | 0 |
| Container aliases | 15 | 15 | 0 |
| Volumes | 11 | 11 | 0 |
| Networks | 11 | 11 | 0 |
| Restart & health | 6 | 6 | 0 |
| Observability | 6 | 6 | 0 |
| Rootfs mode | 4 | 4 | 0 |
| UID/GID maps | 1 | 1 | 0 |
| Attach | 2 | 2 | 0 |
| systemd generation | 4 | 4 | 0 |
| Images | 9 | 9 | 0 |
| Images (isolated storage) | 4 | 4 | 0 |
| Polling | 6 | 6 | 0 |
| Cleanup | 12 | 12 | 0 |
| **Total** | **154** | **154** | **0** |

## Detailed results

### Info & help

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 1 | version | `pika version` | 0 | 0.01s | PASS |
| 2 | help | `pika help` | 0 | 0.01s | PASS |
| 3 | help run | `pika help run` | 0 | 0.01s | PASS |
| 4 | images | `pika images` | 0 | 0.01s | PASS |
| 5 | images ls | `pika images ls` | 0 | 0.01s | PASS |
| 6 | images list | `pika images list` | 0 | 0.01s | PASS |
| 7 | image ls | `pika image ls` | 0 | 0.01s | PASS |
| 8 | image list | `pika image list` | 0 | 0.01s | PASS |
| 9 | image (usage) | `pika image` | 2 | 0.01s | PASS |
| 10 | container (usage) | `pika container` | 2 | 0.01s | PASS |
| 11 | image inspect tag | `pika image inspect alpine:3.20` | 0 | 0.01s | PASS |
| 12 | image inspect by short id | `pika image inspect c64c687cbea9` | 0 | 0.01s | PASS |
| 13 | ps | `pika ps` | 0 | 0.01s | PASS |
| 14 | ps -a | `pika ps -a` | 0 | 0.01s | PASS |
| 15 | container ps | `pika container ps` | 0 | 0.02s | PASS |
| 16 | container ps -a | `pika container ps -a` | 0 | 0.01s | PASS |
| 17 | container ls -a | `pika container ls -a` | 0 | 0.01s | PASS |
| 18 | container list -a | `pika container list -a` | 0 | 0.01s | PASS |

### Run (foreground)

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 19 | run foreground basic | `pika run --rm --net none --name rp82589-fg alpine:3.20 -- sh -c 'echo FG_OK'` | 0 | 0.6s | PASS |
| 20 | run no separator | `pika run --rm --net none alpine:3.20 sh -c 'echo NOSEP_OK'` | 0 | 0.6s | PASS |
| 21 | run --rootless flag | `pika run --rm --rootless --net none alpine:3.20 -- id -u` | 0 | 0.65s | PASS |
| 22 | run --env | `pika run --rm --net none -e FOO=bar --env BAZ=qux alpine:3.20 -- sh -c 'echo $FOO-$BAZ'` | 0 | 0.73s | PASS |
| 23 | run --hostname | `pika run --rm --net none --hostname myhost alpine:3.20 -- hostname` | 0 | 2.01s | PASS |
| 24 | run --user | `pika run --rm --net none --user 1000:1000 alpine:3.20 -- sh -c 'id -u; id -g'` | 0 | 1.03s | PASS |
| 25 | run --memory | `pika run --rm --net none --memory 32m alpine:3.20 -- sh -c 'echo MEM_OK'` | 0 | 0.66s | PASS |
| 26 | run --memory-swap | `pika run --rm --net none --memory 32m --memory-swap 64m alpine:3.20 -- sh -c 'echo SWAP_OK'` | 0 | 1.56s | PASS |
| 27 | run --cpus | `pika run --rm --net none --cpus 0.5 alpine:3.20 -- sh -c 'echo CPU_OK'` | 0 | 1.36s | PASS |
| 28 | run --cpu-shares | `pika run --rm --net none --cpu-shares 512 alpine:3.20 -- sh -c 'echo SHARES_OK'` | 0 | 2.93s | PASS |
| 29 | run --pids-limit | `pika run --rm --net none --pids-limit 64 alpine:3.20 -- sh -c 'echo PIDS_OK'` | 0 | 1.55s | PASS |
| 30 | run --cap-add/--cap-drop | `pika run --rm --net none --cap-add NET_RAW --cap-drop MKNOD alpine:3.20 -- grep '^CapEff' /proc/self/status` | 0 | 1.5s | PASS |
| 31 | run --security-opt seccomp=unconfined | `pika run --rm --net none --security-opt seccomp=unconfined alpine:3.20 -- sh -c 'busybox unshare -U true && echo SECC...` | 0 | 0.54s | PASS |
| 32 | run --oom-score-adj | `pika run --rm --net none --oom-score-adj 100 alpine:3.20 -- cat /proc/self/oom_score_adj` | 0 | 0.59s | PASS |
| 33 | run --read-only | `pika run --rm --net none --read-only alpine:3.20 -- sh -c 'touch /x'` | 1 | 0.41s | PASS |
| 34 | run --cgroup-manager cgroupfs | `pika run --rm --net none --cgroup-manager cgroupfs alpine:3.20 -- id -u` | 0 | 0.35s | PASS |
| 35 | run --cgroup-manager systemd | `pika run --rm --net none --cgroup-manager systemd alpine:3.20 -- id -u` | 0 | 0.4s | PASS |
| 36 | run --net none | `pika run --rm --net none alpine:3.20 -- sh -c 'echo NETNONE_OK'` | 0 | 0.39s | PASS |
| 37 | run --net host | `pika run --rm --net host alpine:3.20 -- sh -c 'echo NETHOST_OK'` | 0 | 0.35s | PASS |
| 38 | run --net bridge DNS | `pika run --rm --net bridge alpine:3.20 -- cat /etc/resolv.conf` | 0 | 1.22s | PASS |
| 39 | run --net bridge --dns | `pika run --rm --net bridge --dns 1.1.1.1 alpine:3.20 -- cat /etc/resolv.conf` | 0 | 1.08s | PASS |
| 40 | run -p require bridge (negative) | `pika run --rm --net none -p 8080:80 alpine:3.20 -- true` | 1 | 0.25s | PASS |
| 41 | run --mount bind ro | `pika run --rm --net none --mount /tmp/pika-report/bind:/mnt:ro alpine:3.20 -- cat /mnt/hello` | 0 | 0.43s | PASS |

### Lifecycle

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 54 | create (returns id) | `pika create --name rp82589-life --net none alpine:3.20 -- sh -c 'echo CREATED_LOG; sleep 300'` | 0 | 0.23s | PASS |
| 55 | ps -a shows created | `pika ps -a` | 0 | 0.01s | PASS |
| 56 | inspect created | `pika inspect rp82589-life` | 0 | 0.02s | PASS |
| 57 | inspect -f status | `pika inspect -f '{{.State.Status}}' rp82589-life` | 0 | 0.02s | PASS |
| 58 | inspect -f json | `pika inspect -f '{{json .}}' rp82589-life` | 0 | 0.02s | PASS |
| 59 | start | `pika start rp82589-life` | 0 | 0.03s | PASS |
| 61 | ps running | `pika ps` | 0 | 0.01s | PASS |
| 62 | logs | `pika logs rp82589-life` | 0 | 0.01s | PASS |
| 63 | logs -f | `pika logs -f rp82589-life` | 124 | 3.01s | PASS |
| 64 | exec | `pika exec rp82589-life -- sh -c 'echo EXEC_OK'` | 0 | 0.03s | PASS |
| 65 | exec -it | `pika exec -it rp82589-life -- sh` | 0 | 0.85s | PASS |
| 69 | restart | `pika restart rp82589-life` | 0 | 10.16s | PASS |
| 71 | kill -s TERM then recreate | `pika kill -s KILL rp82589-life` | 0 | 0.07s | PASS |
| 72 | ps -a shows exited | `pika ps -a` | 0 | 0.01s | PASS |
| 73 | stop already-stopped container | `pika stop -t 2 rp82589-life` | 0 | 0.01s | PASS |
| 74 | rm | `pika rm rp82589-life` | 0 | 0.13s | PASS |
| 75 | ps -a no longer lists | `pika ps -a` | 0 | 0.01s | PASS |
| 76 | rm -f missing (not found) | `pika rm -f rp82589-nope` | 1 | 0.01s | PASS |
| 80 | run -d for stop | `pika run -d --name rp82589-stop --net none --stop-timeout 3 alpine:3.20 -- sleep 300` | 0 | 0.27s | PASS |
| 81 | stop -t | `pika stop -t 2 rp82589-stop` | 0 | 2.16s | PASS |
| 83 | run -d for kill | `pika run -d --name rp82589-kill --net none alpine:3.20 -- sleep 300` | 0 | 0.26s | PASS |
| 84 | kill -s KILL | `pika kill -s KILL rp82589-kill` | 0 | 0.07s | PASS |

### Container aliases

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 86 | container create | `pika container create --name rp82589-calias --net none alpine:3.20 -- sh -c 'echo CALIAS; sleep 300'` | 0 | 0.43s | PASS |
| 87 | container start | `pika container start rp82589-calias` | 0 | 0.03s | PASS |
| 89 | container logs | `pika container logs rp82589-calias` | 0 | 0.01s | PASS |
| 90 | container inspect | `pika container inspect rp82589-calias` | 0 | 0.02s | PASS |
| 91 | container inspect -f | `pika container inspect -f '{{.State.Status}}' rp82589-calias` | 0 | 0.02s | PASS |
| 92 | container exec | `pika container exec rp82589-calias -- echo CEXEC` | 0 | 0.03s | PASS |
| 93 | container restart | `pika container restart rp82589-calias` | 0 | 10.17s | PASS |
| 95 | container run -dit for attach | `pika container run -d -i -t --name rp82589-cattach --net none alpine:3.20 -- sh` | 0 | 0.35s | PASS |
| 96 | container attach -i | `pika container attach -i rp82589-cattach` | 0 | 0.83s | PASS |
| 98 | container stop | `pika container stop -t 2 rp82589-calias` | 0 | 2.15s | PASS |
| 99 | container rm | `pika container rm -f rp82589-calias` | 0 | 0.24s | PASS |
| 100 | container rm -f missing (not found) | `pika container rm -f rp82589-nope` | 1 | 0.01s | PASS |
| 101 | container run -d for kill | `pika container run -d --name rp82589-ckill --net none alpine:3.20 -- sleep 300` | 0 | 0.47s | PASS |
| 102 | container kill | `pika container kill -s KILL rp82589-ckill` | 0 | 0.07s | PASS |
| 104 | container run --rm | `pika container run --rm --net none alpine:3.20 -- echo CRUN_OK` | 0 | 3.97s | PASS |

### Volumes

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 42 | volume create | `pika volume create rp82589-vol` | 0 | 0.01s | PASS |
| 43 | volume create again (idempotent) | `pika volume create rp82589-vol` | 0 | 0.01s | PASS |
| 44 | volume ls | `pika volume ls` | 0 | 0.01s | PASS |
| 45 | volume inspect | `pika volume inspect rp82589-vol` | 0 | 0.01s | PASS |
| 46 | run -v named volume | `pika run --rm --net none -v rp82589-vol:/data alpine:3.20 -- sh -c 'echo VOL_OK > /data/m; cat /data/m'` | 0 | 0.52s | PASS |
| 47 | run --volume named ro | `pika run --rm --net none --volume rp82589-vol:/data:ro alpine:3.20 -- cat /data/m` | 0 | 0.4s | PASS |
| 48 | create with volume | `pika create --name rp82589-volc --net none -v rp82589-vol:/data alpine:3.20 -- sleep 300` | 0 | 0.29s | PASS |
| 49 | volume rm in-use | `pika volume rm rp82589-vol` | 1 | 0.01s | PASS |
| 51 | volume rm | `pika volume rm rp82589-vol` | 0 | 0.01s | PASS |
| 52 | volume rm -f missing | `pika volume rm -f rp82589-nope` | 0 | 0.01s | PASS |
| 53 | volume ls after rm | `pika volume ls` | 0 | 0.01s | PASS |

### Networks

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 124 | network create --dns | `pika network create --dns 1.1.1.1 rp82589-net` | 0 | 0.01s | PASS |
| 125 | network create duplicate | `pika network create rp82589-net` | 1 | 0.01s | PASS |
| 126 | network ls | `pika network ls` | 0 | 0.01s | PASS |
| 127 | network inspect | `pika network inspect rp82589-net` | 0 | 0.01s | PASS |
| 128 | run --network | `pika run --rm --network rp82589-net alpine:3.20 -- cat /etc/resolv.conf` | 0 | 0.41s | PASS |
| 129 | create with --network | `pika create --name rp82589-netc --network rp82589-net alpine:3.20 -- sleep 300` | 0 | 0.26s | PASS |
| 130 | network rm in-use | `pika network rm rp82589-net` | 1 | 0.01s | PASS |
| 132 | network rm | `pika network rm rp82589-net` | 0 | 0.01s | PASS |
| 133 | network rm -f missing | `pika network rm -f rp82589-nope` | 0 | 0.01s | PASS |
| 134 | run -p publish | `pika run -d --name rp82589-pub --net bridge -p 127.0.0.1:36037:8000 alpine:3.20 -- sh -c 'while :; do printf "HTTP/1....` | 0 | 0.29s | PASS |
| 135 | fetch published port | `curl http://127.0.0.1:36037/` | 0 | 0s | PASS |

### Restart & health

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 105 | run --restart always | `pika run -d --name rp82589-restart --net none --restart always alpine:3.20 -- sleep 300` | 0 | 0.72s | PASS |
| 106 | inspect restart policy | `pika inspect -f '{{.Config.RestartPolicy}}' rp82589-restart` | 0 | 0.04s | PASS |
| 107 | restart running container | `pika restart rp82589-restart` | 0 | 10.24s | PASS |
| 110 | run --health-cmd | `pika run -d --name rp82589-health --net none --health-cmd 'touch /tmp/healthy' --health-interval 1 --health-timeout 1...` | 0 | 0.21s | PASS |
| 111 | health poll | `pika inspect -f '{{.State.Health}}' rp82589-health` | 0 | 0.02s | PASS |
| 112 | health poll | `pika inspect -f '{{.State.Health}}' rp82589-health` | 0 | 0.02s | PASS |

### Observability

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 66 | stats --no-stream | `pika stats --no-stream rp82589-life` | 0 | 0.21s | PASS |
| 67 | stats streaming | `pika stats rp82589-life` | 124 | 3.0s | PASS |
| 68 | container stats --no-stream | `pika container stats --no-stream rp82589-life` | 0 | 0.22s | PASS |
| 113 | events --since | `pika events --since 10m` | 0 | 0.02s | PASS |
| 114 | events --until | `pika events --since 1h --until 1s` | 0 | 0.01s | PASS |
| 115 | events --follow | `pika events --follow --since 10m` | 124 | 3.01s | PASS |

### Rootfs mode

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 117 | run --rootfs | `pika run --rm --net none --rootfs /tmp/pika-report/rootfs -- /bin/sh -c 'echo ROOTFS_OK'` | 0 | 0.09s | PASS |
| 118 | create --rootfs | `pika create --name rp82589-rootfs --net none --rootfs /tmp/pika-report/rootfs -- /bin/sh -c 'echo ROOTFS_CREATE; slee...` | 0 | 0.04s | PASS |
| 119 | start --rootfs container | `pika start rp82589-rootfs` | 0 | 0.03s | PASS |
| 121 | logs --rootfs container | `pika logs rp82589-rootfs` | 0 | 0.01s | PASS |

### UID/GID maps

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 123 | run --uidmap/--gidmap | `pika run --rm --net bridge --user 1:1 --uidmap 0:1000:1 --uidmap 1:524288:1000 --gidmap 0:1000:1 --gidmap 1:524288:10...` | 0 | 0.39s | PASS |

### Attach

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 77 | run -dit for attach | `pika run -d -i -t --name rp82589-attach --net none alpine:3.20 -- sh` | 0 | 0.31s | PASS |
| 78 | attach -i | `pika attach -i rp82589-attach` | 0 | 0.83s | PASS |

### systemd generation

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 137 | create for generate | `pika create --name rp82589-gen --net none alpine:3.20 -- sleep 300` | 0 | 0.2s | PASS |
| 138 | generate systemd | `pika generate systemd rp82589-gen` | 0 | 0.01s | PASS |
| 139 | generate systemd --name | `pika generate systemd --name rp82589-gen` | 0 | 0.01s | PASS |
| 140 | generate systemd --files | `cd /tmp/pika-report/units && pika generate systemd --files rp82589-gen` | 0 | 0s | PASS |

### Images

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 142 | pull | `pika pull alpine:3.20` | 0 | 0.01s | PASS |
| 143 | pull -f | `pika pull -f alpine:3.20` | 0 | 3.3s | PASS |
| 144 | image pull | `pika image pull busybox:latest` | 0 | 0.01s | PASS |
| 145 | import | `pika import /tmp/pika-report/rootfs.tar rp82589-imp1` | 0 | 0.28s | PASS |
| 146 | image import | `pika image import /tmp/pika-report/rootfs.tar rp82589-imp2` | 0 | 0.12s | PASS |
| 147 | image inspect imported | `pika image inspect localhost/import/rp82589-imp1` | 0 | 0.01s | PASS |
| 148 | image rm | `pika image rm localhost/import/rp82589-imp1` | 0 | 0.17s | PASS |
| 149 | rmi | `pika rmi localhost/import/rp82589-imp2` | 0 | 0.15s | PASS |
| 150 | image prune | `pika image prune` | 0 | 0.01s | PASS |

### Images (isolated storage)

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 151 | alt import 1 | `pika import /tmp/pika-report/rootfs.tar alt1` | 0 | 0.77s | PASS |
| 152 | alt import 2 | `pika import /tmp/pika-report/rootfs.tar alt2` | 0 | 0.11s | PASS |
| 153 | image prune -a (isolated) | `pika image prune -a` | 0 | 0.02s | PASS |
| 154 | image prune -a (isolated) done | `pika images` | 0 | 0.01s | PASS |

### Polling

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 60 | wait status rp82589-life | `pika inspect -f '{{.State.Status}}' rp82589-life` | 0 | 0.02s | PASS |
| 70 | wait status rp82589-life | `pika inspect -f '{{.State.Status}}' rp82589-life` | 0 | 0.02s | PASS |
| 88 | wait status rp82589-calias | `pika inspect -f '{{.State.Status}}' rp82589-calias` | 0 | 0.02s | PASS |
| 94 | wait status rp82589-calias | `pika inspect -f '{{.State.Status}}' rp82589-calias` | 0 | 0.03s | PASS |
| 108 | wait status rp82589-restart | `pika inspect -f '{{.State.Status}}' rp82589-restart` | 0 | 0.02s | PASS |
| 120 | wait status rp82589-rootfs | `pika inspect -f '{{.State.Status}}' rp82589-rootfs` | 0 | 0.02s | PASS |

### Cleanup

| # | Check | Command | Exit | Time | Result |
| ---: | --- | --- | ---: | ---: | --- |
| 50 | cleanup rm -f rp82589-volc | `pika rm -f rp82589-volc` | 0 | 0.21s | PASS |
| 79 | cleanup rm -f rp82589-attach | `pika rm -f rp82589-attach` | 0 | 0.13s | PASS |
| 82 | cleanup rm -f rp82589-stop | `pika rm -f rp82589-stop` | 0 | 0.17s | PASS |
| 85 | cleanup rm -f rp82589-kill | `pika rm -f rp82589-kill` | 0 | 0.21s | PASS |
| 97 | cleanup rm -f rp82589-cattach | `pika rm -f rp82589-cattach` | 0 | 0.14s | PASS |
| 103 | cleanup rm -f rp82589-ckill | `pika rm -f rp82589-ckill` | 0 | 0.19s | PASS |
| 109 | cleanup rm -f rp82589-restart | `pika rm -f rp82589-restart` | 0 | 0.08s | PASS |
| 116 | cleanup rm -f rp82589-health | `pika rm -f rp82589-health` | 0 | 0.1s | PASS |
| 122 | cleanup rm -f rp82589-rootfs | `pika rm -f rp82589-rootfs` | 0 | 0.03s | PASS |
| 131 | cleanup rm -f rp82589-netc | `pika rm -f rp82589-netc` | 0 | 0.14s | PASS |
| 136 | cleanup rm -f rp82589-pub | `pika rm -f rp82589-pub` | 0 | 0.15s | PASS |
| 141 | cleanup rm -f rp82589-gen | `pika rm -f rp82589-gen` | 0 | 0.06s | PASS |

## Methodology and notes

- Each check asserts an exit code and, where applicable, expected output. The
  harness records the full stdout/stderr of every invocation.
- `logs -f`, `stats` (streaming), and `events --follow` are long-running by
  design. They were run under a 3-second timeout and marked PASS when they
  streamed output; exit 124 is the expected timeout.
- `run --rootfs` and `create --rootfs` were tested with a copy of the
  `alpine:3.20` root filesystem.
- `--uidmap`/`--gidmap` used the host subordinate ranges from
  `/etc/subuid` and `/etc/subgid`.
- `image prune -a` is destructive to unused images, so it was exercised
  against an isolated `PIKA_STORAGE_ROOT`/`PIKA_ROOT` using two imported
  throwaway images. `image prune` (without `-a`) ran against the normal
  store.
- Expected-failure cases were verified as such: writing to a `--read-only`
  rootfs, publishing ports without `--net bridge`, removing a volume or
  network still in use, creating a duplicate network, and removing a
  non-existent container with `rm -f` (which returns 1).
- After the run the environment was clean: no test containers, volumes,
  networks, or pika/conmon/crun/pasta processes remained, and the original
  image list was unchanged.

## Raw artifacts

Raw per-command logs and the machine-readable result set were written to:

- `/tmp/pika-report/logs/*.log` - one log per command (command, exit code, stdout/stderr)
- `/tmp/pika-report/results.json` - structured results

