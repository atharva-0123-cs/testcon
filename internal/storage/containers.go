package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	cstorage "github.com/containers/storage"
	"github.com/containers/storage/pkg/idtools"

	"github.com/atharva/pika/internal/archive"
	"github.com/atharva/pika/internal/idmap"
)

// DefaultRunRoot returns the runtime directory used by containers/storage.
func DefaultRunRoot(root string) string {
	if x := os.Getenv("PIKA_STORAGE_RUN_ROOT"); x != "" {
		return x
	}
	if os.Geteuid() == 0 {
		return "/run/pika/storage"
	}
	if x := os.Getenv("XDG_RUNTIME_DIR"); x != "" {
		return filepath.Join(x, "pika", "storage")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("pika-%d", os.Geteuid()), "storage")
}

func (s *Store) containersStore() (cstorage.Store, error) {
	if s.cs != nil {
		return s.cs, nil
	}
	if err := os.MkdirAll(s.Root, 0o755); err != nil {
		return nil, err
	}
	if s.RunRoot == "" {
		s.RunRoot = DefaultRunRoot(s.Root)
	}
	if err := os.MkdirAll(s.RunRoot, 0o755); err != nil {
		return nil, err
	}
	opts := cstorage.StoreOptions{
		GraphRoot:       s.Root,
		RunRoot:         s.RunRoot,
		GraphDriverName: containerDriver(),
	}
	if os.Geteuid() != 0 {
		opts.UIDMap, opts.GIDMap = rootlessIDMaps()
	}
	store, err := cstorage.GetStore(opts)
	if err != nil && os.Geteuid() == 0 && os.Getenv("PIKA_STORAGE_DRIVER") == "" && opts.GraphDriverName != "vfs" {
		opts.GraphDriverName = "vfs"
		opts.GraphDriverOptions = nil
		store, err = cstorage.GetStore(opts)
	}
	if err != nil {
		return nil, fmt.Errorf("open containers/storage: %w", err)
	}
	s.cs = store
	return store, nil
}

func containerDriver() string {
	if driver := os.Getenv("PIKA_STORAGE_DRIVER"); driver != "" {
		return driver
	}
	if os.Geteuid() == 0 {
		return "overlay"
	}
	// containers/storage's overlay driver mounts a private graph root, which
	// needs CAP_SYS_ADMIN in the current mount namespace. Pika's rootless
	// commands do not run in a user namespace, so use vfs instead.
	return "vfs"
}

// CreateContainer creates and mounts a containers/storage layer for a
// container. Overlay-based stores use the image's top layer as a copy-on-write
// parent. The rootless vfs driver cannot create a parented layer without a
// user namespace, so it gets a private full copy instead.
func (s *Store) CreateContainer(id, imageDigest string, mappedIDs bool) (*ContainerMount, error) {
	if err := s.Ensure(); err != nil {
		return nil, err
	}
	cs, err := s.containersStore()
	if err != nil {
		return nil, err
	}
	imageID := digestHex(imageDigest)
	if imageID == "" {
		return nil, errors.New("container image has no digest")
	}
	img, err := cs.Image(imageID)
	if err != nil {
		return nil, fmt.Errorf("storage image %s: %w", imageID, err)
	}
	if img.TopLayer == "" {
		return nil, errors.New("storage image has no layers")
	}
	_, _ = cs.Unmount(id, true)
	_ = cs.DeleteLayer(id)
	parent := img.TopLayer
	if cs.GraphDriverName() == "vfs" {
		parent = ""
	}
	if _, err := cs.CreateLayer(id, parent, nil, "", true, nil); err != nil {
		return nil, fmt.Errorf("create storage layer: %w", err)
	}
	rootfs, err := cs.Mount(id, "")
	if err != nil {
		_ = cs.DeleteLayer(id)
		return nil, fmt.Errorf("mount storage layer: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_, _ = cs.Unmount(id, true)
			_ = cs.DeleteLayer(id)
		}
	}()
	if err := makeLayerWritable(cs, rootfs); err != nil {
		return nil, err
	}
	if parent == "" {
		imageRootfs, err := s.mountLayer(cs, img.TopLayer)
		if err != nil {
			return nil, err
		}
		if err := archive.CopyTree(imageRootfs, rootfs); err != nil {
			return nil, err
		}
	}
	if mappedIDs && cs.GraphDriverName() == "overlay" {
		// A rootful container with custom UID/GID maps runs its setup inside a
		// user namespace. containers/storage keeps overlay layer directories
		// 0700, which blocks the mapped root from resolving the rootfs path.
		for _, dir := range []string{filepath.Dir(rootfs), filepath.Dir(filepath.Dir(rootfs))} {
			if err := os.Chmod(dir, 0o711); err != nil {
				return nil, fmt.Errorf("make storage path traversable: %w", err)
			}
		}
	}
	ok = true
	return &ContainerMount{Driver: cs.GraphDriverName(), Rootfs: rootfs, LayerID: id}, nil
}

