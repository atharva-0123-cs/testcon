package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	cstorage "github.com/containers/storage"
)

// Store owns Pika's persistent image layers, snapshots, and container writes.
type Store struct {
	Root    string
	RunRoot string
	cs      cstorage.Store
}

// DefaultRoot returns the persistent storage root.
func DefaultRoot() string {
	if x := os.Getenv("PIKA_STORAGE_ROOT"); x != "" {
		return x
	}
	if os.Geteuid() == 0 {
		return "/var/lib/pika/storage"
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err == nil && home != "" {
			base = filepath.Join(home, ".local", "share")
		}
	}
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "pika", "storage")
}

// New returns a store rooted at root.
func New(root string) *Store { return &Store{Root: root, RunRoot: DefaultRunRoot(root)} }

func (s *Store) BlobsDir() string     { return filepath.Join(s.Root, "blobs", "sha256") }
func (s *Store) SnapshotsDir() string { return filepath.Join(s.Root, "snapshots", "sha256") }
func (s *Store) ImagesDir() string    { return filepath.Join(s.Root, "images") }
func (s *Store) VolumesDir() string   { return filepath.Join(s.Root, "volumes") }
func (s *Store) TmpDir() string       { return filepath.Join(s.Root, "tmp") }

func digestHex(digest string) string {
	return strings.TrimPrefix(digest, "sha256:")
}

func (s *Store) BlobPath(digest string) string {
	return filepath.Join(s.BlobsDir(), digestHex(digest))
}

func (s *Store) SnapshotPath(digest string) string {
	return filepath.Join(s.SnapshotsDir(), digestHex(digest))
}

func (s *Store) ImageDir(ref string) string {
	return filepath.Join(s.ImagesDir(), SanitizeRef(ref))
}

// VolumeDir returns the directory holding a named volume.
func (s *Store) VolumeDir(name string) string {
	return filepath.Join(s.VolumesDir(), name)
}

// VolumePath returns the data directory mounted into containers.
func (s *Store) VolumePath(name string) string {
	return filepath.Join(s.VolumeDir(name), "_data")
}

// ValidVolumeName reports whether name can be used as a volume name.
func ValidVolumeName(name string) bool {
	if name == "" || len(name) > 255 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '-', r == '_':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// CreateVolume creates a named volume if it does not already exist.
func (s *Store) CreateVolume(name string) (string, error) {
	if !ValidVolumeName(name) {
		return "", fmt.Errorf("invalid volume name %q", name)
	}
	if err := s.Ensure(); err != nil {
		return "", err
	}
	path := s.VolumePath(name)
	if err := os.MkdirAll(path, 0o755); err != nil {
		return "", err
	}
	return path, nil
}

// ListVolumes returns the sorted names of existing volumes.
func (s *Store) ListVolumes() ([]string, error) {
	entries, err := os.ReadDir(s.VolumesDir())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && ValidVolumeName(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// RemoveVolume deletes a named volume and its data.
func (s *Store) RemoveVolume(name string) error {
	if !ValidVolumeName(name) {
		return fmt.Errorf("invalid volume name %q", name)
	}
	if err := os.RemoveAll(s.VolumeDir(name)); err != nil {
		return err
	}
	return nil
}

// SanitizeRef converts an image reference into a safe directory name.
func SanitizeRef(ref string) string {
	out := make([]rune, 0, len(ref))
	for _, r := range ref {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			out = append(out, r)
		case r == '.', r == '-', r == '_':
			out = append(out, r)
		default:
			out = append(out, '_')
		}
	}
	return string(out)
}

// Ensure creates the base store directories.
func (s *Store) Ensure() error {
	for _, dir := range []string{s.BlobsDir(), s.SnapshotsDir(), s.ImagesDir(), s.VolumesDir(), s.TmpDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// PutBlob verifies and atomically stores a layer blob under its digest.
func (s *Store) PutBlob(digest string, r io.Reader) (string, error) {
	if err := s.Ensure(); err != nil {
		return "", err
	}
	want := digestHex(digest)
	tmp, err := os.CreateTemp(s.TmpDir(), "blob-*")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	defer os.Remove(name)
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), r); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if want != "" && got != want {
		return "", fmt.Errorf("digest mismatch: got sha256:%s want sha256:%s", got, want)
	}
	dst := filepath.Join(s.BlobsDir(), got)
	if err := os.Rename(name, dst); err != nil {
		if _, statErr := os.Stat(dst); statErr == nil {
			return dst, nil
		}
		return "", err
	}
	return dst, nil
}

// Snapshot returns the extracted rootfs for a manifest digest.
func (s *Store) Snapshot(digest string) string {
	return filepath.Join(s.SnapshotPath(digest), "rootfs")
}

// ContainerMount describes a containers/storage-managed container rootfs.
type ContainerMount struct {
	Driver  string
	Rootfs  string
	LayerID string
}
