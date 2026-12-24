package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"testing"
)

func TestBuiltinExcludes(t *testing.T) {
	want := []string{"app-backups", "trivy"}
	for _, c := range [][2]string{
		{"appmanager-pro", ""},
		{"AppManager-Pro", "x"},
		{"my-manager", "ghcr.io/boystyle2010/appmanager-pro:latest"},
		{"am", "ghcr.io/boystyle2010/appmanager-pro@sha256:abc"},
	} {
		if got := BuiltinExcludes(c[0], c[1]); !reflect.DeepEqual(got, want) {
			t.Errorf("%v: %v", c, got)
		}
	}
	if got := BuiltinExcludes("home-os", "ghcr.io/boystyle2010/home-os:latest"); got != nil {
		t.Errorf("home-os: %v", got)
	}
	if got := excludesFor("appmanager-pro", "", []string{"cache"}); !reflect.DeepEqual(got, []string{"app-backups", "trivy", "cache"}) {
		t.Errorf("merged: %v", got)
	}
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.Type()&os.ModeSymlink != 0 {
			l, _ := os.Readlink(p)
			out[rel] = "-> " + l
			return nil
		}
		b, _ := os.ReadFile(p)
		out[rel] = string(b)
		return nil
	})
	return out
}

// Restoring AppManager keeps its own app-backups (not in the archive) and replaces everything else.
func TestPlaceMountKeepsExcluded(t *testing.T) {
	dir := t.TempDir()
	src, dest := filepath.Join(dir, "src"), filepath.Join(dir, "dest")
	writeTree(t, src, map[string]string{
		"app.db":                 "old db",
		"compose-good/a.yml":     "archived",
		"app-backups/x/1.tar.gz": "archived copy (backup made before the exclude)",
		"sub/trivy/cache/db":     "archived",
		"sub/keep-me.txt":        "archived",
	})
	writeTree(t, dest, map[string]string{
		"app.db":                 "new db",
		"stale.txt":              "gone after restore",
		"compose-good/b.yml":     "gone after restore",
		"app-backups/x/1.tar.gz": "live",
		"app-backups/y/2.tar.gz": "live",
		"sub/trivy/cache/db":     "live trivy",
		"sub/other.txt":          "gone after restore",
	})
	os.Symlink("/etc", filepath.Join(dest, "link")) // removed like any other entry
	if err := placeNow(src, dest, []string{"app-backups", "trivy"}); err != nil {
		t.Fatal(err)
	}
	got := readTree(t, dest)
	want := map[string]string{
		"app.db":                 "old db",
		"compose-good/a.yml":     "archived",
		"app-backups/x/1.tar.gz": "live",
		"app-backups/y/2.tar.gz": "live",
		"sub/trivy/cache/db":     "live trivy",
		"sub/keep-me.txt":        "archived",
	}
	if !reflect.DeepEqual(got, want) {
		keys := []string{}
		for k, v := range got {
			keys = append(keys, k+"="+v)
		}
		sort.Strings(keys)
		t.Fatalf("after restore:\n%s", strings.Join(keys, "\n"))
	}
}

// Without excludes (or with nothing matching) the folder is replaced as a whole, as before.
func TestPlaceMountReplaces(t *testing.T) {
	for _, ex := range [][]string{nil, {"nothing-matches"}} {
		dir := t.TempDir()
		src, dest := filepath.Join(dir, "src"), filepath.Join(dir, "dest")
		writeTree(t, src, map[string]string{"a": "archived"})
		writeTree(t, dest, map[string]string{"a": "live", "b": "stale"})
		if err := placeNow(src, dest, ex); err != nil {
			t.Fatal(err)
		}
		if got := readTree(t, dest); !reflect.DeepEqual(got, map[string]string{"a": "archived"}) {
			t.Fatalf("%v: %v", ex, got)
		}
	}
}

// A kept path that is a link is left alone and nothing is written through it.
func TestPlaceMountKeptLink(t *testing.T) {
	dir := t.TempDir()
	src, dest, outside := filepath.Join(dir, "src"), filepath.Join(dir, "dest"), filepath.Join(dir, "outside")
	os.MkdirAll(outside, 0o755)
	writeTree(t, src, map[string]string{"app-backups/evil": "archived"})
	os.MkdirAll(dest, 0o755)
	os.Symlink(outside, filepath.Join(dest, "app-backups"))
	if err := placeNow(src, dest, []string{"app-backups"}); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Fatalf("wrote through a kept link: %v", ents)
	}
	fi, err := os.Lstat(filepath.Join(dest, "app-backups"))
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("kept symlink was not preserved")
	}
}

func TestPlaceMountChangesInode(t *testing.T) {
	dir := t.TempDir()
	src, dest := filepath.Join(dir, "src"), filepath.Join(dir, "dest")
	writeTree(t, src, map[string]string{"a": "new", "app-backups/x": "archived"})
	writeTree(t, dest, map[string]string{"a": "old", "app-backups/x": "live"})
	before := inodeOf(t, dest)
	if err := placeNow(src, dest, []string{"app-backups"}); err != nil {
		t.Fatal(err)
	}
	if inodeOf(t, dest) == before {
		t.Fatal("dest directory inode was preserved")
	}
	if got := readTree(t, dest); got["a"] != "new" || got["app-backups/x"] != "live" {
		t.Fatalf("%v", got)
	}
}

func inodeOf(t *testing.T, p string) uint64 {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("no stat")
	}
	return st.Ino
}

// placeNow is placeMount without a way back.
func placeNow(src, dest string, keep []string) error {
	s, err := placeMount(src, dest, keep)
	if err != nil {
		return err
	}
	return s.commit()
}
