package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const cgroupRoot = "/sys/fs/cgroup"

type cgroupStats struct {
	CPUUsageUsec  uint64
	MemoryCurrent uint64
	MemoryMax     uint64
	PidsCurrent   uint64
}

func cgroupPath(pid int) (string, error) {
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
		parts := strings.SplitN(scanner.Text(), ":", 3)
		if len(parts) != 3 || parts[0] != "0" || parts[1] != "" {
			continue
		}
		path := filepath.Join(cgroupRoot, filepath.Clean("/"+parts[2]))
		if path != cgroupRoot && !strings.HasPrefix(path, cgroupRoot+string(filepath.Separator)) {
			return "", fmt.Errorf("cgroup path escapes %s", cgroupRoot)
		}
		return path, nil
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("cgroup v2 entry not found for pid %d", pid)
}

func readCgroupStats(pid int) (cgroupStats, error) {
	dir, err := cgroupPath(pid)
	if err != nil {
		return cgroupStats{}, err
	}
	var st cgroupStats
	if v, ok := readCgroupValue(filepath.Join(dir, "cpu.stat"), "usage_usec"); ok {
		st.CPUUsageUsec = v
	}
	if v, ok := readCgroupValue(filepath.Join(dir, "memory.current"), ""); ok {
		st.MemoryCurrent = v
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "memory.max")); err == nil {
		if s := strings.TrimSpace(string(raw)); s != "max" {
			st.MemoryMax, _ = strconv.ParseUint(s, 10, 64)
		}
	}
	if v, ok := readCgroupValue(filepath.Join(dir, "pids.current"), ""); ok {
		st.PidsCurrent = v
	}
	return st, nil
}

func readCgroupFiles(pid int, names []string) map[string]string {
	dir, err := cgroupPath(pid)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, name := range names {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			out[name] = string(data)
		}
	}
	return out
}

func readCgroupValue(path, key string) (uint64, bool) {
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
