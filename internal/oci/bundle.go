package oci

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	oci "github.com/opencontainers/runtime-spec/specs-go"

	"github.com/atharva/pika/internal/caps"
	"github.com/atharva/pika/internal/seccomp"
	pika "github.com/atharva/pika/internal/spec"
)

// Version is the OCI Runtime Spec version written into generated bundles.
const Version = "1.0.2"

// BundleDir returns the OCI bundle directory for a container.
func BundleDir(containerDir string) string { return filepath.Join(containerDir, "bundle") }

// ConfigPath returns the OCI config.json path for a container.
func ConfigPath(containerDir string) string {
	return filepath.Join(BundleDir(containerDir), "config.json")
}

// Build writes an OCI bundle for c. The rootfs is referenced by absolute path so
// the bundle does not need to duplicate it.
func Build(containerDir string, c *pika.Config) (string, error) {
	rootfs, err := filepath.Abs(c.Rootfs)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(rootfs); err != nil || !st.IsDir() {
		return "", fmt.Errorf("rootfs %s is not a directory", rootfs)
	}
	if err := prepareRuntimeFiles(c, rootfs); err != nil {
		return "", err
	}

	dir := BundleDir(containerDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	cs, err := capabilities(c)
	if err != nil {
		return "", err
	}
	mounts, err := containerMounts(c, rootfs)
	if err != nil {
		return "", err
	}
	s := &oci.Spec{
		Version:  Version,
		Hostname: hostname(c),
		Root: &oci.Root{
			Path:     rootfs,
			Readonly: c.ReadOnly,
		},
		Process: &oci.Process{
			Terminal:        c.TTY,
			User:            oci.User{UID: c.UID, GID: c.GID},
			Args:            c.Args,
			Env:             c.Env,
			Cwd:             c.Cwd,
			Capabilities:    cs,
			NoNewPrivileges: true,
			OOMScoreAdj:     &c.OOMScoreAdj,
			Rlimits: []oci.POSIXRlimit{
				{Type: "RLIMIT_NOFILE", Hard: 1024, Soft: 1024},
				{Type: "RLIMIT_CORE", Hard: 0, Soft: 0},
			},
		},
		Mounts: mounts,
		Linux: &oci.Linux{
			Namespaces:    namespaces(c),
			MaskedPaths:   defaultMaskedPaths(),
			ReadonlyPaths: defaultReadonlyPaths(),
			Resources:     resources(c),
			CgroupsPath:   cgroupsPath(c),
			UIDMappings:   idMappings(c.UIDMaps),
			GIDMappings:   idMappings(c.GIDMaps),
		},
		Annotations: map[string]string{
			"pika.id":   c.ID,
			"pika.name": c.Name,
		},
	}
	if !c.SeccompOff {
		s.Linux.Seccomp = seccomp.Default()
	}
	if s.Process.Cwd == "" {
		s.Process.Cwd = "/"
	}
	if len(s.Process.Args) == 0 {
		return "", fmt.Errorf("no command specified")
	}

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(ConfigPath(containerDir), data, 0o600); err != nil {
		return "", err
	}
	return dir, nil
}

func hostname(c *pika.Config) string {
	if c.Hostname != "" {
		return c.Hostname
	}
	if len(c.ID) >= 12 {
		return "pika-" + c.ID[:12]
	}
	return "pika"
}

func capabilities(c *pika.Config) (*oci.LinuxCapabilities, error) {
	set, err := caps.Resolve(c.CapAdd, c.CapDrop, c.UID)
	if err != nil {
		return nil, err
	}
	names := caps.Names(set)
	return &oci.LinuxCapabilities{
		Bounding:    names,
		Effective:   names,
		Permitted:   names,
		Ambient:     names,
		Inheritable: nil,
	}, nil
}

func namespaces(c *pika.Config) []oci.LinuxNamespace {
	var out []oci.LinuxNamespace
	if len(c.UIDMaps) > 0 || len(c.GIDMaps) > 0 {
		out = append(out, oci.LinuxNamespace{Type: oci.UserNamespace})
	}
	out = append(out,
		oci.LinuxNamespace{Type: oci.PIDNamespace},
		oci.LinuxNamespace{Type: oci.IPCNamespace},
		oci.LinuxNamespace{Type: oci.UTSNamespace},
		oci.LinuxNamespace{Type: oci.MountNamespace},
		oci.LinuxNamespace{Type: oci.CgroupNamespace},
	)
	if c.NetMode != "host" {
		ns := oci.LinuxNamespace{Type: oci.NetworkNamespace}
		if c.NetNSPath != "" {
			ns.Path = c.NetNSPath
		}
		out = append(out, ns)
	}
	return out
}

func containerMounts(c *pika.Config, rootfs string) ([]oci.Mount, error) {
	mounts := defaultMounts()
	if err := prepareMountTargets(c.Mounts, rootfs); err != nil {
		return nil, err
	}
	for _, m := range c.Mounts {
		src, err := filepath.Abs(m.Source)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(src); err != nil {
			return nil, fmt.Errorf("mount source %s: %w", m.Source, err)
		}
		dst := filepath.Clean("/" + m.Destination)
		if dst == "/" {
			return nil, fmt.Errorf("mount destination cannot be /")
		}
		opts := []string{"rbind"}
		if m.ReadOnly {
			opts = append(opts, "ro")
		}
		mounts = append(mounts, oci.Mount{
			Destination: dst,
			Type:        "bind",
			Source:      src,
			Options:     opts,
		})
	}
	return mounts, nil
}

func prepareMountTargets(mounts []pika.Mount, rootfs string) error {
	root, err := os.OpenRoot(rootfs)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, m := range mounts {
		rel := strings.TrimPrefix(filepath.Clean("/"+m.Destination), "/")
		if rel == "" {
			return fmt.Errorf("mount destination cannot be /")
		}
		src, err := os.Stat(m.Source)
		if err != nil {
			return fmt.Errorf("mount source %s: %w", m.Source, err)
		}
		if err := root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
			return err
		}
		if src.IsDir() {
			if err := root.MkdirAll(rel, 0o755); err != nil {
				return err
			}
			continue
		}
		f, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		f.Close()
	}
	return nil
}

