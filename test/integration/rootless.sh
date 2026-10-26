#!/bin/sh
# Rootless integration tests for pika. Run as a normal user: make rootless-integration
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$ROOT"

if [ "$(id -u)" -eq 0 ]; then
	echo "rootless integration tests must run as a non-root user" >&2
	exit 1
fi
for tool in pasta unshare nsenter ip newuidmap newgidmap python3; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "rootless integration tests need $tool" >&2
		exit 1
	fi
done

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
name() { printf 'pika-rt-%s-%s' "$$" "$1"; }
json() { ./bin/pika inspect "$1" | python3 -c "$2"; }
fetch() {
	python3 - "$1" <<'PY'
import sys, urllib.request
print(urllib.request.urlopen(f"http://127.0.0.1:{sys.argv[1]}/", timeout=2).read().decode())
PY
}

./bin/pika version >/dev/null || fail "version"
ok "version"

if ! ./bin/pika images | grep -q '^alpine:3.20'; then
	./bin/pika pull alpine:3.20 || fail "pull alpine:3.20"
fi
ok "image available"

CGO_ENABLED=0 go build -o "$TMP/memhog" ./testdata/memhog || fail "build memhog"
ok "test helpers built"

out=$(./bin/pika run --rm --net bridge alpine:3.20 -- cat /etc/resolv.conf)
echo "$out" | grep -q '^nameserver 169.254.1.1$' || fail "default bridge DNS: $out"
out=$(./bin/pika run --rm --net bridge --dns 1.1.1.1 alpine:3.20 -- cat /etc/resolv.conf)
echo "$out" | grep -q '^nameserver 1.1.1.1$' || fail "custom bridge DNS: $out"
ok "bridge DNS"

n=$(name user); NAMES="$NAMES $n"
./bin/pika create --name "$n" --net bridge --user 1000:1000 alpine:3.20 -- sh -c 'id -u; id -g; touch /tmp/user-ok && echo user-ok' >/dev/null || fail "create user"
./bin/pika start "$n" >/dev/null || fail "start user"
out=$(./bin/pika logs "$n" | sed 's/^.*stdout F //')
echo "$out" | grep -q '^1000$' || fail "bridge user uid: $out"
echo "$out" | grep -q 'user-ok' || fail "bridge user write: $out"
./bin/pika rm -f "$n" >/dev/null || fail "user rm"
NAMES=""
ok "bridge non-root user"

out=$(./bin/pika run --rm --user 1000:1000 alpine:3.20 -- sh -c 'id -u; touch /tmp/user-ok && echo user-ok')
echo "$out" | grep -q '^1000$' || fail "plain rootless user uid: $out"
echo "$out" | grep -q 'user-ok' || fail "plain rootless user write: $out"
ok "non-root user without bridge"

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
out=$(./bin/pika run --rm --network "$nn" alpine:3.20 -- cat /etc/resolv.conf)
echo "$out" | grep -q '^nameserver 1.1.1.1$' || fail "network DNS: $out"
n=$(name netuser); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --network "$nn" alpine:3.20 -- sleep 300 >/dev/null || fail "network run"
if ./bin/pika network rm "$nn" >/dev/null 2>&1; then
	fail "removed network in use by container"
fi
./bin/pika rm -f "$n" >/dev/null || fail "network rm container"
NAMES=""
./bin/pika network rm "$nn" >/dev/null || fail "network rm"
NETWORKS=""
ok "user-defined networks"

n=$(name stats); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --net none alpine:3.20 -- sleep 300 >/dev/null || fail "stats run"
sleep 1
./bin/pika stats --no-stream "$n" | grep -q "$n" || fail "rootless stats"
./bin/pika inspect --format '{{.State.Status}}' "$n" | grep -q running || fail "rootless formatted inspect"
out=$(./bin/pika inspect --format '{{index .Cgroup "memory.current"}}' "$n" 2>/dev/null || true)
[ -n "$out" ] || fail "rootless cgroup inspect"
./bin/pika stop -t 2 "$n" >/dev/null || fail "stats stop"
./bin/pika rm "$n" >/dev/null || fail "stats rm"
NAMES=""
./bin/pika events --since 10m | grep -q '"action":"stop"' || fail "rootless stop event"
ok "stats, events, and formatted inspect"

