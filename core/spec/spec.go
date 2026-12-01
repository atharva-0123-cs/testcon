package spec

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Mount is a bind mount requested by the user.
type Mount struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	ReadOnly    bool   `json:"readOnly"`
	Volume      string `json:"volume,omitempty"`
}

// Resources contains the cgroup v2 limits for a container.
type Resources struct {
	MemoryBytes int64   `json:"memoryBytes,omitempty"`
	MemorySwap  int64   `json:"memorySwap,omitempty"`
	CPUs        float64 `json:"cpus,omitempty"`
	CPUShares   int64   `json:"cpuShares,omitempty"`
	PidsLimit   int64   `json:"pidsLimit,omitempty"`
}

// IDMap maps a range of container IDs to host IDs.
type IDMap struct {
	ContainerID uint32 `json:"containerID"`
	HostID      uint32 `json:"hostID"`
	Size        uint32 `json:"size"`
}

// Healthcheck describes a command run periodically inside a container.
type Healthcheck struct {
	Command     string `json:"command"`
	Interval    int    `json:"interval"`    // seconds
	Timeout     int    `json:"timeout"`     // seconds
	StartPeriod int    `json:"startPeriod"` // seconds
	Retries     int    `json:"retries"`
}

// Config is the immutable description of a container, written before start.
type Config struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Rootfs        string       `json:"rootfs"`
	Args          []string     `json:"args"`
	Env           []string     `json:"env,omitempty"`
	Cwd           string       `json:"cwd"`
	Hostname      string       `json:"hostname"`
	User          string       `json:"user,omitempty"`
	UID           uint32       `json:"uid"`
	GID           uint32       `json:"gid"`
	TTY           bool         `json:"tty"`
	Interactive   bool         `json:"interactive"`
	ReadOnly      bool         `json:"readOnly"`
	Detach        bool         `json:"detach"`
	Remove        bool         `json:"remove"`
	Rootless      bool         `json:"rootless"`
	StopTimeout   int          `json:"stopTimeout,omitempty"`
	CapAdd        []string     `json:"capAdd,omitempty"`
	CapDrop       []string     `json:"capDrop,omitempty"`
	SeccompOff    bool         `json:"seccompOff,omitempty"`
	OOMScoreAdj   int          `json:"oomScoreAdj,omitempty"`
	UIDMaps       []IDMap      `json:"uidMaps,omitempty"`
	GIDMaps       []IDMap      `json:"gidMaps,omitempty"`
	CgroupManager string       `json:"cgroupManager,omitempty"`
	CgroupsPath   string       `json:"cgroupsPath,omitempty"`
	Mounts        []Mount      `json:"mounts,omitempty"`
	Resources     Resources    `json:"resources"`
	NetMode       string       `json:"netMode"` // none, host, bridge
	Network       string       `json:"network,omitempty"`
	NetNSPath     string       `json:"netNSPath,omitempty"`
	Ports         []string     `json:"ports,omitempty"`
	NetIface      string       `json:"netIface,omitempty"`
	NetIP         string       `json:"netIP,omitempty"`
	NetGateway    string       `json:"netGateway,omitempty"`
	NetPrefix     int          `json:"netPrefix,omitempty"`
	DNS           []string     `json:"dns,omitempty"`
	Image         string       `json:"image,omitempty"`
	RestartPolicy string       `json:"restartPolicy,omitempty"` // no, always, unless-stopped, on-failure
	RestartMax    int          `json:"restartMax,omitempty"`
	RestartCount  int          `json:"restartCount,omitempty"`
	Healthcheck   *Healthcheck `json:"healthcheck,omitempty"`
	Created       time.Time    `json:"created"`
}

// ContainerDir is the per-container state directory beneath root.
func ContainerDir(root, id string) string {
	return filepath.Join(root, id)
}

func (c *Config) Save(dir string) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, "config.json"), data, 0o600)
}

func Load(dir string) (*Config, error) {
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return &c, nil
}

// ParseRestartPolicy parses no, always, unless-stopped, or on-failure[:max].
func ParseRestartPolicy(value string) (policy string, max int, err error) {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" || value == "no" {
		return "no", 0, nil
	}
	parts := strings.SplitN(value, ":", 2)
	policy = parts[0]
	switch policy {
	case "always", "unless-stopped":
		if len(parts) == 2 {
			return "", 0, fmt.Errorf("restart policy %q does not take a retry count", policy)
		}
		return policy, 0, nil
	case "on-failure":
		if len(parts) == 2 {
			n, err := strconv.Atoi(parts[1])
			if err != nil || n < 0 {
				return "", 0, fmt.Errorf("invalid on-failure retry count %q", parts[1])
			}
			max = n
		}
		return policy, max, nil
	default:
		return "", 0, fmt.Errorf("invalid restart policy %q", value)
	}
}

// ParseUser parses "uid", "uid:gid" or "name" (name is not resolved).
func ParseUser(s string) (uid, gid uint32, err error) {
	if s == "" {
		return 0, 0, nil
	}
	parts := strings.SplitN(s, ":", 2)
	u, err := strconv.ParseUint(parts[0], 10, 32)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid user %q: only numeric uid[:gid] is supported", s)
	}
	uid = uint32(u)
	gid = uid
	if len(parts) == 2 {
		g, err := strconv.ParseUint(parts[1], 10, 32)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid gid %q", parts[1])
		}
		gid = uint32(g)
	}
	return uid, gid, nil
}

// ParseBytes parses sizes such as "64m", "1g", "512k" or a raw byte count.
func ParseBytes(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	s = strings.TrimSpace(strings.ToLower(s))
	mult := int64(1)
	for _, suffix := range []struct {
		s string
		m int64
	}{
		{"kib", 1024}, {"mib", 1024 * 1024}, {"gib", 1024 * 1024 * 1024},
		{"kb", 1000}, {"mb", 1000 * 1000}, {"gb", 1000 * 1000 * 1000},
		{"k", 1024}, {"m", 1024 * 1024}, {"g", 1024 * 1024 * 1024},
		{"b", 1},
	} {
		if strings.HasSuffix(s, suffix.s) {
			mult = suffix.m
			s = strings.TrimSuffix(s, suffix.s)
			break
		}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return n * mult, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
