package image

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/atharva/pika/internal/storage"
)

// Meta is stored next to an extracted image rootfs.
type Meta struct {
	Ref          string            `json:"ref"`
	Digest       string            `json:"digest"`
	Rootfs       string            `json:"rootfs"`
	Snapshot     string            `json:"snapshot,omitempty"`
	Layers       []string          `json:"layers,omitempty"`
	Cmd          []string          `json:"cmd,omitempty"`
	Entrypoint   []string          `json:"entrypoint,omitempty"`
	Env          []string          `json:"env,omitempty"`
	WorkingDir   string            `json:"workingDir,omitempty"`
	User         string            `json:"user,omitempty"`
	Architecture string            `json:"architecture,omitempty"`
	OS           string            `json:"os,omitempty"`
	Created      time.Time         `json:"created,omitempty"`
	Size         int64             `json:"size,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
}

type descriptor struct {
	MediaType string    `json:"mediaType"`
	Digest    string    `json:"digest"`
	Size      int64     `json:"size"`
	Platform  *platform `json:"platform,omitempty"`
}

type platform struct {
	Architecture string `json:"architecture"`
	OS           string `json:"os"`
}

type indexManifest struct {
	Manifests []descriptor `json:"manifests"`
}

type imageManifest struct {
	Config descriptor   `json:"config"`
	Layers []descriptor `json:"layers"`
}

type imageConfig struct {
	Architecture string `json:"architecture"`
	OS           string `json:"os"`
	Created      string `json:"created"`
	Config       struct {
		Env        []string          `json:"Env"`
		Cmd        []string          `json:"Cmd"`
		Entrypoint []string          `json:"Entrypoint"`
		WorkingDir string            `json:"WorkingDir"`
		User       string            `json:"User"`
		Labels     map[string]string `json:"Labels"`
	} `json:"config"`
}

const (
	mtOCIIndex    = "application/vnd.oci.image.index.v1+json"
	mtDockerIndex = "application/vnd.docker.distribution.manifest.list.v2+json"
	mtOCIManifest = "application/vnd.oci.image.manifest.v1+json"
	mtDockerMan   = "application/vnd.docker.distribution.manifest.v2+json"
)

// Pull downloads an OCI/Docker image into the content-addressed layer store and
// builds a shared image snapshot. It reuses an existing image unless force is set.
func Pull(ref string, force bool, out io.Writer) (*Meta, error) {
	if !force {
		if m, err := findImage(ref); err == nil {
			return m, nil
		}
	}
	reg, repo, tag, err := parseRef(ref)
	if err != nil {
		return nil, err
	}
	if out != nil {
		fmt.Fprintf(out, "Pulling %s...\n", ref)
	}
	c := &client{http: &http.Client{}, registry: reg, repo: repo}
	manifestDigest := ""
	if strings.HasPrefix(tag, "sha256:") {
		manifestDigest = tag
	}
	desc, err := c.resolveManifest(tag, manifestDigest)
	if err != nil {
		return nil, err
	}
	if manifestDigest == "" {
		manifestDigest = desc.Digest
	}
	rawManifest, err := c.getBytes("/v2/" + repo + "/manifests/" + desc.Digest)
	if err != nil {
		return nil, err
	}
	var man imageManifest
	if err := json.Unmarshal(rawManifest, &man); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	rawConfig, err := c.getBytes("/v2/" + repo + "/blobs/" + man.Config.Digest)
	if err != nil {
		return nil, err
	}
	if err := verifyDigest(rawConfig, man.Config.Digest); err != nil {
		return nil, err
	}
	var ic imageConfig
	if err := json.Unmarshal(rawConfig, &ic); err != nil {
		return nil, fmt.Errorf("parse image config: %w", err)
	}

	store := storage.New(storage.DefaultRoot())
	if err := store.Ensure(); err != nil {
		return nil, err
	}
	layerDigests := make([]string, 0, len(man.Layers))
	for i, layer := range man.Layers {
		if out != nil {
			fmt.Fprintf(out, "  layer %d/%d %s\n", i+1, len(man.Layers), short(layer.Digest))
		}
		if st, err := os.Stat(store.BlobPath(layer.Digest)); err == nil && st.Size() == layer.Size {
			layerDigests = append(layerDigests, layer.Digest)
			continue
		}
		lf, err := os.CreateTemp(store.TmpDir(), "layer-*")
		if err != nil {
			return nil, err
		}
		name := lf.Name()
		h := sha256.New()
		if err := c.getTo("/v2/"+repo+"/blobs/"+layer.Digest, io.MultiWriter(lf, h)); err != nil {
			lf.Close()
			os.Remove(name)
			return nil, err
		}
		if err := lf.Close(); err != nil {
			os.Remove(name)
			return nil, err
		}
		sum := "sha256:" + hex.EncodeToString(h.Sum(nil))
		if sum != layer.Digest {
			os.Remove(name)
			return nil, fmt.Errorf("layer digest mismatch: got %s want %s", sum, layer.Digest)
		}
		if err := os.MkdirAll(store.BlobsDir(), 0o755); err != nil {
			os.Remove(name)
			return nil, err
		}
		if err := os.Rename(name, store.BlobPath(layer.Digest)); err != nil {
			os.Remove(name)
			return nil, err
		}
		layerDigests = append(layerDigests, layer.Digest)
	}

	m := &Meta{
		Ref:          ref,
		Digest:       manifestDigest,
		Layers:       layerDigests,
		Cmd:          ic.Config.Cmd,
		Entrypoint:   ic.Config.Entrypoint,
		Env:          ic.Config.Env,
		WorkingDir:   ic.Config.WorkingDir,
		User:         ic.Config.User,
		Architecture: ic.Architecture,
		OS:           ic.OS,
		Labels:       ic.Config.Labels,
	}
	for _, layer := range man.Layers {
		m.Size += layer.Size
	}
	if created, err := time.Parse(time.RFC3339Nano, ic.Created); err == nil {
		m.Created = created
	}
	configMeta, _ := json.Marshal(m)
	rootfs, err := store.BuildSnapshot(manifestDigest, layerDigests, configMeta)
	if err != nil {
		return nil, err
	}
	m.Rootfs = rootfs
	m.Snapshot = ""

	if err := writeImageMeta(store, m); err != nil {
		return nil, err
	}
	if out != nil {
		fmt.Fprintf(out, "Image %s ready (digest %s)\n", ref, short(manifestDigest))
	}
	return m, nil
}

// Import creates an image from a rootfs tarball.
func Import(tarPath, name string, out io.Writer) (*Meta, error) {
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(tarPath), filepath.Ext(tarPath))
	}
	ref := "localhost/import/" + name
	f, err := os.Open(tarPath)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	digest := "sha256:" + hex.EncodeToString(h.Sum(nil))
	store := storage.New(storage.DefaultRoot())
	if _, err := store.PutBlob(digest, f); err != nil {
		f.Close()
		return nil, err
	}
	f.Close()

	info, _ := f.Stat()
	var size int64
	if info != nil {
		size = info.Size()
	}
	m := &Meta{Ref: ref, Digest: digest, Layers: []string{digest}, Cmd: []string{"/bin/sh"}, Created: time.Now(), Size: size, OS: runtime.GOOS, Architecture: runtime.GOARCH}
	metaJSON, _ := json.Marshal(m)
	rootfs, err := store.BuildSnapshot(digest, []string{digest}, metaJSON)
	if err != nil {
		return nil, err
	}
	m.Rootfs = rootfs
	m.Snapshot = ""
	if err := writeImageMeta(store, m); err != nil {
		return nil, err
	}
	if out != nil {
		fmt.Fprintf(out, "Imported %s as %s\n", tarPath, ref)
	}
	return m, nil
}

func findImage(ref string) (*Meta, error) {
	store := storage.New(storage.DefaultRoot())
	m, err := loadMeta(store.ImageDir(ref))
	if err != nil {
		return nil, err
	}
	if err := ensureImage(store, m); err != nil {
		return nil, err
	}
	enrichMeta(store, m)
	return m, nil
}

// ensureImage makes sure an image is present in containers/storage and points
// m.Rootfs at its mounted rootfs. Images created by older Pika versions are
// imported from their layer blobs, falling back to their extracted snapshot.
func ensureImage(store *storage.Store, m *Meta) error {
	if m.Digest == "" {
		return fmt.Errorf("image %q has no digest", m.Ref)
	}
	if rootfs, err := store.ImageRootfs(m.Digest); err == nil {
		m.Rootfs = rootfs
		return nil
	}
	metaJSON, _ := json.Marshal(m)
	if rootfs, err := store.BuildSnapshot(m.Digest, m.Layers, metaJSON); err == nil {
		m.Rootfs = rootfs
		return nil
	}
	if m.Rootfs != "" {
		if st, err := os.Stat(m.Rootfs); err == nil && st.IsDir() {
			if rootfs, err := store.BuildSnapshotFromDir(m.Digest, m.Ref, metaJSON, m.Rootfs); err == nil {
				m.Rootfs = rootfs
				return nil
			}
		}
	}
	return fmt.Errorf("image %q rootfs is unavailable", m.Ref)
}

func enrichMeta(store *storage.Store, m *Meta) {
	if m.Architecture == "" {
		m.Architecture = runtime.GOARCH
	}
	if m.OS == "" {
		m.OS = runtime.GOOS
	}
	if m.Size == 0 {
		for _, layer := range m.Layers {
			if st, err := os.Stat(store.BlobPath(layer)); err == nil {
				m.Size += st.Size()
			}
		}
	}
	if m.Created.IsZero() && m.Snapshot != "" {
		if st, err := os.Stat(m.Snapshot); err == nil {
			m.Created = st.ModTime()
		}
	}
}

// Get returns metadata for an already extracted image.
func Get(ref string) (*Meta, error) {
	return findImage(ref)
}

// ErrNotFound reports that no image matches a reference or ID.
var ErrNotFound = errors.New("no such image")

// IsID reports whether ref looks like a full or truncated image digest.
func IsID(ref string) bool {
	ref = strings.TrimPrefix(strings.TrimSpace(ref), "sha256:")
	if ref == "" {
		return false
	}
	for _, r := range ref {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

// Resolve finds an image by reference, full digest, or digest prefix.
func Resolve(ref string) (*Meta, error) {
	if m, err := findImage(ref); err == nil {
		return m, nil
	}
	prefix := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ref), "sha256:"))
	if !IsID(prefix) {
		return nil, fmt.Errorf("%w %q", ErrNotFound, ref)
	}
	list, err := List()
	if err != nil {
		return nil, err
	}
	var matches []*Meta
	for _, m := range list {
		digest := strings.TrimPrefix(m.Digest, "sha256:")
		if strings.HasPrefix(digest, prefix) {
			matches = append(matches, m)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("%w %q", ErrNotFound, ref)
	case 1:
		store := storage.New(storage.DefaultRoot())
		if err := ensureImage(store, matches[0]); err != nil {
			return nil, err
		}
		return matches[0], nil
	default:
		return nil, fmt.Errorf("image ID prefix %q is ambiguous", ref)
	}
}

// List returns all images sorted by reference.
func List() ([]*Meta, error) {
	var out []*Meta
	seen := map[string]bool{}
	store := storage.New(storage.DefaultRoot())
	entries, err := os.ReadDir(store.ImagesDir())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		m, err := loadMeta(filepath.Join(store.ImagesDir(), e.Name()))
		if err != nil {
			continue
		}
		enrichMeta(store, m)
		seen[m.Ref] = true
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ref < out[j].Ref })
	return out, nil
}

// Remove deletes an image reference and its containers/storage image when no
// other reference uses the same manifest.
func Remove(ref string) error {
	store := storage.New(storage.DefaultRoot())
	dir := store.ImageDir(ref)
	m, err := loadMeta(dir)
	if err != nil {
		return fmt.Errorf("no such image %q", ref)
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	others, err := List()
	if err != nil {
		return err
	}
	for _, other := range others {
		if other.Digest == m.Digest {
			return nil
		}
	}
	return store.RemoveImage(m.Digest)
}

// Prune removes snapshots and blobs that are no longer referenced by an image.
func Prune() error {
	store := storage.New(storage.DefaultRoot())
	metas, err := List()
	if err != nil {
		return err
	}
	usedSnap := map[string]bool{}
	usedBlobs := map[string]bool{}
	usedImages := map[string]bool{}
	for _, m := range metas {
		if m.Snapshot != "" {
			usedSnap[filepath.Base(m.Snapshot)] = true
		}
		for _, layer := range m.Layers {
			usedBlobs[strings.TrimPrefix(layer, "sha256:")] = true
		}
		if m.Digest != "" {
			usedImages[strings.TrimPrefix(m.Digest, "sha256:")] = true
		}
	}
	if err := store.PruneImages(usedImages); err != nil {
		return err
	}
	entries, err := os.ReadDir(store.SnapshotsDir())
	if err == nil {
		for _, e := range entries {
			if e.IsDir() && !usedSnap[e.Name()] {
				if err := os.RemoveAll(filepath.Join(store.SnapshotsDir(), e.Name())); err != nil {
					return err
				}
			}
		}
	}
	entries, err = os.ReadDir(store.BlobsDir())
	if err == nil {
		for _, e := range entries {
			if !e.IsDir() && !usedBlobs[e.Name()] {
				if err := os.Remove(filepath.Join(store.BlobsDir(), e.Name())); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func writeImageMeta(store *storage.Store, m *Meta) error {
	dir := store.ImageDir(m.Ref)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".meta-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	_ = os.Chmod(name, 0o644)
	return os.Rename(name, filepath.Join(dir, "meta.json"))
}

func loadMeta(dir string) (*Meta, error) {
	data, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil, err
	}
	var m Meta
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m.Rootfs == "" {
		m.Rootfs = "rootfs"
	}
	if !filepath.IsAbs(m.Rootfs) {
		m.Rootfs = filepath.Join(dir, m.Rootfs)
	}
	return &m, nil
}

type client struct {
	http     *http.Client
	registry string
	repo     string
	token    string
}

func (c *client) url(path string) string {
	return "https://" + c.registry + path
}

func (c *client) do(path string, accept string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, c.url(path), nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return resp, nil
	}
	challenge := resp.Header.Get("WWW-Authenticate")
	resp.Body.Close()
	realm, service, scope, err := parseChallenge(challenge)
	if err != nil {
		return nil, err
	}
	if scope == "" {
		scope = "repository:" + c.repo + ":pull"
	}
	q := url.Values{}
	if service != "" {
		q.Set("service", service)
	}
	if scope != "" {
		q.Set("scope", scope)
	}
	req2, err := http.NewRequest(http.MethodGet, realm+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp2, err := c.http.Do(req2)
	if err != nil {
		return nil, err
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token request failed: %s", resp2.Status)
	}
	var tok struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&tok); err != nil {
		return nil, err
	}
	c.token = tok.Token
	if c.token == "" {
		c.token = tok.AccessToken
	}
	return c.do(path, accept)
}

func (c *client) resolveManifest(tag, digest string) (*descriptor, error) {
	ref := tag
	if digest != "" {
		ref = digest
	}
	accept := strings.Join([]string{mtOCIIndex, mtDockerIndex, mtOCIManifest, mtDockerMan}, ", ")
	resp, err := c.do("/v2/"+c.repo+"/manifests/"+ref, accept)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("fetch manifest: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	mediaType := resp.Header.Get("Content-Type")
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	d := descriptor{MediaType: mediaType, Digest: digest}
	if d.Digest == "" {
		d.Digest = resp.Header.Get("Docker-Content-Digest")
	}
	if mediaType == mtOCIIndex || mediaType == mtDockerIndex {
		var idx indexManifest
		if err := json.Unmarshal(body, &idx); err != nil {
			return nil, err
		}
		for _, m := range idx.Manifests {
			if m.Platform == nil {
				continue
			}
			if m.Platform.OS == "linux" && m.Platform.Architecture == runtime.GOARCH {
				return &m, nil
			}
		}
		return nil, fmt.Errorf("image has no linux/%s manifest", runtime.GOARCH)
	}
	if d.Digest == "" {
		return nil, fmt.Errorf("registry did not return a manifest digest")
	}
	return &d, nil
}

func (c *client) getBytes(path string) ([]byte, error) {
	var buf strings.Builder
	if err := c.getTo(path, &buf); err != nil {
		return nil, err
	}
	return []byte(buf.String()), nil
}

func (c *client) getTo(path string, w io.Writer) error {
	resp, err := c.do(path, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("GET %s: %s: %s", path, resp.Status, strings.TrimSpace(string(body)))
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

func verifyDigest(data []byte, want string) error {
	sum := sha256.Sum256(data)
	got := "sha256:" + hex.EncodeToString(sum[:])
	if got != want {
		return fmt.Errorf("digest mismatch: got %s want %s", got, want)
	}
	return nil
}

func parseChallenge(h string) (realm, service, scope string, err error) {
	h = strings.TrimSpace(h)
	if !strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return "", "", "", fmt.Errorf("unsupported auth challenge %q", h)
	}
	h = strings.TrimSpace(h[len("bearer "):])
	for _, part := range splitChallenge(h) {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.TrimSpace(kv[0])
		v := strings.Trim(strings.TrimSpace(kv[1]), `"`)
		switch k {
		case "realm":
			realm = v
		case "service":
			service = v
		case "scope":
			scope = v
		}
	}
	if realm == "" {
		return "", "", "", fmt.Errorf("auth challenge has no realm")
	}
	return realm, service, scope, nil
}