n=$(name restart); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --net none --restart on-failure:1 --health-cmd 'test -f /tmp/healthy' --health-interval 1 --health-timeout 1 --health-retries 2 alpine:3.20 -- sh -c 'if [ ! -f /root/marker ]; then touch /root/marker; exit 1; fi; sleep 1; touch /tmp/healthy; sleep 300' >/dev/null || fail "rootless restart run"
state=""
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24; do
	state=$(./bin/pika inspect --format '{{.State.Status}} {{.Config.RestartCount}} {{.State.Health}}' "$n" 2>/dev/null || true)
	[ "$state" = "running 1 healthy" ] && break
	sleep 0.5
done
[ "$state" = "running 1 healthy" ] || fail "rootless restart/health: $state"
./bin/pika stop -t 2 "$n" >/dev/null || fail "rootless restart stop"
./bin/pika rm "$n" >/dev/null || fail "rootless restart rm"
NAMES=""
ok "restart policy and health checks"

./bin/pika image inspect alpine:3.20 | python3 -c 'import sys,json; d=json.load(sys.stdin); assert d["size"] > 0 and d["architecture"] and d["os"]' || fail "rootless image metadata"
ok "image metadata"

out=$(./bin/pika run --rm --net none alpine:3.20 -- sh -c 'busybox unshare -U true 2>&1; echo rc=$?')
echo "$out" | grep -q 'Operation not permitted' || fail "seccomp did not deny unshare: $out"
echo "$out" | grep -q 'rc=1' || fail "unshare unexpectedly succeeded: $out"
out=$(./bin/pika run --rm --net none --security-opt seccomp=unconfined alpine:3.20 -- sh -c 'busybox unshare -U true && echo unshare-ok')
echo "$out" | grep -q 'unshare-ok' || fail "seccomp=unconfined did not allow unshare: $out"
ok "seccomp defaults"

U=$(id -u)
G=$(id -g)
SU=$(awk -F: -v u="$(id -un)" '$1 == u {print $2; exit}' /etc/subuid)
SG=$(awk -F: -v u="$(id -un)" '$1 == u {print $2; exit}' /etc/subgid)
[ -n "$SU" ] && [ -n "$SG" ] || fail "no subordinate UID/GID range for $(id -un)"
out=$(./bin/pika run --rm --net bridge --user 1:1 --uidmap "0:$U:1" --uidmap "1:$SU:1000" --gidmap "0:$G:1" --gidmap "1:$SG:1000" alpine:3.20 -- sh -c 'id -u; id -g; touch /tmp/map-ok && echo map-ok')
echo "$out" | grep -q '^1$' || fail "mapped uid/gid: $out"
echo "$out" | grep -q 'map-ok' || fail "mapped user write: $out"
ok "custom UID/GID mappings"

set +e
./bin/pika run --rm --net none --memory 32m --mount "$TMP/memhog:/memhog:ro" alpine:3.20 -- /memhog 128 >/dev/null 2>&1
memcode=$?
set -e
[ "$memcode" -eq 137 ] || fail "rootless memory limit: exit $memcode, want 137"
out=$(./bin/pika run --rm --net none --cgroup-manager systemd alpine:3.20 -- id -u)
[ "$out" = 0 ] || fail "systemd cgroup manager: $out"
ok "rootless cgroups"

PORT=$(python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
)
n=$(name publish); NAMES="$NAMES $n"
./bin/pika run -d --name "$n" --net bridge -p "127.0.0.1:$PORT:8000" alpine:3.20 -- sh -c 'while :; do printf "HTTP/1.0 200 OK\r\nContent-Length: 7\r\n\r\npub-ok\n" | nc -l -p 8000; done' >/dev/null || fail "publish run"
ready=""
for _ in 1 2 3 4 5 6 7 8 9 10; do
	if ready=$(fetch "$PORT" 2>/dev/null); then
		break
	fi
	sleep 0.5
done
[ "$ready" = pub-ok ] || fail "published port: $ready"
id=$(json "$n" 'import sys,json; print(json.load(sys.stdin)["State"]["id"])')
./bin/pika stop -t 2 "$n" >/dev/null || fail "publish stop"
./bin/pika rm -f "$n" >/dev/null || fail "publish rm"
NAMES=""
[ ! -e "${XDG_RUNTIME_DIR}/pika/netns/$id" ] || fail "netns handle left behind"
if pgrep -f "$id/pasta.pid" >/dev/null 2>&1; then
	fail "pasta process left behind"
fi
ok "bridge port publishing and cleanup"

echo "all $PASS rootless integration tests passed"
