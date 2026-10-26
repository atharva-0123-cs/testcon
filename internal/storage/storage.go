package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/atharva/pika/internal/archive"
)

// Store owns Pika's persistent image layers, snapshots, and container writes.
type Store struct {
	Root string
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
func New(root string) *Store { return &Store{Root: root} }

func (s *Store) BlobsDir() string      { return filepath.Join(s.Root, "blobs", "sha256") }
func (s *Store) SnapshotsDir() string  { return filepath.Join(s.Root, "snapshots", "sha256") }
func (s *Store) ImagesDir() string     { return filepath.Join(s.Root, "images") }
func (s *Store) ContainersDir() string { return filepath.Join(s.Root, "containers") }
func (s *Store) VolumesDir() string    { return filepath.Join(s.Root, "volumes") }
func (s *Store) TmpDir() string        { return filepath.Join(s.Root, "tmp") }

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

func (s *Store) ContainerDir(id string) string {
	return filepath.Join(s.ContainersDir(), id)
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
	for _, dir := range []string{s.BlobsDir(), s.SnapshotsDir(), s.ImagesDir(), s.ContainersDir(), s.VolumesDir(), s.TmpDir()} {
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

// BuildSnapshot extracts layers into a content-addressed image snapshot. The
// layers are applied in order, so OCI whiteouts remove lower-layer content.
func (s *Store) BuildSnapshot(manifestDigest string, layerDigests []string, meta []byte) (string, error) {
	if err := s.Ensure(); err != nil {
		return "", err
	}
	final := s.SnapshotPath(manifestDigest)
	if st, err := os.Stat(filepath.Join(final, "rootfs")); err == nil && st.IsDir() {
		return filepath.Join(final, "rootfs"), nil
	}
	tmp, err := os.MkdirTemp(s.TmpDir(), "snapshot-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	rootfs := filepath.Join(tmp, "rootfs")
	if err := os.MkdirAll(rootfs, 0o755); err != nil {
		return "", err
	}
	for i, digest := range layerDigests {
		path := s.BlobPath(digest)
		rc, err := archive.OpenLayer(path)
		if err != nil {
			return "", fmt.Errorf("open layer %d: %w", i+1, err)
		}
		err = archive.ApplyTar(rootfs, rc)
		rc.Close()
		if err != nil {
			return "", fmt.Errorf("apply layer %d: %w", i+1, err)
		}
	}
	if len(meta) > 0 {
		if err := os.WriteFile(filepath.Join(tmp, "meta.json"), meta, 0o644); err != nil {
			return "", err
		}
	}
	_ = os.RemoveAll(final)
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, final); err != nil {
		return "", err
	}
	return filepath.Join(final, "rootfs"), nil
}

// PrepareOptions controls how a container rootfs is prepared.
type PrepareOptions struct {
	// ForceCopy uses a private rootfs copy instead of overlay/fuse. Rootless
	// containers that run as a non-root user need this when fuse-overlayfs
	// cannot be accessed from the subordinate UID range.
	ForceCopy bool
}

// Mount describes a prepared container rootfs.
type Mount struct {
	Driver   string
	Lower    []string
	Upper    string
	Work     string
	Merged   string
	MountPID int
}

// PrepareContainer creates the writable storage layout for a container and
// mounts lowers as an overlay when possible. It falls back to a private copy
// when neither kernel overlay nor fuse-overlayfs is available, or when
// PrepareOptions.ForceCopy is set.
func (s *Store) PrepareContainer(id string, lowers []string, opts PrepareOptions) (*Mount, error) {
	if err := s.Ensure(); err != nil {
		return nil, err
	}
	dir := s.ContainerDir(id)
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	m := &Mount{
		Lower:  append([]string{}, lowers...),
		Upper:  filepath.Join(dir, "upper"),
		Work:   filepath.Join(dir, "work"),
		Merged: filepath.Join(dir, "merged"),
	}
	for _, d := range []string{m.Upper, m.Work, m.Merged} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	if len(lowers) == 0 || opts.ForceCopy {
		if len(lowers) > 0 {
			if err := archive.CopyTree(lowers[0], m.Merged); err != nil {
				return nil, err
			}
		}
		m.Driver = "copy"
		ok = true
		return m, nil
	}

	if os.Geteuid() == 0 {
		if err := mountOverlay(m); err == nil {
			m.Driver = "overlay"
			ok = true
			return m, nil
		}
	}
	if bin, err := exec.LookPath("fuse-overlayfs"); err == nil {
		if err := mountFuse(bin, m); err == nil {
			m.Driver = "fuse-overlayfs"
			ok = true
			return m, nil
		}
	}

	// Last resort for systems without overlay support. The copy is private to
	// the container, so image data is never modified.
	if err := archive.CopyTree(lowers[0], m.Merged); err != nil {
		return nil, err
	}
	m.Driver = "copy"
	ok = true
	return m, nil
}

// Unmount releases a container rootfs mount.
func (s *Store) Unmount(m *Mount) error {
	if m == nil || m.Merged == "" {
		return nil
	}
	if !mounted(m.Merged) {
		if m.Driver == "fuse-overlayfs" && m.MountPID > 0 {
			_ = syscall.Kill(-m.MountPID, syscall.SIGTERM)
			_ = syscall.Kill(m.MountPID, syscall.SIGTERM)
		}
		return nil
	}
	var err error
	switch m.Driver {
	case "overlay":
		err = unix.Unmount(m.Merged, unix.MNT_DETACH)
	case "fuse-overlayfs":
		err = fuseUnmount(m.Merged)
		if m.MountPID > 0 {
			_ = syscall.Kill(-m.MountPID, syscall.SIGTERM)
			_ = syscall.Kill(m.MountPID, syscall.SIGTERM)
		}
	case "copy":
		err = nil
	}
	return err
}

// RemoveContainer unmounts and deletes a container's persistent storage.
func (s *Store) RemoveContainer(id string, m *Mount) error {
	if err := s.Unmount(m); err != nil && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.ENOENT) {
		return err
	}
	dir := s.ContainerDir(id)
	if dir == s.Root || !strings.HasPrefix(dir, s.Root+string(filepath.Separator)) {
		return fmt.Errorf("refusing to remove unsafe storage path %q", dir)
	}
	var err error
	for i := 0; i < 5; i++ {
		if err = os.RemoveAll(dir); err == nil || os.IsNotExist(err) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

func mountOverlay(m *Mount) error {
	data := "lowerdir=" + strings.Join(m.Lower, ":") + ",upperdir=" + m.Upper + ",workdir=" + m.Work
	if err := unix.Mount("overlay", m.Merged, "overlay", 0, data); err != nil {
		return err
	}
	return nil
}

func mountFuse(bin string, m *Mount) error {
	opts := "lowerdir=" + strings.Join(m.Lower, ":") + ",upperdir=" + m.Upper + ",workdir=" + m.Work
	cmd := exec.Command(bin, "-o", opts, m.Merged)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(5 * time.Second)
	var exitErr error
	for time.Now().Before(deadline) {
		if mounted(m.Merged) {
			m.MountPID = cmd.Process.Pid
			return nil
		}
		select {
		case exitErr = <-done:
			done = nil
		case <-time.After(50 * time.Millisecond):
		}
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if done != nil {
		<-done
	}
	if exitErr != nil {
		return fmt.Errorf("fuse-overlayfs exited: %w", exitErr)
	}
	return errors.New("fuse-overlayfs did not mount in time")
}

func fuseUnmount(target string) error {
	for _, name := range []string{"fusermount3", "fusermount"} {
		if bin, err := exec.LookPath(name); err == nil {
			cmd := exec.Command(bin, "-u", target)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("%s -u: %v: %s", name, err, strings.TrimSpace(string(out)))
			}
			return nil
		}
	}
	return unix.Unmount(target, unix.MNT_DETACH)
}

func mounted(path string) bool {
	var st, parent unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return false
	}
	if err := unix.Stat(filepath.Dir(path), &parent); err != nil {
		return false
	}
	return st.Dev != parent.Dev
}

// MountFromState rebuilds a Mount record for cleanup.
func MountFromState(driver string, lowers []string, upper, work, merged string, pid int) *Mount {
	return &Mount{
		Driver:   driver,
		Lower:    lowers,
		Upper:    upper,
		Work:     work,
		Merged:   merged,
		MountPID: pid,
	}
}

// ParseMountPID parses a stored mount PID.
func ParseMountPID(s string) int {
	pid, _ := strconv.Atoi(strings.TrimSpace(s))
	return pid
}
