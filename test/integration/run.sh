#!/bin/sh
# Rootful integration tests for pika. Run with: sudo make integration
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$ROOT"

if [ "$(id -u)" -ne 0 ]; then
	echo "integration tests need root: sudo make integration" >&2
	exit 1
fi
if [ ! -f /sys/fs/cgroup/cgroup.controllers ]; then
	echo "integration tests need cgroup v2" >&2
	exit 1
fi

TMP=$(mktemp -d)
NAMES=""
VOLUMES=""
NETWORKS=""
PASS=0

cleanup() {
	for n in $NAMES; do
		./bin/pika rm -f "$n" >/dev/null 2>&1 || true
	done
	for v in $VOLUMES; do
		./bin/pika volume rm -f "$v" >/dev/null 2>&1 || true
	done
	for n in $NETWORKS; do
		./bin/pika network rm -f "$n" >/dev/null 2>&1 || true
	done
	rm -rf "$TMP"
}
trap cleanup EXIT INT TERM

ok() { PASS=$((PASS + 1)); printf 'ok %d - %s\n' "$PASS" "$1"; }
fail() { printf 'FAIL - %s\n' "$1" >&2; exit 1; }
name() { printf 'pika-it-%s-%s' "$$" "$1"; }
json() { ./bin/pika inspect "$1" | python3 -c "$2"; }

./bin/pika version >/dev/null || fail "version"
ok "version"

if ! ./bin/pika images | grep -q '^alpine:3.20'; then
	./bin/pika pull alpine:3.20 || fail "pull alpine:3.20"
fi
ok "image available"

CGO_ENABLED=0 go build -o "$TMP/memhog" ./testdata/memhog || fail "build memhog"
CGO_ENABLED=0 go build -o "$TMP/forkhog" ./testdata/forkhog || fail "build forkhog"
ok "test helpers built"

out=$(./bin/pika run --rm --net none alpine:3.20 -- sh -c 'hostname; test -f /etc/alpine-release && echo rootfs-ok')
echo "$out" | grep -q '^pika-' || fail "hostname isolation"
echo "$out" | grep -q 'rootfs-ok' || fail "rootfs content"
ok "basic run"

imgroot=$(./bin/pika images | awk '$1 == "alpine:3.20" {print $3; exit}')
out=$(./bin/pika run --rm --net none alpine:3.20 -- sh -c 'echo shared-write > /root/storage-marker; cat /root/storage-marker')
echo "$out" | grep -q 'shared-write' || fail "writable overlay rootfs"
[ ! -e "$imgroot/root/storage-marker" ] || fail "container write modified image snapshot"
ok "overlay storage isolates writes"

n=$(name storage); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --net none alpine:3.20 -- sh -c 'echo persisted > /root/persist; sleep 300' >/dev/null || fail "storage run"
./bin/pika stop -t 2 "$n" >/dev/null || fail "storage stop"
./bin/pika start "$n" >/dev/null || fail "storage start"
out=$(./bin/pika exec "$n" -- cat /root/persist)
[ "$out" = persisted ] || fail "overlay upper did not persist across restart"
./bin/pika rm -f "$n" >/dev/null || fail "storage rm"
ok "container upper persists across restart"

vn=$(name volume); VOLUMES="$VOLUMES $vn"
./bin/pika volume create "$vn" >/dev/null || fail "volume create"
out=$(./bin/pika run --rm --net none -v "$vn:/data" alpine:3.20 -- sh -c 'echo volume-ok > /data/marker; cat /data/marker')
echo "$out" | grep -q '^volume-ok$' || fail "volume write: $out"
out=$(./bin/pika run --rm --net none --volume "$vn:/data:ro" alpine:3.20 -- cat /data/marker)
echo "$out" | grep -q '^volume-ok$' || fail "named volume did not persist: $out"
./bin/pika volume ls | grep -q "^$vn$" || fail "volume missing from ls"
./bin/pika volume inspect "$vn" | python3 -c 'import sys,json; d=json.load(sys.stdin); assert d["Name"] and d["Mountpoint"]' || fail "volume inspect"
n=$(name volume); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --net none -v "$vn:/data" alpine:3.20 -- sleep 300 >/dev/null || fail "volume run"
if ./bin/pika volume rm "$vn" >/dev/null 2>&1; then
	fail "removed volume in use by container"
fi
./bin/pika rm -f "$n" >/dev/null || fail "volume rm container"
NAMES=""
./bin/pika volume rm "$vn" >/dev/null || fail "volume rm"
VOLUMES=""
if ./bin/pika volume ls | grep -q "^$vn$"; then
	fail "volume still listed after removal"
fi
ok "named volumes"

