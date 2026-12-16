package engine

import (
	"archive/tar"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// ---- extracting ----

// within reports whether p is dest or inside it.
func within(p, dest string) bool { return p == dest || strings.HasPrefix(p, dest+"/") }

type dirMeta struct {
	path  string
	mode  fs.FileMode
	mtime time.Time
}

// extract unpacks a tar stream into dest (an empty folder). Same safety as tarfile's "data" filter for
// paths: no absolute names, no "..", nothing written through a symlink, hard links only to files inside
// dest. Unlike that filter, symlinks may point anywhere (they are the app's own links) and owner / mode /
// times are kept, so the app gets its files back as they were. Devices / FIFOs are skipped.
func extract(r io.Reader, dest string, check func() error) error {
	dest, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	root := os.Geteuid() == 0
	var dirs []dirMeta
	tr := tar.NewReader(r)
	for n := 0; ; n++ {
		if n%64 == 0 {
			if err := check(); err != nil {
				return err
			}
		}
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimLeft(h.Name, "/")
		clean := path.Clean(name)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			if clean == "." {
				continue
			}
			return fmt.Errorf("unsafe name in archive: %q", h.Name)
		}
		target := filepath.Join(dest, filepath.FromSlash(clean))
		parent := filepath.Dir(target)
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
		// the folders above must not lead outside dest (a link extracted earlier)
		if rp, err := filepath.EvalSymlinks(parent); err != nil || !within(rp, dest) {
			return fmt.Errorf("unsafe path in archive (through a link): %q", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if fi, err := os.Lstat(target); err == nil && !fi.IsDir() {
				os.Remove(target)
			}
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
			dirs = append(dirs, dirMeta{target, fs.FileMode(h.Mode), h.ModTime})
			if root {
				_ = os.Lchown(target, h.Uid, h.Gid)
			}
			continue
		case tar.TypeReg: // archive/tar reports old "regular file" headers (TypeRegA) as TypeReg
			removeLeaf(target)
			f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, tr)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		case tar.TypeSymlink:
			removeLeaf(target)
			if err := os.Symlink(h.Linkname, target); err != nil {
				return err
			}
			if root {
				_ = os.Lchown(target, h.Uid, h.Gid)
			}
			continue
		case tar.TypeLink:
			lc := path.Clean(strings.TrimLeft(h.Linkname, "/"))
			if lc == "." || lc == ".." || strings.HasPrefix(lc, "../") {
				return fmt.Errorf("unsafe hard link in archive: %q", h.Linkname)
			}
			src := filepath.Join(dest, filepath.FromSlash(lc))
			if rp, err := filepath.EvalSymlinks(src); err != nil || !within(rp, dest) {
				return fmt.Errorf("unsafe hard link in archive: %q", h.Linkname)
			}
			removeLeaf(target)
			if err := os.Link(src, target); err != nil {
				return err
			}
			continue
		default:
			continue // devices, FIFOs, unknown types
		}
		if root {
			_ = os.Lchown(target, h.Uid, h.Gid)
		}
		_ = os.Chmod(target, unixMode(h.Mode))
		_ = os.Chtimes(target, h.ModTime, h.ModTime)
	}
	// folders last, deepest first: a read-only folder must not block its own content
	for i := len(dirs) - 1; i >= 0; i-- {
		d := dirs[i]
		_ = os.Chmod(d.path, unixMode(int64(d.mode)))
		_ = os.Chtimes(d.path, d.mtime, d.mtime)
	}
	return nil
}

// unixMode converts tar mode bits (incl. setuid / setgid / sticky) to an os.FileMode.
func unixMode(m int64) fs.FileMode {
	out := fs.FileMode(m) & fs.ModePerm
	if m&0o4000 != 0 {
		out |= fs.ModeSetuid
	}
	if m&0o2000 != 0 {
		out |= fs.ModeSetgid
	}
	if m&0o1000 != 0 {
		out |= fs.ModeSticky
	}
	return out
}

// removeLeaf removes a file or link that is in the way (never follows it). Folders stay.
func removeLeaf(p string) {
	if fi, err := os.Lstat(p); err == nil && !fi.IsDir() {
		os.Remove(p)
	}
}