// RemoveContainer unmounts and deletes a containers/storage container layer.
func (s *Store) RemoveContainer(id string) error {
	cs, err := s.containersStore()
	if err != nil {
		return err
	}
	if _, err := cs.Unmount(id, true); err != nil && !errors.Is(err, cstorage.ErrLayerUnknown) {
		return fmt.Errorf("unmount storage container %s: %w", id, err)
	}
	if err := cs.DeleteLayer(id); err != nil && !errors.Is(err, cstorage.ErrLayerUnknown) && !errors.Is(err, cstorage.ErrNotALayer) {
		return fmt.Errorf("delete storage container %s: %w", id, err)
	}
	return nil
}

func rootlessIDMaps() ([]idtools.IDMap, []idtools.IDMap) {
	uid, gid := os.Geteuid(), os.Getegid()
	uidMaps := []idtools.IDMap{{ContainerID: 0, HostID: uid, Size: 1}}
	gidMaps := []idtools.IDMap{{ContainerID: 0, HostID: gid, Size: 1}}
	if ranges, err := idmap.SubRanges("/etc/subuid", uid); err == nil && len(ranges) > 0 {
		uidMaps = append(uidMaps, idtools.IDMap{ContainerID: 1, HostID: int(ranges[0][0]), Size: int(ranges[0][1])})
	}
	if ranges, err := idmap.SubRanges("/etc/subgid", gid); err == nil && len(ranges) > 0 {
		gidMaps = append(gidMaps, idtools.IDMap{ContainerID: 1, HostID: int(ranges[0][0]), Size: int(ranges[0][1])})
	}
	return uidMaps, gidMaps
}

func imageStorageID(digest string, layers []string, meta []byte) string {
	if id := digestHex(digest); id != "" {
		return id
	}
	h := sha256.New()
	for _, layer := range layers {
		fmt.Fprintln(h, layer)
	}
	h.Write(meta)
	return hex.EncodeToString(h.Sum(nil))
}

func imageNames(meta []byte) []string {
	var m struct {
		Ref string `json:"ref"`
	}
	if len(meta) == 0 || json.Unmarshal(meta, &m) != nil || m.Ref == "" {
		return nil
	}
	return []string{m.Ref}
}

// BuildSnapshot stores an image's flattened rootfs in containers/storage and
// returns the mounted rootfs path. It keeps the containers/storage image and
// top layer mounted for use as an overlay lowerdir.
func (s *Store) BuildSnapshot(manifestDigest string, layerDigests []string, meta []byte) (string, error) {
	if err := s.Ensure(); err != nil {
		return "", err
	}
	cs, err := s.containersStore()
	if err != nil {
		return "", err
	}
	imageID := imageStorageID(manifestDigest, layerDigests, meta)
	if img, err := cs.Image(imageID); err == nil {
		return s.mountLayer(cs, img.TopLayer)
	}
	layerID := "pika-" + imageID
	_, _ = cs.Unmount(layerID, true)
	_ = cs.DeleteLayer(layerID)
	if _, err := cs.CreateLayer(layerID, "", nil, "", true, nil); err != nil {
		return "", fmt.Errorf("create storage layer: %w", err)
	}
	mount, err := cs.Mount(layerID, "")
	if err != nil {
		_ = cs.DeleteLayer(layerID)
		return "", fmt.Errorf("mount storage layer: %w", err)
	}
	if err := makeLayerWritable(cs, mount); err != nil {
		_, _ = cs.Unmount(layerID, true)
		_ = cs.DeleteLayer(layerID)
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			_, _ = cs.Unmount(layerID, true)
			_ = cs.DeleteLayer(layerID)
		}
	}()
	for i, digest := range layerDigests {
		path := s.BlobPath(digest)
		rc, err := archive.OpenLayer(path)
		if err != nil {
			return "", fmt.Errorf("open layer %d: %w", i+1, err)
		}
		err = archive.ApplyTar(mount, rc)
		rc.Close()
		if err != nil {
			return "", fmt.Errorf("apply layer %d: %w", i+1, err)
		}
	}
	names := imageNames(meta)
	for _, name := range names {
		if existing, err := cs.Image(name); err == nil && existing.ID != imageID {
			_, _ = cs.Unmount(existing.TopLayer, true)
			_, _ = cs.DeleteImage(existing.ID, true)
		}
	}
	if _, err := cs.CreateImage(imageID, names, layerID, string(meta), nil); err != nil {
		return "", fmt.Errorf("create storage image: %w", err)
	}
	ok = true
	return mount, nil
}

