package image

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atharva/pika/internal/storage"
)

func TestParseRef(t *testing.T) {
	cases := []struct{ in, reg, repo, tag string }{
		{"alpine", "registry-1.docker.io", "library/alpine", "latest"},
		{"alpine:3.20", "registry-1.docker.io", "library/alpine", "3.20"},
		{"docker.io/library/alpine:3.20", "registry-1.docker.io", "library/alpine", "3.20"},
		{"ghcr.io/foo/bar:v1", "ghcr.io", "foo/bar", "v1"},
		{"localhost:5000/foo", "localhost:5000", "foo", "latest"},
		{"registry.example.com/a/b@sha256:abc", "registry.example.com", "a/b", "sha256:abc"},
	}
	for _, c := range cases {
		reg, repo, tag, err := parseRef(c.in)
		if err != nil {
			t.Fatalf("parseRef(%q): %v", c.in, err)
		}
		if reg != c.reg || repo != c.repo || tag != c.tag {
			t.Fatalf("parseRef(%q) = %q %q %q", c.in, reg, repo, tag)
		}
	}
	if _, _, _, err := parseRef(""); err == nil {
		t.Fatal("expected error for empty reference")
	}
}

func TestParseChallenge(t *testing.T) {
	realm, service, scope, err := parseChallenge(`Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/alpine:pull"`)
	if err != nil {
		t.Fatal(err)
	}
	if realm != "https://auth.docker.io/token" || service != "registry.docker.io" || scope != "repository:library/alpine:pull" {
		t.Fatalf("got %q %q %q", realm, service, scope)
	}
	if _, _, _, err := parseChallenge("Basic abc"); err == nil {
		t.Fatal("expected error for non-bearer challenge")
	}
}

func TestVerifyDigest(t *testing.T) {
	data := []byte("hello")
	sum := sha256.Sum256(data)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if err := verifyDigest(data, digest); err != nil {
		t.Fatal(err)
	}
	if err := verifyDigest(data, "sha256:deadbeef"); err == nil {
		t.Fatal("expected digest mismatch")
	}
}

func TestGetIgnoresLegacyCache(t *testing.T) {
	legacy := t.TempDir()
	t.Setenv("PIKA_IMAGE_ROOT", legacy)
	t.Setenv("PIKA_STORAGE_ROOT", t.TempDir())
	ref := "alpine:3.20"
	dir := filepath.Join(legacy, storage.SanitizeRef(ref))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(&Meta{Ref: ref, Rootfs: "rootfs"})
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(ref); err == nil {
		t.Fatal("legacy image cache should not be read")
	}
	list, err := List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("List = %+v", list)
	}
}

func TestRemoveAndPrune(t *testing.T) {
	t.Setenv("PIKA_STORAGE_ROOT", t.TempDir())
	store := storage.New(storage.DefaultRoot())
	if err := store.Ensure(); err != nil {
		t.Fatal(err)
	}
	digest := "sha256:abc123"
	blob := store.BlobPath(digest)
	if err := os.WriteFile(blob, []byte("layer"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := store.SnapshotPath(digest)
	if err := os.MkdirAll(filepath.Join(snap, "rootfs"), 0o755); err != nil {
		t.Fatal(err)
	}
	ref := "example.com/demo:latest"
	m := &Meta{Ref: ref, Digest: digest, Rootfs: filepath.Join(snap, "rootfs"), Snapshot: snap, Layers: []string{digest}}
	if err := writeImageMeta(store, m); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(ref); err != nil {
		t.Fatal(err)
	}
	if err := Remove(ref); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(ref); err == nil {
		t.Fatal("image still present after Remove")
	}
	if err := Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(blob); !os.IsNotExist(err) {
		t.Fatalf("blob not pruned: %v", err)
	}
	if _, err := os.Stat(snap); !os.IsNotExist(err) {
		t.Fatalf("snapshot not pruned: %v", err)
	}
}

func TestResolveByDigest(t *testing.T) {
	t.Setenv("PIKA_STORAGE_ROOT", t.TempDir())
	store := storage.New(storage.DefaultRoot())
	if err := store.Ensure(); err != nil {
		t.Fatal(err)
	}
	add := func(ref, digest string) {
		snap := store.SnapshotPath(digest)
		rootfs := filepath.Join(snap, "rootfs")
		if err := os.MkdirAll(rootfs, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeImageMeta(store, &Meta{Ref: ref, Digest: digest, Rootfs: rootfs, Snapshot: snap}); err != nil {
			t.Fatal(err)
		}
	}
	a := "sha256:" + strings.Repeat("a", 64)
	b := "sha256:" + strings.Repeat("b", 64)
	c := "sha256:" + strings.Repeat("a", 63) + "c"
	add("alpine:3.20", a)
	add("busybox:latest", b)
	add("example.com/demo:1", c)

	for _, tc := range []struct {
		ref, want string
	}{
		{"alpine:3.20", "alpine:3.20"},
		{a, "alpine:3.20"},
		{strings.TrimPrefix(a, "sha256:"), "alpine:3.20"},
		{"bbbb", "busybox:latest"},
	} {
		m, err := Resolve(tc.ref)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", tc.ref, err)
		}
		if m.Ref != tc.want {
			t.Fatalf("Resolve(%q) = %q, want %q", tc.ref, m.Ref, tc.want)
		}
	}
	if _, err := Resolve("aaaa"); err == nil {
		t.Fatal("expected ambiguous prefix error")
	}
	if _, err := Resolve("cccc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Resolve missing = %v, want ErrNotFound", err)
	}
}