nn=$(name network); NETWORKS="$NETWORKS $nn"
./bin/pika network create --dns 1.1.1.1 "$nn" >/dev/null || fail "network create"
./bin/pika network ls | grep -q "^$nn " || fail "network missing from ls"
./bin/pika network inspect "$nn" | python3 -c 'import sys,json; d=json.load(sys.stdin); assert d["Name"] and d["DNS"] == ["1.1.1.1"]' || fail "network inspect"
./bin/pika network rm "$nn" >/dev/null || fail "network rm"
NETWORKS=""
ok "user-defined network definitions"

n=$(name stats); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --net none alpine:3.20 -- sleep 300 >/dev/null || fail "stats run"
sleep 1
./bin/pika stats --no-stream "$n" | grep -q "$n" || fail "stats output"
out=$(./bin/pika inspect --format '{{.State.Status}} {{.Config.Name}}' "$n")
[ "$out" = "running $n" ] || fail "formatted inspect: $out"
out=$(./bin/pika inspect --format '{{index .Cgroup "memory.current"}}' "$n" 2>/dev/null || true)
[ -n "$out" ] || fail "cgroup inspect"
./bin/pika events --since 10m | grep -q '"action":"start"' || fail "start event missing"
./bin/pika stop -t 2 "$n" >/dev/null || fail "stats stop"
./bin/pika rm "$n" >/dev/null || fail "stats rm"
NAMES=""
./bin/pika events --since 10m | grep -q '"action":"destroy"' || fail "destroy event missing"
ok "stats, events, and formatted inspect"

n=$(name restart); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --net none --restart on-failure:2 alpine:3.20 -- sh -c 'if [ ! -f /root/marker ]; then touch /root/marker; exit 1; fi; sleep 300' >/dev/null || fail "restart run"
state=""
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
	state=$(./bin/pika inspect --format '{{.State.Status}} {{.Config.RestartCount}}' "$n" 2>/dev/null || true)
	[ "$state" = "running 1" ] && break
	sleep 0.5
done
[ "$state" = "running 1" ] || fail "restart policy did not restart: $state"
./bin/pika stop -t 2 "$n" >/dev/null || fail "restart stop"
./bin/pika rm "$n" >/dev/null || fail "restart rm"
NAMES=""
ok "restart policy"

n=$(name health); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --net none --health-cmd 'test -f /tmp/healthy' --health-interval 1 --health-timeout 1 --health-retries 2 alpine:3.20 -- sh -c 'sleep 2; touch /tmp/healthy; sleep 300' >/dev/null || fail "health run"
health=""
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
	health=$(./bin/pika inspect --format '{{.State.Health}}' "$n" 2>/dev/null || true)
	[ "$health" = healthy ] && break
	sleep 0.5
done
[ "$health" = healthy ] || fail "health check did not become healthy: $health"
./bin/pika stop -t 2 "$n" >/dev/null || fail "health stop"
./bin/pika rm "$n" >/dev/null || fail "health rm"
NAMES=""
ok "health checks"

n=$(name unit); NAMES="$NAMES $n"
./bin/pika create --name "$n" --net none alpine:3.20 -- true >/dev/null || fail "unit create"
unit=$(./bin/pika generate systemd --name "$n")
echo "$unit" | grep -qF "start \"$n\"" || fail "systemd ExecStart"
echo "$unit" | grep -q 'PIDFile=' || fail "systemd PIDFile"
echo "$unit" | grep -q 'WantedBy=multi-user.target' || fail "systemd target"
./bin/pika rm "$n" >/dev/null || fail "unit rm"
NAMES=""
ok "systemd unit generation"

./bin/pika image inspect alpine:3.20 | python3 -c 'import sys,json; d=json.load(sys.stdin); assert d["size"] > 0 and d["architecture"] and d["os"]' || fail "image metadata"
./bin/pika image prune >/dev/null || fail "image prune"
./bin/pika images | grep -q '^alpine:3.20' || fail "image prune removed referenced image"
ok "image metadata and prune"

out=$(./bin/pika run --rm --read-only --net none alpine:3.20 -- sh -c 'touch /x 2>&1; touch /tmp/y && echo tmp-ok')
echo "$out" | grep -q 'Read-only file system' || fail "read-only rootfs"
echo "$out" | grep -q 'tmp-ok' || fail "read-only tmpfs"
ok "read-only rootfs"

out=$(./bin/pika run --rm --net none --user 1000:1000 alpine:3.20 -- sh -c 'id -u; grep -E "CapEff|NoNewPrivs" /proc/self/status')
echo "$out" | grep -q '^1000$' || fail "user namespace uid"
echo "$out" | grep -q 'CapEff:[[:space:]]*0000000000000000' || fail "non-root caps"
echo "$out" | grep -q 'NoNewPrivs:[[:space:]]*1' || fail "no_new_privs"
ok "user and capabilities"

