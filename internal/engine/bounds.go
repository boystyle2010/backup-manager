package engine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/boystyle2010/backup-manager/internal/docker"
	"github.com/boystyle2010/backup-manager/internal/safety"
)

// A mount of an app can hold places that are not its data: another disk, share or folder mounted
// inside it, or the folder that another app mounts and backs up itself. A backup stops there, and a
// restore leaves them where they are: nothing in them is replaced, moved or deleted.

// mountPoints lists every mount point this process sees.
func mountPoints() ([]string, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if fields := strings.Fields(sc.Text()); len(fields) > 4 {
			out = append(out, unescapeMount(fields[4]))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 { // "/" is always there: do not take an unreadable list for "no mounts"
		return nil, errors.New("mountinfo is empty")
	}
	return out, nil
}

// unescapeMount undoes the octal escapes of mountinfo (space, tab, newline, backslash).
func unescapeMount(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// mountsIn returns the mount points strictly inside root (relative), and whether root is one itself.
func mountsIn(root string) (inside []string, self bool, err error) {
	all, err := mountPoints()
	if err != nil {
		return nil, false, fmt.Errorf("không đọc được danh sách mount: %w", err)
	}
	real := safety.RealParent(filepath.Clean(root))
	for _, p := range all {
		if p == real {
			self = true
		} else if rel, ok := strings.CutPrefix(p, real+"/"); ok {
			inside = append(inside, rel)
		}
	}
	return inside, self, nil
}

// removeTree deletes p, but never what is mounted at or inside it.
func removeTree(p string) error {
	if _, err := os.Lstat(p); os.IsNotExist(err) {
		return nil
	}
	inside, self, err := mountsIn(p)
	if err != nil {
		return err
	}
	if self || len(inside) > 0 {
		return fmt.Errorf("không xoá %s: có thư mục khác đang được gắn (mount) bên trong", p)
	}
	return os.RemoveAll(p)
}

// bounds are the places inside one mount where backup and restore stop (relative paths).
type bounds struct {
	at   map[string]bool
	self bool // the mount source is a mount point itself: it cannot be renamed
}

// boundsOf joins the mount points inside root with the folders of other apps (absolute paths).
func boundsOf(root string, foreign []string) (bounds, error) {
	inside, self, err := mountsIn(root)
	if err != nil {
		return bounds{}, err
	}
	b := bounds{at: map[string]bool{}, self: self}
	for _, r := range inside {
		b.at[r] = true
	}
	real := safety.RealParent(filepath.Clean(root))
	for _, f := range foreign {
		if rel, ok := strings.CutPrefix(safety.RealParent(filepath.Clean(f)), real+"/"); ok {
			if _, err := os.Lstat(filepath.Join(root, rel)); err == nil {
				b.at[rel] = true
			}
		}
	}
	for r := range b.at { // what lies inside another bound is out of reach anyway
		for p := filepath.Dir(r); p != "."; p = filepath.Dir(p) {
			if b.at[p] {
				delete(b.at, r)
				break
			}
		}
	}
	return b, nil
}

// above tells whether a bound lies somewhere inside rel.
func (b bounds) above(rel string) bool {
	for r := range b.at {
		if strings.HasPrefix(r, rel+"/") {
			return true
		}
	}
	return false
}

func (b bounds) paths(root string) []string {
	var out []string
	for _, r := range sortedKeys(b.at) {
		out = append(out, filepath.Join(root, r))
	}
	return out
}

// foreignMounts returns the folders inside sources that another container mounts for writing and that
// Backup Manager backs up with that container. A path the app mounts itself is always its own, and one
// that nobody else would back up (a viewer of this app's data) stays in this app's backup.
func (e *Engine) foreignMounts(ctx context.Context, app string, sources []string) ([]string, error) {
	cts, err := e.Docker.Summaries(ctx)
	if err != nil {
		return nil, err
	}
	var roots []string
	own := map[string]bool{}
	for _, s := range sources {
		r := safety.RealParent(filepath.Clean(s))
		roots, own[r] = append(roots, r), true
	}
	found := map[string]bool{}
	for _, ct := range cts {
		name := ct.Name()
		if name == app || e.isSelf(name) {
			continue
		}
		aliases := composeAliases(ct.Labels())
		for _, m := range ct.Mounts() {
			if m.ReadOnly || !e.ShouldBackupMount(m.Source, name, aliases) {
				continue
			}
			src := safety.RealParent(filepath.Clean(m.Source))
			for _, r := range roots {
				if !own[src] && strings.HasPrefix(src, r+"/") {
					found[src] = true
				}
			}
		}
	}
	return sortedKeys(found), nil
}

func sourcesOf(mounts []docker.Mount, keep func(string) bool) []string {
	var out []string
	for _, m := range mounts {
		if keep(m.Source) {
			out = append(out, m.Source)
		}
	}
	return out
}

// notOwn drops the paths that the app mounts itself: they are saved and restored as their own mount.
func notOwn(paths, sources []string) []string {
	own := map[string]bool{}
	for _, s := range sources {
		own[safety.RealParent(filepath.Clean(s))] = true
	}
	var out []string
	for _, p := range paths {
		if !own[safety.RealParent(p)] {
			out = append(out, p)
		}
	}
	return out
}

// shorten joins paths for a message.
func shorten(list []string) string {
	sort.Strings(list)
	if len(list) > 5 {
		return strings.Join(list[:5], ", ") + fmt.Sprintf(" (+%d)", len(list)-5)
	}
	return strings.Join(list, ", ")
}
