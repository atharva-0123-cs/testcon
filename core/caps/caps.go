package caps

import (
	"fmt"
	"strings"

	"golang.org/x/sys/unix"
)

var names = map[string]int{
	"CHOWN": 0, "DAC_OVERRIDE": 1, "DAC_READ_SEARCH": 2, "FOWNER": 3,
	"FSETID": 4, "KILL": 5, "SETGID": 6, "SETUID": 7, "SETPCAP": 8,
	"LINUX_IMMUTABLE": 9, "NET_BIND_SERVICE": 10, "NET_BROADCAST": 11,
	"NET_ADMIN": 12, "NET_RAW": 13, "IPC_LOCK": 14, "IPC_OWNER": 15,
	"SYS_MODULE": 16, "SYS_RAWIO": 17, "SYS_CHROOT": 18, "SYS_PTRACE": 19,
	"SYS_PACCT": 20, "SYS_ADMIN": 21, "SYS_BOOT": 22, "SYS_NICE": 23,
	"SYS_RESOURCE": 24, "SYS_TIME": 25, "SYS_TTY_CONFIG": 26, "MKNOD": 27,
	"LEASE": 28, "AUDIT_WRITE": 29, "AUDIT_CONTROL": 30, "SETFCAP": 31,
	"MAC_OVERRIDE": 32, "MAC_ADMIN": 33, "SYSLOG": 34, "WAKE_ALARM": 35,
	"BLOCK_SUSPEND": 36, "AUDIT_READ": 37, "PERFMON": 38, "BPF": 39,
	"CHECKPOINT_RESTORE": 40,
}

const lastCap = 40

// Default is the reduced capability set for a rootful container. It resembles
// the Docker/Podman default and deliberately excludes SYS_ADMIN, NET_ADMIN,
// SYS_MODULE, SYS_PTRACE and friends.
var Default = []int{0, 1, 3, 4, 5, 6, 7, 8, 10, 13, 18, 27, 29, 31}

// Names converts a capability bit set into OCI capability names.
func Names(set []int) []string {
	out := make([]string, 0, len(set))
	for _, c := range set {
		name := ""
		for n, v := range names {
			if v == c {
				name = "CAP_" + n
				break
			}
		}
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// Resolve computes the final capability set for a container.
func Resolve(add, drop []string, uid uint32) ([]int, error) {
	var base []int
	if uid == 0 {
		base = append([]int(nil), Default...)
	}

	in := func(set []int, c int) bool {
		for _, x := range set {
			if x == c {
				return true
			}
		}
		return false
	}
	all := func() []int {
		out := make([]int, 0, lastCap+1)
		for i := 0; i <= lastCap; i++ {
			out = append(out, i)
		}
		return out
	}

	for _, s := range drop {
		up := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(s), "CAP_"))
		if up == "ALL" {
			base = nil
			continue
		}
		c, ok := names[up]
		if !ok {
			return nil, fmt.Errorf("unknown capability %q", s)
		}
		var out []int
		for _, x := range base {
			if x != c {
				out = append(out, x)
			}
		}
		base = out
	}
	for _, s := range add {
		up := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(s), "CAP_"))
		if up == "ALL" {
			base = all()
			continue
		}
		c, ok := names[up]
		if !ok {
			return nil, fmt.Errorf("unknown capability %q", s)
		}
		if !in(base, c) {
			base = append(base, c)
		}
	}
	return base, nil
}

// DropBounding removes capabilities not in set from the bounding set. Call
// before dropping privileges.
func DropBounding(set []int) {
	keep := map[int]bool{}
	for _, c := range set {
		keep[c] = true
	}
	for c := 0; c <= lastCap; c++ {
		if keep[c] {
			continue
		}
		// Ignore failures: rootless user namespaces may not permit every drop.
		_ = unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(c), 0, 0, 0)
	}
}

// Apply installs the effective, permitted, inheritable and ambient sets.
func Apply(set []int) error {
	var data [2]unix.CapUserData
	for _, c := range set {
		if c < 0 || c >= 64 {
			continue
		}
		bit := uint32(1) << (uint(c) % 32)
		data[c/32].Effective |= bit
		data[c/32].Permitted |= bit
		data[c/32].Inheritable |= bit
	}
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3, Pid: 0}
	if err := unix.Capset(&hdr, &data[0]); err != nil {
		return fmt.Errorf("capset: %w", err)
	}
	// Raise ambient capabilities so they survive exec for non-root users.
	for _, c := range set {
		_ = unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_RAISE, uintptr(c), 0, 0)
	}
	return nil
}
