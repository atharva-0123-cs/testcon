// Package idmap parses and translates user-namespace ID mappings.
package idmap

import (
	"bufio"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"strings"

	"github.com/atharva/pika/internal/spec"
)

// Parse parses entries in containerID:hostID:size form.
func Parse(values []string) ([]spec.IDMap, error) {
	out := make([]spec.IDMap, 0, len(values))
	for _, value := range values {
		parts := strings.Split(value, ":")
		if len(parts) != 3 {
			return nil, fmt.Errorf("mapping %q must be containerID:hostID:size", value)
		}
		container, err := parseID(parts[0], "container ID", value)
		if err != nil {
			return nil, err
		}
		host, err := parseID(parts[1], "host ID", value)
		if err != nil {
			return nil, err
		}
		size, err := parseID(parts[2], "size", value)
		if err != nil {
			return nil, err
		}
		if size == 0 {
			return nil, fmt.Errorf("mapping %q has zero size", value)
		}
		if uint64(container)+uint64(size) > 1<<32 || uint64(host)+uint64(size) > 1<<32 {
			return nil, fmt.Errorf("mapping %q overflows the 32-bit ID space", value)
		}
		out = append(out, spec.IDMap{ContainerID: container, HostID: host, Size: size})
	}
	return out, nil
}

func parseID(value, name, mapping string) (uint32, error) {
	n, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("mapping %q has invalid %s %q", mapping, name, value)
	}
	return uint32(n), nil
}

// Covers reports whether id is mapped by maps.
func Covers(maps []spec.IDMap, id uint32) bool {
	for _, m := range maps {
		if id >= m.ContainerID && uint64(id) < uint64(m.ContainerID)+uint64(m.Size) {
			return true
		}
	}
	return false
}

// Translate converts host IDs to IDs in the parent user namespace used by
// Pika's rootless helper. rootBase maps to outer ID 0 and subordinate ranges
// map to outer IDs starting at 1. Ranges spanning multiple subordinate ranges
// are rejected.
func Translate(maps []spec.IDMap, rootBase uint32, subRanges [][2]uint32) ([]spec.IDMap, error) {
	out := make([]spec.IDMap, 0, len(maps))
	for _, m := range maps {
		if m.HostID == rootBase && m.Size == 1 {
			out = append(out, spec.IDMap{ContainerID: m.ContainerID, HostID: 0, Size: 1})
			continue
		}
		start, size, ok := FindSubRange(subRanges, m.HostID)
		if !ok || uint64(m.HostID)+uint64(m.Size) > uint64(start)+uint64(size) {
			return nil, fmt.Errorf("host ID range %d:%d is outside the rootless mapping for this user", m.HostID, m.Size)
		}
		out = append(out, spec.IDMap{
			ContainerID: m.ContainerID,
			HostID:      1 + (m.HostID - start),
			Size:        m.Size,
		})
	}
	return out, nil
}

// SubRanges returns the subordinate ID ranges for uid from path
// (/etc/subuid or /etc/subgid).
func SubRanges(path string, uid int) ([][2]uint32, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	username := ""
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		username = u.Username
	}
	uidString := strconv.Itoa(uid)
	var out [][2]uint32
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) != 3 || (parts[0] != username && parts[0] != uidString) {
			continue
		}
		start, err1 := strconv.ParseUint(parts[1], 10, 32)
		size, err2 := strconv.ParseUint(parts[2], 10, 32)
		if err1 != nil || err2 != nil || size == 0 {
			continue
		}
		out = append(out, [2]uint32{uint32(start), uint32(size)})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// FindSubRange returns the subordinate range containing hostID.
func FindSubRange(ranges [][2]uint32, hostID uint32) (start, size uint32, ok bool) {
	for _, r := range ranges {
		if uint64(hostID) >= uint64(r[0]) && uint64(hostID) < uint64(r[0])+uint64(r[1]) {
			return r[0], r[1], true
		}
	}
	return 0, 0, false
}