func splitChallenge(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for _, r := range s {
		switch r {
		case '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case ',':
			if inQuote {
				cur.WriteRune(r)
			} else {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func parseRef(ref string) (registry, repo, tag string, err error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", "", fmt.Errorf("empty image reference")
	}
	ref = strings.TrimPrefix(ref, "docker://")
	ref = strings.TrimPrefix(ref, "oci://")
	tag = "latest"
	if i := strings.LastIndex(ref, "@"); i >= 0 {
		tag = ref[i+1:]
		ref = ref[:i]
	} else if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		tag = ref[i+1:]
		ref = ref[:i]
	}
	registry = "registry-1.docker.io"
	repo = ref
	if i := strings.Index(ref, "/"); i > 0 {
		first := ref[:i]
		if strings.ContainsAny(first, ".:") || first == "localhost" {
			registry = first
			repo = ref[i+1:]
		}
	}
	if registry == "docker.io" || registry == "index.docker.io" {
		registry = "registry-1.docker.io"
	}
	if registry == "registry-1.docker.io" && !strings.Contains(repo, "/") {
		repo = "library/" + repo
	}
	if repo == "" {
		return "", "", "", fmt.Errorf("invalid image reference %q", ref)
	}
	return registry, repo, tag, nil
}

func short(digest string) string {
	if len(digest) > 19 {
		return digest[:19]
	}
	return digest
}