out=$(./bin/pika run --rm --net none alpine:3.20 -- sh -c 'busybox unshare -U true 2>&1; echo rc=$?')
echo "$out" | grep -q 'Operation not permitted' || fail "seccomp did not deny unshare: $out"
echo "$out" | grep -q 'rc=1' || fail "unshare unexpectedly succeeded: $out"
out=$(./bin/pika run --rm --net none --security-opt seccomp=unconfined alpine:3.20 -- sh -c 'busybox unshare -U true && echo unshare-ok')
echo "$out" | grep -q 'unshare-ok' || fail "seccomp=unconfined did not allow unshare: $out"
out=$(./bin/pika run --rm --net none alpine:3.20 -- sh -c 'ulimit -n; ulimit -c')
[ "$out" = "1024
0" ] || fail "unexpected rlimits: $out"
ok "seccomp and rlimits"

out=$(./bin/pika run --rm --net none --uidmap 0:100000:65536 --gidmap 0:100000:65536 alpine:3.20 -- sh -c 'id -u; grep -E "^ *0 +100000 +65536$" /proc/self/uid_map >/dev/null && echo map-ok')
echo "$out" | grep -q '^0$' || fail "mapped uid: $out"
echo "$out" | grep -q 'map-ok' || fail "uid_map not applied: $out"
ok "custom UID/GID mappings"

set +e
./bin/pika run --rm --net none --memory 32m --mount "$TMP/memhog:/memhog:ro" alpine:3.20 -- /memhog 128 >/dev/null 2>&1
code=$?
set -e
[ "$code" -eq 137 ] || fail "memory limit: exit $code, want 137"
ok "memory limit"

if grep -qw memory /sys/fs/cgroup/cgroup.controllers; then
	n=$(name cpu); NAMES="$NAMES $n"
	./bin/pika run -d --name "$n" --net none --cpus 0.2 alpine:3.20 -- sh -c 'while :; do :; done' >/dev/null || fail "cpu run"
	sleep 2
	usage=$(json "$n" 'import sys,json; print(json.load(sys.stdin)["Cgroup"]["cpu.stat"].split()[1])')
	throttled=$(json "$n" 'import sys,json; d=json.load(sys.stdin)["Cgroup"]["cpu.stat"]; print(dict(l.split() for l in d.strip().splitlines())["nr_throttled"])')
	[ "$usage" -gt 0 ] || fail "cpu usage not accounted"
	[ "$throttled" -gt 0 ] || fail "cpu not throttled"
	./bin/pika rm -f "$n" >/dev/null || fail "cpu rm"
	ok "cpu limit"
else
	echo "skip - cpu controller unavailable"
fi

if grep -qw pids /sys/fs/cgroup/cgroup.controllers; then
	n=$(name pids); NAMES="$NAMES $n"
	./bin/pika run -d --name "$n" --net none --pids-limit 128 --mount "$TMP/forkhog:/forkhog:ro" alpine:3.20 -- /forkhog >/dev/null || fail "pids run"
	sleep 2
	status=$(json "$n" 'import sys,json; print(json.load(sys.stdin)["State"]["status"])')
	[ "$status" = running ] || fail "pids workload exited"
	current=$(json "$n" 'import sys,json; print(json.load(sys.stdin)["Cgroup"]["pids.current"])')
	hit=$(json "$n" 'import sys,json; d=json.load(sys.stdin)["Cgroup"]["pids.events"]; print(dict(l.split() for l in d.strip().splitlines())["max"])')
	[ "$current" -le 160 ] || fail "pids.current $current exceeds limit+headroom"
	[ "$hit" -gt 0 ] || fail "pids limit was never hit"
	./bin/pika rm -f "$n" >/dev/null || fail "pids rm"
	ok "pids limit"
else
	echo "skip - pids controller unavailable"
fi

n=$(name signal); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --net none alpine:3.20 -- sh -c 'trap "echo got-term; exit 0" TERM; while :; do sleep 1; done' >/dev/null || fail "signal run"
sleep 1
./bin/pika stop -t 5 "$n" >/dev/null || fail "signal stop"
./bin/pika logs "$n" | grep -q 'got-term' || fail "SIGTERM was not forwarded"
status=$(json "$n" 'import sys,json; print(json.load(sys.stdin)["State"]["status"])')
[ "$status" = stopped ] || fail "signal state $status"
./bin/pika rm -f "$n" >/dev/null || fail "signal rm"
ok "signal forwarding and lifecycle"

echo "skip - workload is PID 1 and no init process is injected yet"

n=$(name exec); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --net none alpine:3.20 -- sleep 300 >/dev/null || fail "exec run"
sleep 1
out=$(./bin/pika exec "$n" -- sh -c 'id -u; echo exec-ok')
echo "$out" | grep -q '^0$' || fail "exec uid"
echo "$out" | grep -q 'exec-ok' || fail "exec command"
./bin/pika rm -f "$n" >/dev/null || fail "exec rm"
ok "exec"

echo "skip - rootful bridge networking is out of scope (rootless pasta bridge: make rootless-integration)"

echo "all $PASS integration tests passed"