func defaultMounts() []oci.Mount {
	return []oci.Mount{
		{Destination: "/proc", Type: "proc", Source: "proc"},
		{Destination: "/dev", Type: "tmpfs", Source: "tmpfs", Options: []string{"nosuid", "strictatime", "mode=755", "size=65536k"}},
		{Destination: "/dev/pts", Type: "devpts", Source: "devpts", Options: []string{"nosuid", "noexec", "newinstance", "ptmxmode=0666", "mode=0620", "gid=5"}},
		{Destination: "/dev/shm", Type: "tmpfs", Source: "shm", Options: []string{"nosuid", "noexec", "nodev", "mode=1777", "size=65536k"}},
		{Destination: "/tmp", Type: "tmpfs", Source: "tmpfs", Options: []string{"nosuid", "nodev", "mode=1777"}},
		{Destination: "/dev/mqueue", Type: "mqueue", Source: "mqueue", Options: []string{"nosuid", "noexec", "nodev"}},
		{Destination: "/sys", Type: "sysfs", Source: "sysfs", Options: []string{"nosuid", "noexec", "nodev", "ro"}},
		{Destination: "/sys/fs/cgroup", Type: "cgroup", Source: "cgroup", Options: []string{"nosuid", "noexec", "nodev", "relatime", "ro"}},
	}
}

func defaultMaskedPaths() []string {
	return []string{
		"/proc/acpi",
		"/proc/asound",
		"/proc/kcore",
		"/proc/keys",
		"/proc/latency_stats",
		"/proc/timer_list",
		"/proc/timer_stats",
		"/proc/sched_debug",
		"/sys/firmware",
		"/proc/scsi",
	}
}

func defaultReadonlyPaths() []string {
	return []string{
		"/proc/bus",
		"/proc/fs",
		"/proc/irq",
		"/proc/sys",
		"/proc/sysrq-trigger",
	}
}

func resources(c *pika.Config) *oci.LinuxResources {
	r := c.Resources
	linux := &oci.LinuxResources{Devices: devices()}
	if r.MemoryBytes > 0 {
		limit := r.MemoryBytes
		swap := r.MemorySwap
		if swap == 0 {
			swap = limit
		}
		linux.Memory = &oci.LinuxMemory{Limit: &limit, Swap: &swap}
	}
	if r.CPUs > 0 || r.CPUShares > 0 {
		cpu := &oci.LinuxCPU{}
		if r.CPUs > 0 {
			quota := int64(r.CPUs * 100000)
			period := uint64(100000)
			cpu.Quota = &quota
			cpu.Period = &period
		}
		if r.CPUShares > 0 {
			shares := uint64(r.CPUShares)
			cpu.Shares = &shares
		}
		linux.CPU = cpu
	}
	if r.PidsLimit > 0 {
		limit := r.PidsLimit
		linux.Pids = &oci.LinuxPids{Limit: &limit}
	}
	return linux
}

func cgroupsPath(c *pika.Config) string {
	if c.CgroupsPath != "" {
		return c.CgroupsPath
	}
	if os.Geteuid() != 0 {
		return ""
	}
	return "pika/" + c.ID
}

func idMappings(maps []pika.IDMap) []oci.LinuxIDMapping {
	if len(maps) == 0 {
		return nil
	}
	out := make([]oci.LinuxIDMapping, 0, len(maps))
	for _, m := range maps {
		out = append(out, oci.LinuxIDMapping{
			ContainerID: m.ContainerID,
			HostID:      m.HostID,
			Size:        m.Size,
		})
	}
	return out
}

func devices() []oci.LinuxDeviceCgroup {
	return []oci.LinuxDeviceCgroup{{Allow: false, Access: "rwm"}}
}

func prepareRuntimeFiles(c *pika.Config, rootfs string) error {
	etc := filepath.Join(rootfs, "etc")
	if err := os.MkdirAll(etc, 0o755); err != nil {
		return err
	}
	host := hostname(c)
	if err := os.WriteFile(filepath.Join(etc, "hostname"), []byte(host+"\n"), 0o644); err != nil {
		return err
	}
	hosts := "127.0.0.1\tlocalhost\n::1\tlocalhost\n"
	if c.NetIP != "" {
		hosts += c.NetIP + "\t" + host + "\n"
	} else {
		hosts += "127.0.0.1\t" + host + "\n"
	}
	if err := os.WriteFile(filepath.Join(etc, "hosts"), []byte(hosts), 0o644); err != nil {
		return err
	}
	var resolv strings.Builder
	if len(c.DNS) == 0 {
		if data, err := os.ReadFile("/etc/resolv.conf"); err == nil {
			resolv.Write(data)
		} else {
			resolv.WriteString("nameserver 1.1.1.1\nnameserver 8.8.8.8\n")
		}
	} else {
		for _, d := range c.DNS {
			resolv.WriteString("nameserver " + d + "\n")
		}
	}
	return os.WriteFile(filepath.Join(etc, "resolv.conf"), []byte(resolv.String()), 0o644)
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
