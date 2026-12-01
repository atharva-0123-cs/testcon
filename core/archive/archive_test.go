package archive

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func makeTar(t *testing.T, entries []tar.Header, contents map[string]string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for i := range entries {
		h := entries[i]
		if data, ok := contents[h.Name]; ok {
			h.Size = int64(len(data))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if data, ok := contents[h.Name]; ok {
			if _, err := tw.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestApplyTarAndWhiteouts(t *testing.T) {
	root := t.TempDir()
	buf := makeTar(t, []tar.Header{
		{Name: "etc", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "etc/keep", Typeflag: tar.TypeReg, Mode: 0o644},
		{Name: "etc/old", Typeflag: tar.TypeReg, Mode: 0o644},
		{Name: "etc/sub", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "etc/sub/gone", Typeflag: tar.TypeReg, Mode: 0o644},
		{Name: "etc/.wh.old", Typeflag: tar.TypeReg, Mode: 0o644},
		{Name: "etc/sub/.wh..wh..opq", Typeflag: tar.TypeReg, Mode: 0o644},
	}, map[string]string{
		"etc/keep":             "keep",
		"etc/old":              "old",
		"etc/sub/gone":         "gone",
		"etc/.wh.old":          "",
		"etc/sub/.wh..wh..opq": "",
	})
	if err := ApplyTar(root, buf); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "etc/keep")); err != nil {
		t.Fatal("etc/keep should exist")
	}
	if _, err := os.Stat(filepath.Join(root, "etc/old")); !os.IsNotExist(err) {
		t.Fatal("etc/old should have been whited out")
	}
	if _, err := os.Stat(filepath.Join(root, "etc/sub/gone")); !os.IsNotExist(err) {
		t.Fatal("etc/sub/gone should have been cleared by opaque whiteout")
	}
}

func TestSafeJoin(t *testing.T) {
	root := t.TempDir()
	escaped, err := safeJoin(root, "../../etc/passwd")
	if err != nil {
		t.Fatal(err)
	}
	if escaped != filepath.Join(root, "etc/passwd") {
		t.Fatalf("traversal was not contained: %q", escaped)
	}
	got, err := safeJoin(root, "/etc/passwd")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(root, "etc/passwd") {
		t.Fatalf("got %q", got)
	}
}
