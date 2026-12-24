package engine

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
)

// Restore ceiling, separate from max_app_size_gb (that setting is allowed up to 10000 GiB).
// writeArchive applies the same ceiling, so a backup this app creates still restores.
const extractMaxBytes = int64(16) << 40 // 16 TiB

var extractMaxEntries = 5_000_000 // lowered in tests

func checkExtractBudget(entries *int, used *int64, size int64) error {
	if *entries >= extractMaxEntries {
		return errors.New("archive exceeds entry limit")
	}
	if size < 0 || size > extractMaxBytes || *used > extractMaxBytes-size {
		return errors.New("archive exceeds restore size limit")
	}
	*entries++
	*used += size
	return nil
}

// ---- extracting ----

type dirMeta struct {
	path  string
	mode  fs.FileMode
	mtime time.Time
}

// extract unpacks a tar stream into dest (an empty folder). Same safety as tarfile's "data" filter for
// paths: no absolute names, no "..", nothing written through a symlink, hard links only to files inside
// dest. Unlike that filter, symlinks may point anywhere (they are the app's own links) and owner / mode /
// times are kept, so the app gets its files back as they were. Devices / FIFOs are skipped.
//
// Writes go through os.Root, so a symlink extracted earlier cannot create a directory outside dest
// (os.MkdirAll would follow that link before any later check).
func extract(r io.Reader, dest string, check func() error) error {
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	asRoot := os.Geteuid() == 0
	var dirs []dirMeta
	tr := tar.NewReader(r)
	var entries int
	var used int64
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
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
			if clean == "." {
				continue
			}
			return fmt.Errorf("unsafe name in archive: %q", h.Name)
		}
		if err := checkExtractBudget(&entries, &used, h.Size); err != nil {
			return err
		}
		parent := path.Dir(clean)
		if parent != "." {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return err
			}
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if fi, err := root.Lstat(clean); err == nil && !fi.IsDir() {
				_ = root.Remove(clean)
			}
			if err := root.MkdirAll(clean, 0o700); err != nil {
				return err
			}
			dirs = append(dirs, dirMeta{clean, fs.FileMode(h.Mode), h.ModTime})
			if asRoot {
				_ = root.Lchown(clean, h.Uid, h.Gid)
			}
			continue
		case tar.TypeReg: // archive/tar reports old "regular file" headers (TypeRegA) as TypeReg
			removeLeafRoot(root, clean)
			// OpenFile rejects permission bits outside 0o777, so create 0600 and Chmod after.
			f, err := root.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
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
			removeLeafRoot(root, clean)
			// The link text may point outside dest. Later writes through it must fail.
			if err := root.Symlink(h.Linkname, clean); err != nil {
				return err
			}
			if asRoot {
				_ = root.Lchown(clean, h.Uid, h.Gid)
			}
			continue
		case tar.TypeLink:
			lc := path.Clean(strings.TrimLeft(h.Linkname, "/"))
			if lc == "." || lc == ".." || strings.HasPrefix(lc, "../") || path.IsAbs(lc) {
				return fmt.Errorf("unsafe hard link in archive: %q", h.Linkname)
			}
			if _, err := root.Lstat(lc); err != nil {
				return fmt.Errorf("unsafe hard link in archive: %q", h.Linkname)
			}
			removeLeafRoot(root, clean)
			if err := root.Link(lc, clean); err != nil {
				return fmt.Errorf("unsafe hard link in archive: %q", h.Linkname)
			}
			continue
		default:
			continue // devices, FIFOs, unknown types
		}
		if asRoot {
			_ = root.Lchown(clean, h.Uid, h.Gid)
		}
		_ = root.Chmod(clean, unixMode(h.Mode))
		_ = root.Chtimes(clean, h.ModTime, h.ModTime)
	}
	// folders last, deepest first: a read-only folder must not block its own content
	for i := len(dirs) - 1; i >= 0; i-- {
		d := dirs[i]
		_ = root.Chmod(d.path, unixMode(int64(d.mode)))
		_ = root.Chtimes(d.path, d.mtime, d.mtime)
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

// removeLeafRoot removes a file or link that is in the way (never follows it). Folders stay.
func removeLeafRoot(root *os.Root, name string) {
	if fi, err := root.Lstat(name); err == nil && !fi.IsDir() {
		_ = root.Remove(name)
	}
}
