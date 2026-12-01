package archive

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// ApplyTar extracts a tar stream into root. OCI whiteout entries are honored.
func ApplyTar(root string, r io.Reader) error {
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		if err := applyEntry(root, hdr, tr); err != nil {
			return err
		}
	}
}

// OpenLayer opens a layer file, transparently decompressing gzip.
func OpenLayer(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	var magic [2]byte
	n, _ := io.ReadFull(f, magic[:])
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	if n == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(f)
		if err != nil {
			f.Close()
			return nil, err
		}
		return &readCloser{Reader: gz, closers: []io.Closer{gz, f}}, nil
	}
	return f, nil
}

type readCloser struct {
	io.Reader
	closers []io.Closer
}

func (r *readCloser) Close() error {
	var err error
	for _, c := range r.closers {
		if e := c.Close(); e != nil && err == nil {
			err = e
		}
	}
	return err
}

func applyEntry(root string, hdr *tar.Header, r io.Reader) error {
	name := filepath.Clean(hdr.Name)
	if name == "." || name == "/" {
		return nil
	}
	if filepath.IsAbs(name) || strings.HasPrefix(name, ".."+string(filepath.Separator)) || name == ".." {
		return fmt.Errorf("unsafe path in layer: %q", hdr.Name)
	}
	base := filepath.Base(name)
	dir := filepath.Dir(name)

	// OCI whiteouts remove lower-layer content instead of creating files.
	if base == ".wh..wh..opq" {
		target, err := safeJoin(root, dir)
		if err != nil {
			return err
		}
		entries, err := os.ReadDir(target)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(target, e.Name()))
		}
		return nil
	}
	if strings.HasPrefix(base, ".wh.") {
		target, err := safeJoin(root, filepath.Join(dir, strings.TrimPrefix(base, ".wh.")))
		if err != nil {
			return err
		}
		return os.RemoveAll(target)
	}

	target, err := safeJoin(root, name)
	if err != nil {
		return err
	}

	switch hdr.Typeflag {
	case tar.TypeDir:
		if err := os.MkdirAll(target, os.FileMode(hdr.Mode)&0o7777); err != nil {
			return err
		}
	case tar.TypeSymlink:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		_ = os.Remove(target)
		if err := os.Symlink(hdr.Linkname, target); err != nil {
			return err
		}
	case tar.TypeLink:
		linkTarget, err := safeJoin(root, filepath.Clean(hdr.Linkname))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		_ = os.Remove(target)
		if err := os.Link(linkTarget, target); err != nil {
			return err
		}
	case tar.TypeChar, tar.TypeBlock:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		_ = os.Remove(target)
		mode := uint32(hdr.Mode & 0o7777)
		if hdr.Typeflag == tar.TypeChar {
			mode |= unix.S_IFCHR
		} else {
			mode |= unix.S_IFBLK
		}
		dev := unix.Mkdev(uint32(hdr.Devmajor), uint32(hdr.Devminor))
		if err := unix.Mknod(target, mode, int(dev)); err != nil && !errors.Is(err, unix.EPERM) {
			return err
		}
	case tar.TypeFifo:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		_ = os.Remove(target)
		if err := unix.Mkfifo(target, uint32(hdr.Mode&0o7777)); err != nil && !errors.Is(err, unix.EPERM) {
			return err
		}
	case tar.TypeReg, tar.TypeRegA:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o7777)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, r); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	default:
		return nil
	}

	mode := os.FileMode(hdr.Mode) & 0o7777
	if hdr.Typeflag != tar.TypeSymlink {
		_ = os.Chmod(target, mode)
	}
	if err := os.Lchown(target, hdr.Uid, hdr.Gid); err != nil && !errors.Is(err, unix.EPERM) && !errors.Is(err, os.ErrPermission) {
		return err
	}
	if hdr.Typeflag != tar.TypeSymlink && hdr.Typeflag != tar.TypeLink && !hdr.ModTime.IsZero() {
		_ = os.Chtimes(target, time.Now(), hdr.ModTime)
	}
	return nil
}

func safeJoin(root, name string) (string, error) {
	clean := filepath.Clean("/" + name)
	full := filepath.Join(root, clean)
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes root: %q", name)
	}
	return full, nil
}

// CopyTree copies src to dst, preserving permissions, ownership, symlinks and
// device nodes when permitted. It is used to give each container a private copy
// of a shared image rootfs.
func CopyTree(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			if err := os.MkdirAll(target, info.Mode().Perm()); err != nil {
				return err
			}
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.Symlink(link, target); err != nil && !os.IsExist(err) {
				return err
			}
		case info.Mode().IsRegular():
			if err := copyFile(path, target, info.Mode()); err != nil {
				return err
			}
		case info.Mode()&os.ModeDevice != 0:
			stat, ok := info.Sys().(*unix.Stat_t)
			if !ok {
				return nil
			}
			_ = os.Remove(target)
			if err := unix.Mknod(target, uint32(stat.Mode), int(stat.Rdev)); err != nil && !errors.Is(err, unix.EPERM) {
				return err
			}
		case info.Mode()&os.ModeNamedPipe != 0:
			_ = os.Remove(target)
			if err := unix.Mkfifo(target, uint32(info.Mode().Perm())); err != nil && !errors.Is(err, unix.EPERM) {
				return err
			}
		default:
			return nil
		}
		if stat, ok := info.Sys().(*unix.Stat_t); ok {
			_ = os.Lchown(target, int(stat.Uid), int(stat.Gid))
		}
		if info.Mode()&os.ModeSymlink == 0 {
			_ = os.Chmod(target, info.Mode().Perm())
			_ = os.Chtimes(target, info.ModTime(), info.ModTime())
		}
		return nil
	})
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
