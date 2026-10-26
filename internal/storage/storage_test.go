package storage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func makeLayer(t *testing.T, entries map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		h := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), "sha256:" + hex.EncodeToString(sum[:])
}

func TestSanitizeRef(t *testing.T) {
	got := SanitizeRef("docker.io/library/alpine:3.20")
	want := "docker.io_library_alpine_3.20"
	if got != want {
		t.Fatalf("SanitizeRef = %q, want %q", got, want)
	}
}

func TestPutBlobAndBuildSnapshot(t *testing.T) {
	store := New(t.TempDir())
	layer1, d1 := makeLayer(t, map[string]string{"a": "one", "b/c": "keep", "drop": "x"})
	if _, err := store.PutBlob(d1, bytes.NewReader(layer1)); err != nil {
		t.Fatal(err)
	}
	layer2, d2 := makeLayer(t, map[string]string{"a": "two", ".wh.drop": ""})
	if _, err := store.PutBlob(d2, bytes.NewReader(layer2)); err != nil {
		t.Fatal(err)
	}
	rootfs, err := store.BuildSnapshot("sha256:manifest", []string{d1, d2}, []byte(`{"ref":"test"}`))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(rootfs, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "two" {
		t.Fatalf("a = %q, want two", data)
	}
	if _, err := os.Stat(filepath.Join(rootfs, "drop")); !os.IsNotExist(err) {
		t.Fatalf("whiteout did not remove drop: %v", err)
	}
	if _, err := store.BuildSnapshot("sha256:manifest", []string{d1, d2}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestPutBlobDigestMismatch(t *testing.T) {
	store := New(t.TempDir())
	if _, err := store.PutBlob("sha256:deadbeef", bytes.NewReader([]byte("data"))); err == nil {
		t.Fatal("expected digest mismatch")
	}
}

func TestMountFromStateAndRemoveContainer(t *testing.T) {
	store := New(t.TempDir())
	dir := store.ContainerDir("abc")
	if err := os.MkdirAll(filepath.Join(dir, "merged"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := MountFromState("copy", nil, filepath.Join(dir, "upper"), filepath.Join(dir, "work"), filepath.Join(dir, "merged"), ParseMountPID(" 42 "))
	if m.MountPID != 42 || m.Driver != "copy" {
		t.Fatalf("unexpected mount %+v", m)
	}
	if err := store.RemoveContainer("abc", m); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("container dir still exists: %v", err)
	}
}

func TestPrepareContainerForceCopy(t *testing.T) {
	store := New(t.TempDir())
	lower := filepath.Join(t.TempDir(), "rootfs")
	if err := os.MkdirAll(lower, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lower, "hello"), []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := store.PrepareContainer("abc", []string{lower}, PrepareOptions{ForceCopy: true})
	if err != nil {
		t.Fatal(err)
	}
	defer store.RemoveContainer("abc", m)
	if m.Driver != "copy" {
		t.Fatalf("driver = %q, want copy", m.Driver)
	}
	data, err := os.ReadFile(filepath.Join(m.Merged, "hello"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "world" {
		t.Fatalf("hello = %q, want world", data)
	}
}

func TestValidVolumeName(t *testing.T) {
	valid := []string{"data", "my_data", "my-data", "my.data", "a1"}
	for _, name := range valid {
		if !ValidVolumeName(name) {
			t.Errorf("ValidVolumeName(%q) = false, want true", name)
		}
	}
	invalid := []string{"", ".data", "_data", "-data", "../data", "a/b", "a b", string(make([]byte, 256))}
	for _, name := range invalid {
		if ValidVolumeName(name) {
			t.Errorf("ValidVolumeName(%q) = true, want false", name)
		}
	}
}

func TestVolumeLifecycle(t *testing.T) {
	store := New(t.TempDir())
	if _, err := store.CreateVolume("../bad"); err == nil {
		t.Fatal("CreateVolume accepted invalid name")
	}
	path, err := store.CreateVolume("data")
	if err != nil {
		t.Fatal(err)
	}
	if want := store.VolumePath("data"); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	if err := os.WriteFile(filepath.Join(path, "marker"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateVolume("data"); err != nil {
		t.Fatalf("CreateVolume existing: %v", err)
	}
	names, err := store.ListVolumes()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "data" {
		t.Fatalf("ListVolumes = %v, want [data]", names)
	}
	if err := store.RemoveVolume("data"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("volume data still exists: %v", err)
	}
	names, err = store.ListVolumes()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 0 {
		t.Fatalf("ListVolumes after remove = %v", names)
	}
}
