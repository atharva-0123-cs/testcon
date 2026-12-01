package network

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Port is a parsed publish specification.
type Port struct {
	HostIP        string
	HostPort      int
	ContainerPort int
	Protocol      string
}

// ParsePort parses [hostIP:]hostPort:containerPort[/tcp|/udp]. A single port
// means the same host and container port.
func ParsePort(spec string) (Port, error) {
	p := Port{Protocol: "tcp"}
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return p, errors.New("empty port specification")
	}
	if i := strings.LastIndexByte(spec, '/'); i >= 0 {
		p.Protocol = strings.ToLower(spec[i+1:])
		spec = spec[:i]
		if p.Protocol != "tcp" && p.Protocol != "udp" {
			return p, fmt.Errorf("unsupported port protocol %q", p.Protocol)
		}
	}
	parts := strings.Split(spec, ":")
	var hostPort, containerPort string
	switch len(parts) {
	case 1:
		hostPort, containerPort = parts[0], parts[0]
	case 2:
		hostPort, containerPort = parts[0], parts[1]
	case 3:
		p.HostIP = parts[0]
		if p.HostIP != "" && (net.ParseIP(p.HostIP) == nil || strings.Contains(p.HostIP, ":")) {
			return p, fmt.Errorf("invalid or unsupported host IP %q", p.HostIP)
		}
		hostPort, containerPort = parts[1], parts[2]
	default:
		return p, fmt.Errorf("invalid port specification %q", spec)
	}
	var err error
	p.HostPort, err = parsePortNumber(hostPort)
	if err != nil {
		return p, err
	}
	p.ContainerPort, err = parsePortNumber(containerPort)
	if err != nil {
		return p, err
	}
	return p, nil
}

func parsePortNumber(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("invalid port %q", s)
	}
	return n, nil
}

// ValidatePorts checks every publish specification.
func ValidatePorts(specs []string) error {
	for _, spec := range specs {
		if _, err := ParsePort(spec); err != nil {
			return err
		}
	}
	return nil
}

// FindPasta locates the pasta binary.
func FindPasta() (string, error) {
	if p := os.Getenv("PIKA_PASTA"); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
		return "", fmt.Errorf("PIKA_PASTA=%s is not a file", p)
	}
	if p, err := exec.LookPath("pasta"); err == nil {
		return p, nil
	}
	for _, p := range []string{"/usr/sbin/pasta", "/usr/bin/pasta", "/usr/local/bin/pasta"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("pasta not found; rootless bridge networking requires pasta")
}

// PastaCommand builds the shell command that configures a network namespace.
// The caller appends --netns because the namespace path is only known after
// the helper creates it.
func PastaCommand(pidfile, logfile string, specs []string) (string, error) {
	pasta, err := FindPasta()
	if err != nil {
		return "", err
	}
	ports := make([]Port, 0, len(specs))
	for _, spec := range specs {
		p, err := ParsePort(spec)
		if err != nil {
			return "", err
		}
		ports = append(ports, p)
	}
	args := []string{
		pasta,
		"--config-net",
		"--dns-forward", "169.254.1.1",
		"--quiet",
		"--pid", pidfile,
		"--log-file", logfile,
	}
	tcp := portSpecs(ports, "tcp")
	udp := portSpecs(ports, "udp")
	for _, spec := range tcp {
		args = append(args, "-t", spec)
	}
	if len(tcp) == 0 {
		args = append(args, "-t", "none")
	}
	for _, spec := range udp {
		args = append(args, "-u", spec)
	}
	if len(udp) == 0 {
		args = append(args, "-u", "none")
	}
	args = append(args, "-T", "none", "-U", "none")
	return ShellJoin(args), nil
}

func portSpecs(ports []Port, proto string) []string {
	var out []string
	for _, p := range ports {
		if p.Protocol != proto {
			continue
		}
		spec := fmt.Sprintf("%d:%d", p.HostPort, p.ContainerPort)
		if p.HostIP != "" {
			spec = p.HostIP + "/" + spec
		}
		out = append(out, spec)
	}
	return out
}

// ShellJoin quotes args for safe use with sh -c.
func ShellJoin(args []string) string {
	out := make([]string, 0, len(args))
	for _, arg := range args {
		out = append(out, shellQuote(arg))
	}
	return strings.Join(out, " ")
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// RootlessNetNSScript creates a rootless netns, starts pasta, and then execs
// the monitor. It must run inside an unshared user and mount namespace.
const RootlessNetNSScript = `
set -eu
pasta_cmd=$1
netns=$2
pidfile=$3
logfile=$4
shift 4
exec 2>>"$logfile"
if [ -s "$pidfile" ]; then
	old=$(cat "$pidfile")
	kill "$old" 2>/dev/null || true
	i=0
	while [ -e "/proc/$old" ] && [ "$i" -lt 40 ]; do
		i=$((i+1))
		sleep 0.05
	done
	[ -e "/proc/$old" ] && kill -9 "$old" 2>/dev/null || true
	rm -f "$pidfile"
fi
unshare --net -- sleep 300 &
holder=$!
trap 'kill "$holder" 2>/dev/null || true' EXIT
i=0
while [ ! -e "/proc/$holder/ns/net" ]; do
	i=$((i+1))
	[ "$i" -lt 100 ] || exit 1
	sleep 0.02
done
# Point pasta straight at the holder: setns via a bind-mounted nsfs file is
# racy on some kernels, while /proc/$pid/ns/net is reliable.
sh -c "$pasta_cmd --netns /proc/$holder/ns/net"
i=0
while [ "$i" -lt 100 ]; do
	if nsenter --net="/proc/$holder/ns/net" ip -o link show 2>/dev/null | grep -qv ': lo:'; then
		break
	fi
	i=$((i+1))
	sleep 0.05
done
if ! nsenter --net="/proc/$holder/ns/net" ip -o link show 2>/dev/null | grep -qv ': lo:'; then
	[ -s "$pidfile" ] && kill "$(cat "$pidfile")" 2>/dev/null || true
	exit 1
fi
: > "$netns"
mount --bind "/proc/$holder/ns/net" "$netns"
kill "$holder" 2>/dev/null || true
wait "$holder" 2>/dev/null || true
trap - EXIT
exec "$@"
`
