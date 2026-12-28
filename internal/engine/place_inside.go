package engine

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// move is one rename of placeInside.
type move struct{ from, to string }

// placeInside replaces the content of dest, a folder that is a mount point or has bounds inside, so it
// cannot be renamed as a whole. Its entries are moved to old one by one and those of stage moved in.
// The folders on the way to a bound stay, and so does the bound. Every rename is noted for undo.
func placeInside(stage, dest, old string, b bounds) (swap, error) {
	s := swap{dest: dest, old: old, stage: stage, bounds: b.paths(dest)}
	if err := os.Mkdir(old, 0o700); err != nil {
		removeTree(stage)
		return swap{}, err
	}
	rename := func(from, to string) error {
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return err
		}
		if err := os.Rename(from, to); err != nil {
			return fmt.Errorf("Không thay được dữ liệu ở %s: %w", dest, err)
		}
		s.moves = append(s.moves, move{from, to})
		return nil
	}
	var walk func(rel string) error
	walk = func(rel string) error {
		live, err := os.ReadDir(filepath.Join(dest, rel))
		if err != nil {
			return err
		}
		var inner []string
		for _, d := range live {
			r := filepath.Join(rel, d.Name())
			full := filepath.Join(dest, r)
			switch {
			case full == stage || full == old || b.at[r]:
			case b.above(r):
				inner = append(inner, r)
			default:
				if err := rename(full, filepath.Join(old, r)); err != nil {
					return err
				}
			}
		}
		from := filepath.Join(stage, rel)
		fi, err := os.Lstat(from)
		if os.IsNotExist(err) {
			fi = nil // not in the backup: only the bound stays
		} else if err != nil {
			return err
		} else if !fi.IsDir() {
			return fmt.Errorf("Không thay được %s: trong bản sao lưu đây là file, trên máy có thư mục đang được gắn (mount) bên trong", filepath.Join(dest, rel))
		}
		if fi != nil {
			saved, err := os.ReadDir(from)
			if err != nil {
				return err
			}
			for _, d := range saved {
				r := filepath.Join(rel, d.Name())
				if b.at[r] || b.above(r) {
					continue
				}
				if err := rename(filepath.Join(stage, r), filepath.Join(dest, r)); err != nil {
					return err
				}
			}
		}
		for _, r := range inner {
			if err := walk(r); err != nil {
				return err
			}
		}
		if fi != nil {
			dir := filepath.Join(dest, rel)
			was, err := os.Lstat(dir)
			if err != nil {
				return err
			}
			s.meta = append(s.meta, dirInfo{dir, was})
			setDirMeta(dir, fi)
		}
		return nil
	}
	if err := walk("."); err != nil {
		return swap{}, undoSwaps(err, []swap{s})
	}
	return s, nil
}

// undoInside takes every rename back, last one first. It stops at the first that fails: nothing is
// deleted then, and the message names the folder with the old data.
func (s swap) undoInside() error {
	for i := len(s.moves) - 1; i >= 0; i-- {
		if err := os.Rename(s.moves[i].to, s.moves[i].from); err != nil {
			return err
		}
	}
	for i := len(s.meta) - 1; i >= 0; i-- {
		setDirMeta(s.meta[i].path, s.meta[i].fi)
	}
	if err := removeTree(s.old); err != nil {
		logf("[restore] could not delete %s: %v", s.old, err)
	}
	if err := removeTree(s.stage); err != nil {
		logf("[restore] could not delete %s: %v", s.stage, err)
	}
	return nil
}

// dirInfo is a folder with the owner, mode and times it should have.
type dirInfo struct {
	path string
	fi   fs.FileInfo
}

func setDirMeta(dir string, fi fs.FileInfo) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 {
		_ = os.Lchown(dir, int(st.Uid), int(st.Gid))
	}
	_ = os.Chmod(dir, fi.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky))
	_ = os.Chtimes(dir, fi.ModTime(), fi.ModTime())
}

// inBounds: p is a place that s left alone, or lies in one.
func (s swap) inBounds(p string) bool {
	for _, b := range s.bounds {
		if p == b || strings.HasPrefix(p, b+"/") {
			return true
		}
	}
	return false
}
