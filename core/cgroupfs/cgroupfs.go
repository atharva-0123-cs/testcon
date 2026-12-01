// Package cgroupfs reads cgroup v2 counters for a running container.
package cgroupfs

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const root = "/sys/fs/cgroup"

// Path returns the cgroup directory for pid using /proc/<pid>/cgroup.
func Path(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid pid %d", pid)
	}
	f, err := os.Open(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return "", err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 || parts[0] != "0" || parts[1] != "" {
			continue
		}
		rel := filepath.Clean("/" + parts[2])
		path := filepath.Join(root, rel)
		if path != root && !strings.HasPrefix(path, root+string(filepath.Separator)) {
			return "", fmt.Errorf("cgroup path escapes %s", root)
		}
		return path, nil
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("cgroup v2 entry not found for pid %d", pid)
}

// Stats is the subset of cgroup counters used by pika stats.
type Stats struct {
	CPUUsageUsec  uint64
	MemoryCurrent uint64
	MemoryMax     uint64
	PidsCurrent   uint64
}

// ReadStats reads cgroup counters for pid.
func ReadStats(pid int) (Stats, error) {
	dir, err := Path(pid)
	if err != nil {
		return Stats{}, err
	}
	var st Stats
	if v, ok := readValue(filepath.Join(dir, "cpu.stat"), "usage_usec"); ok {
		st.CPUUsageUsec = v
	}
	if v, ok := readValue(filepath.Join(dir, "memory.current"), ""); ok {
		st.MemoryCurrent = v
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "memory.max")); err == nil {
		if s := strings.TrimSpace(string(raw)); s != "max" {
			st.MemoryMax, _ = strconv.ParseUint(s, 10, 64)
		}
	}
	if v, ok := readValue(filepath.Join(dir, "pids.current"), ""); ok {
		st.PidsCurrent = v
	}
	return st, nil
}

// ReadFiles returns the selected cgroup files for inspect.
func ReadFiles(pid int, names []string) map[string]string {
	dir, err := Path(pid)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil {
			out[name] = string(data)
		}
	}
	return out
}

func readValue(path, key string) (uint64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	if key == "" {
		v, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
		return v, err == nil
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == key {
			v, err := strconv.ParseUint(fields[1], 10, 64)
			return v, err == nil
		}
	}
	return 0, false
}