// BuildSnapshotFromDir adopts an already extracted rootfs (legacy Pika
// snapshots) as a containers/storage image.
func (s *Store) BuildSnapshotFromDir(manifestDigest, ref string, meta []byte, rootfs string) (string, error) {
	if err := s.Ensure(); err != nil {
		return "", err
	}
	cs, err := s.containersStore()
	if err != nil {
		return "", err
	}
	imageID := imageStorageID(manifestDigest, nil, meta)
	if img, err := cs.Image(imageID); err == nil {
		return s.mountLayer(cs, img.TopLayer)
	}
	layerID := "pika-" + imageID
	_, _ = cs.Unmount(layerID, true)
	_ = cs.DeleteLayer(layerID)
	if _, err := cs.CreateLayer(layerID, "", nil, "", true, nil); err != nil {
		return "", fmt.Errorf("create storage layer: %w", err)
	}
	mount, err := cs.Mount(layerID, "")
	if err != nil {
		_ = cs.DeleteLayer(layerID)
		return "", fmt.Errorf("mount storage layer: %w", err)
	}
	if err := makeLayerWritable(cs, mount); err != nil {
		_, _ = cs.Unmount(layerID, true)
		_ = cs.DeleteLayer(layerID)
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			_, _ = cs.Unmount(layerID, true)
			_ = cs.DeleteLayer(layerID)
		}
	}()
	if err := archive.CopyTree(rootfs, mount); err != nil {
		return "", err
	}
	names := imageNames(meta)
	if ref != "" {
		names = []string{ref}
	}
	for _, name := range names {
		if existing, err := cs.Image(name); err == nil && existing.ID != imageID {
			_, _ = cs.Unmount(existing.TopLayer, true)
			_, _ = cs.DeleteImage(existing.ID, true)
		}
	}
	if _, err := cs.CreateImage(imageID, names, layerID, string(meta), nil); err != nil {
		return "", fmt.Errorf("create storage image: %w", err)
	}
	ok = true
	return mount, nil
}

func makeLayerWritable(cs cstorage.Store, mount string) error {
	if cs.GraphDriverName() != "vfs" {
		return nil
	}
	// containers/storage's vfs driver creates layer directories mode 0555.
	if err := os.Chmod(mount, 0o755); err != nil {
		return fmt.Errorf("make storage layer writable: %w", err)
	}
	return nil
}

func (s *Store) mountLayer(cs cstorage.Store, layerID string) (string, error) {
	if layerID == "" {
		return "", errors.New("storage image has no layers")
	}
	if mounted, err := cs.Mounted(layerID); err == nil && mounted > 0 {
		if layer, err := cs.Layer(layerID); err == nil && layer.MountPoint != "" {
			return layer.MountPoint, nil
		}
	}
	mount, err := cs.Mount(layerID, "")
	if err != nil {
		return "", fmt.Errorf("mount storage layer %s: %w", layerID, err)
	}
	return mount, nil
}

// ImageRootfs returns the mounted rootfs for an image digest.
func (s *Store) ImageRootfs(digest string) (string, error) {
	cs, err := s.containersStore()
	if err != nil {
		return "", err
	}
	img, err := cs.Image(digestHex(digest))
	if err != nil {
		return "", err
	}
	return s.mountLayer(cs, img.TopLayer)
}

// RemoveImage deletes a containers/storage image and its layer chain.
func (s *Store) RemoveImage(digest string) error {
	cs, err := s.containersStore()
	if err != nil {
		return err
	}
	img, err := cs.Image(digestHex(digest))
	if err != nil {
		return nil
	}
	_, _ = cs.Unmount(img.TopLayer, true)
	_, err = cs.DeleteImage(img.ID, true)
	return err
}

// PruneImages removes images not present in used, keyed by storage image ID.
func (s *Store) PruneImages(used map[string]bool) error {
	cs, err := s.containersStore()
	if err != nil {
		return err
	}
	images, err := cs.Images()
	if err != nil {
		return err
	}
	for _, img := range images {
		if used[img.ID] {
			continue
		}
		_, _ = cs.Unmount(img.TopLayer, true)
		if _, err := cs.DeleteImage(img.ID, true); err != nil {
			return err
		}
	}
	return nil
}
