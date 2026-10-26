package oci

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	oci "github.com/opencontainers/runtime-spec/specs-go"

	pika "github.com/atharva/pika/internal/spec"
)

func buildTestBundle(t *testing.T, c *pika.Config) *oci.Spec {
	t.Helper()
	rootfs := t.TempDir()
	c.Rootfs = rootfs
	dir := t.TempDir()
	if _, err := Build(dir, c); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(BundleDir(dir), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s oci.Spec
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

func TestBuildSecurityDefaults(t *testing.T) {
	s := buildTestBundle(t, &pika.Config{ID: "abc", Args: []string{"/bin/sh"}})
	if !s.Process.NoNewPrivileges {
		t.Error("no_new_privileges is not set")
	}
	if s.Process.OOMScoreAdj == nil || *s.Process.OOMScoreAdj != 0 {
		t.Errorf("oom score adjustment = %v, want 0", s.Process.OOMScoreAdj)
	}
	if len(s.Process.Rlimits) != 2 {
		t.Fatalf("rlimits = %+v, want NOFILE and CORE", s.Process.Rlimits)
	}
	if s.Linux.Seccomp == nil || s.Linux.Seccomp.DefaultAction != oci.ActAllow {
		t.Fatalf("seccomp policy = %+v", s.Linux.Seccomp)
	}
	if len(s.Linux.MaskedPaths) == 0 || len(s.Linux.ReadonlyPaths) == 0 {
		t.Error("masked or read-only paths are empty")
	}
}

func TestBuildSeccompUnconfined(t *testing.T) {
	s := buildTestBundle(t, &pika.Config{ID: "abc", Args: []string{"/bin/sh"}, SeccompOff: true})
	if s.Linux.Seccomp != nil {
		t.Fatalf("seccomp policy = %+v, want nil", s.Linux.Seccomp)
	}
}

func TestBuildOOMScore(t *testing.T) {
	s := buildTestBundle(t, &pika.Config{ID: "abc", Args: []string{"/bin/sh"}, OOMScoreAdj: 100})
	if s.Process.OOMScoreAdj == nil || *s.Process.OOMScoreAdj != 100 {
		t.Errorf("oom score adjustment = %v, want 100", s.Process.OOMScoreAdj)
	}
}

func TestBuildIDMappings(t *testing.T) {
	s := buildTestBundle(t, &pika.Config{
		ID:      "abc",
		Args:    []string{"/bin/sh"},
		UIDMaps: []pika.IDMap{{ContainerID: 0, HostID: 1000, Size: 1}, {ContainerID: 1, HostID: 524288, Size: 1000}},
		GIDMaps: []pika.IDMap{{ContainerID: 0, HostID: 1000, Size: 1}, {ContainerID: 1, HostID: 524288, Size: 1000}},
	})
	if len(s.Linux.UIDMappings) != 2 || s.Linux.UIDMappings[1].HostID != 524288 {
		t.Fatalf("uid mappings = %+v", s.Linux.UIDMappings)
	}
	found := false
	for _, ns := range s.Linux.Namespaces {
		if ns.Type == oci.UserNamespace {
			found = true
		}
	}
	if !found {
		t.Error("user namespace was not added")
	}
}
