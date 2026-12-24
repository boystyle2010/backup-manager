package engine

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// placeMount replaces dest with the extracted copy at src (a folder or a file).
// The caller has already stopped the container that uses dest. Stop failure must not reach here:
// dest is only renamed after the new tree is staged beside it, so a staging error leaves dest as it was.
// The directory inode changes (the old tree is not reused). A second container that bind-mounts the
// same path keeps the old inode; that residual is not repaired here.
// Paths matched by keep are taken from the live tree (copied as symlinks, not followed) and win over
// the archive. The caller has checked that src exists (missingMounts) before the first swap.
// The old tree is kept beside dest until commit, so undo can put it back when a later mount fails.
func placeMount(src, dest string, keep []string) (swap, error) {
	fi, err := os.Lstat(src)
	if err != nil {
		return swap{}, err
	}
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return swap{}, err
	}
	stage, err := siblingName(parent, ".cbm-stage-")
	if err != nil {
		return swap{}, err
	}
	if err := moveEntry(src, stage, fi); err != nil {
		os.RemoveAll(stage)
		return swap{}, err
	}
	if dfi, derr := os.Lstat(dest); derr == nil && dfi.IsDir() && fi.IsDir() && len(keep) > 0 {
		if err := overlayKept(dest, stage, ".", keep); err != nil {
			os.RemoveAll(stage)
			return swap{}, err
		}
	}
	return swapIn(stage, dest)
}

func siblingName(dir, prefix string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return filepath.Join(dir, prefix+hex.EncodeToString(b[:])), nil
}

// overlayKept copies live kept paths onto stage, replacing the archived copy of those paths.
// A kept symlink is copied as a symlink. Failure leaves dest untouched (the caller deletes stage).
func overlayKept(live, stage, rel string, keep []string) error {
	entries, err := os.ReadDir(filepath.Join(live, rel))
	if err != nil {
		return err
	}
	for _, d := range entries {
		r := d.Name()
		if rel != "." {
			r = rel + "/" + d.Name()
		}
		livePath := filepath.Join(live, r)
		stagePath := filepath.Join(stage, r)
		if PathExcluded(r, keep) {
			if err := replaceWithCopy(livePath, stagePath); err != nil {
				return err
			}
			continue
		}
		info, err := os.Lstat(livePath)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if err := os.MkdirAll(stagePath, 0o755); err != nil {
				return err
			}
			if err := overlayKept(live, stage, r, keep); err != nil {
				return err
			}
		}
	}
	return nil
}

func replaceWithCopy(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	return copyTree(src, dst)
}

// copyTree copies a file, symlink or directory. Symlinks are not followed.
func copyTree(src, dst string) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if err := copyEntry(src, dst, fi); err != nil {
		return err
	}
	if !fi.IsDir() {
		return nil
	}
	ents, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, d := range ents {
		if err := copyTree(filepath.Join(src, d.Name()), filepath.Join(dst, d.Name())); err != nil {
			return err
		}
	}
	_ = os.Chmod(dst, fi.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky))
	_ = os.Chtimes(dst, fi.ModTime(), fi.ModTime())
	return nil
}

// swap is one replaced mount. old is where its previous content waits ("" = dest did not exist).
type swap struct{ dest, old string }

// swapIn renames stage onto dest. dest is moved aside first so the swap can be undone.
func swapIn(stage, dest string) (swap, error) {
	if _, err := os.Lstat(dest); err != nil {
		if os.IsNotExist(err) {
			if err = os.Rename(stage, dest); err == nil {
				return swap{dest: dest}, nil
			}
		}
		os.RemoveAll(stage)
		return swap{}, err
	}
	old, err := siblingName(filepath.Dir(dest), ".cbm-old-")
	if err != nil {
		os.RemoveAll(stage)
		return swap{}, err
	}
	if err := os.Rename(dest, old); err != nil {
		os.RemoveAll(stage)
		return swap{}, fmt.Errorf("Không thay được dữ liệu ở %s (đang bị khoá hoặc là điểm mount?): %w", dest, err)
	}
	if err := os.Rename(stage, dest); err != nil {
		if rerr := os.Rename(old, dest); rerr != nil {
			return swap{}, fmt.Errorf("Không đưa được dữ liệu cũ trở lại %s, nó đang ở %s: %v", dest, old, rerr)
		}
		os.RemoveAll(stage)
		return swap{}, err
	}
	return swap{dest, old}, nil
}

// undo puts the previous content back. The restored copy is only deleted once that worked.
func (s swap) undo() error {
	aside, err := siblingName(filepath.Dir(s.dest), ".cbm-stage-")
	if err != nil {
		return err
	}
	if err := os.Rename(s.dest, aside); err != nil {
		return err
	}
	if s.old != "" {
		if err := os.Rename(s.old, s.dest); err != nil {
			return err
		}
	}
	os.RemoveAll(aside)
	return nil
}

// commit deletes the previous content.
func (s swap) commit() error {
	if s.old == "" {
		return nil
	}
	return os.RemoveAll(s.old)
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
