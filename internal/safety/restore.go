// Package safety ports app/safety.py: input validation, restore path checks, manifest signing and
// the recovery key.
package safety

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	safeNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	arcnameRe  = regexp.MustCompile(`^mount_\d{1,4}$`)
)

// ArchiveFiles are the only archive names a manifest may point to.
var ArchiveFiles = map[string]bool{
	"appdata.tar.gz": true, "appdata.tar.gz.enc": true, "appdata.tar.zst": true, "appdata.tar.zst.enc": true,
}

// IsSafeName: app / version names (also folder names that come from the Cloud).
func IsSafeName(v string) bool { return v != "." && v != ".." && safeNameRe.MatchString(v) }

// IsArcname: "mount_N" entries inside an archive.
func IsArcname(v string) bool { return arcnameRe.MatchString(v) }

func under(p, root string) bool { return strings.HasPrefix(p, root+"/") }

// realParent resolves symlinks in the folders above p (the last element is kept as is). Missing
// folders are allowed (restore creates them): the deepest existing ancestor is resolved.
func realParent(p string) string {
	dir, base := filepath.Dir(p), filepath.Base(p)
	var rest []string
	for {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			parts := append([]string{r}, rest...)
			return filepath.Join(append(parts, base)...)
		}
		if dir == "/" || dir == "." {
			return p
		}
		rest = append([]string{filepath.Base(dir)}, rest...)
		dir = filepath.Dir(dir)
	}
}

// RealParent is p with the symlinks in the folders above it resolved.
func RealParent(p string) string { return realParent(p) }

func realRoot(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// SafeRestoreTarget: a mount source from a manifest may only be restored into a normalised absolute path
// under one of roots (RESTORE_ROOTS) and never into backupRoot. Folders above the target are resolved
// (a planted symlink cannot redirect the write); the target itself is never followed.
func SafeRestoreTarget(source, backupRoot string, roots []string) bool {
	if !strings.HasPrefix(source, "/") || strings.ContainsRune(source, 0) {
		return false
	}
	norm := path.Clean(source)
	if norm != strings.TrimRight(source, "/") || strings.Contains(source+"/", "/../") || norm == "/" {
		return false
	}
	br := strings.TrimRight(backupRoot, "/")
	realRoots := make([]string, len(roots))
	for i, r := range roots {
		realRoots[i] = realRoot(r)
	}
	for _, c := range []struct {
		p, br string
		roots []string
	}{{norm, br, roots}, {realParent(norm), realRoot(br), realRoots}} {
		if c.p == c.br || under(c.p, c.br) {
			return false
		}
		ok := false
		for _, r := range c.roots {
			if under(c.p, r) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}
