package engine

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// placeMount replaces dest with the extracted copy at src (a folder or a file). The old data is
// removed first; restore stops if that fails (a link left inside could redirect the copy).
// Paths matched by keep are left where they are (e.g. AppManager's own app-backups, never archived):
// the rest of dest is removed and src is merged in around them.
func placeMount(src, dest string, keep []string) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return nil // not in the archive (the mount was empty or missing at backup time)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if dfi, err := os.Lstat(dest); err == nil {
		if dfi.IsDir() && fi.IsDir() && len(keep) > 0 {
			kept, err := clearExcept(dest, ".", keep)
			if err != nil {
				return fmt.Errorf("Không xoá hết được dữ liệu cũ ở %s (đang bị khoá?)", dest)
			}
			if kept {
				return mergeInto(src, dest)
			}
			if err := os.Remove(dest); err != nil {
				return fmt.Errorf("Không xoá hết được dữ liệu cũ ở %s (đang bị khoá?)", dest)
			}
		} else if dfi.IsDir() {
			os.RemoveAll(dest)
		} else {
			os.Remove(dest)
		}
	}
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("Không xoá hết được dữ liệu cũ ở %s (đang bị khoá?)", dest)
	}
	return moveEntry(src, dest, fi)
}

// clearExcept removes everything under root/rel except the paths matched by excludes. It reports
// whether anything was kept (the folders on the way to a kept path stay too).
func clearExcept(root, rel string, excludes []string) (bool, error) {
	entries, err := os.ReadDir(filepath.Join(root, rel))
	if err != nil {
		return false, err
	}
	kept := false
	for _, d := range entries {
		r := d.Name()
		if rel != "." {
			r = rel + "/" + d.Name()
		}
		p := filepath.Join(root, r)
		if PathExcluded(r, excludes) {
			kept = true
			continue
		}
		if d.IsDir() { // not a link: ReadDir reports links as links
			k, err := clearExcept(root, r, excludes)
			if err != nil {
				return false, err
			}
			if k {
				kept = true
				continue
			}
			if err := os.Remove(p); err != nil {
				return false, err
			}
			continue
		}
		if err := os.Remove(p); err != nil {
			return false, err
		}
	}
	return kept, nil
}

// mergeInto moves the entries of the folder src into the folder dest. An entry dest already has is a
// kept (excluded) path or a folder on the way to one: folders are merged, anything else stays as is.
func mergeInto(src, dest string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, d := range entries {
		s, t := filepath.Join(src, d.Name()), filepath.Join(dest, d.Name())
		tfi, err := os.Lstat(t)
		if err == nil {
			if tfi.IsDir() && d.IsDir() {
				if err := mergeInto(s, t); err != nil {
					return err
				}
			}
			continue // the current copy of a kept path wins over an older archived one
		}
		fi, err := os.Lstat(s)
		if err != nil {
			return err
		}
		if err := moveEntry(s, t, fi); err != nil {
			return err
		}
	}
	return nil
}

// moveEntry renames src to dest (which does not exist), or copies it to another filesystem.
func moveEntry(src, dest string, fi fs.FileInfo) error {
	if err := os.Rename(src, dest); err == nil {
		return nil
	} else if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	if !fi.IsDir() {
		return copyEntry(src, dest, fi)
	}
	var err error
	// another filesystem: copy, then set folder modes / times deepest first
	type dirInfo struct {
		path string
		fi   fs.FileInfo
	}
	var dirs []dirInfo
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.IsDir() {
			dirs = append(dirs, dirInfo{filepath.Join(dest, rel), info})
		}
		return copyEntry(p, filepath.Join(dest, rel), info)
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		d := dirs[i]
		_ = os.Chmod(d.path, d.fi.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky))
		_ = os.Chtimes(d.path, d.fi.ModTime(), d.fi.ModTime())
	}
	return nil
}

// copyEntry copies one folder (created only), file or link with owner, mode and times.
func copyEntry(src, dst string, fi fs.FileInfo) error {
	switch {
	case fi.IsDir():
		if err := os.Mkdir(dst, 0o700); err != nil && !os.IsExist(err) {
			return err
		}
	case fi.Mode()&fs.ModeSymlink != 0:
		l, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.Symlink(l, dst); err != nil {
			return err
		}
	case fi.Mode().IsRegular():
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			in.Close()
			return err
		}
		_, err = io.Copy(out, in)
		in.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	default:
		return nil
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 {
		_ = os.Lchown(dst, int(st.Uid), int(st.Gid))
	}
	if fi.Mode()&fs.ModeSymlink == 0 && !fi.IsDir() {
		_ = os.Chmod(dst, fi.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky))
		_ = os.Chtimes(dst, fi.ModTime(), fi.ModTime())
	}
	return nil
}
