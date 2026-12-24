package engine

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPathExcluded(t *testing.T) {
	cases := []struct {
		rel  string
		pats []string
		want bool
	}{
		{"cache/x.jpg", []string{"cache"}, true},
		{"a/cache", []string{"cache"}, true},
		{"x.log", []string{"*.log"}, true},
		{"sub/x.log", []string{"*.log"}, true},
		{"transcodes/a/b", []string{"transcodes/*"}, true},
		{"data/thumbs/1.png", []string{"data/thumbs"}, true},
		{"data/thumbsx", []string{"data/thumbs"}, false},
		{"keep.txt", []string{"*.log"}, false},
		{".", []string{"*"}, false},
	}
	for _, c := range cases {
		if got := PathExcluded(c.rel, c.pats); got != c.want {
			t.Errorf("%s %v: %v", c.rel, c.pats, got)
		}
	}
}

func TestArchiveRoundTrip(t *testing.T) {
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "pg"), 0o700)
	os.WriteFile(filepath.Join(src, "pg", "data"), []byte("hello"), 0o640)
	os.WriteFile(filepath.Join(src, "app.log.1"), []byte("x"), 0o644) // ignored
	os.MkdirAll(filepath.Join(src, "cache"), 0o755)                   // excluded by pattern
	os.WriteFile(filepath.Join(src, "cache", "c"), []byte("x"), 0o644)
	os.Symlink("/usr/share/zoneinfo/UTC", filepath.Join(src, "tz"))
	for _, zst := range []bool{false, true} {
		dir := t.TempDir()
		arc := filepath.Join(dir, "a.tar.gz")
		if zst {
			arc = filepath.Join(dir, "a.tar.zst")
		}
		w, err := newArchiveWriter(arc, zst)
		if err != nil {
			t.Fatal(err)
		}
		ts := &tarSource{tw: w.tw, excludes: []string{"cache"}, onEntry: func(int64) error { return nil }}
		if err := ts.addTree(src, "mount_0"); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r, done, err := openArchive(arc, false, "", func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		out := t.TempDir()
		if err := extract(r, out, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		done()
		if b, _ := os.ReadFile(filepath.Join(out, "mount_0", "pg", "data")); !bytes.Equal(b, []byte("hello")) {
			t.Fatal("content")
		}
		if fi, _ := os.Stat(filepath.Join(out, "mount_0", "pg")); fi.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode %v", fi.Mode())
		}
		if l, _ := os.Readlink(filepath.Join(out, "mount_0", "tz")); l != "/usr/share/zoneinfo/UTC" {
			t.Fatalf("link %q", l)
		}
		for _, gone := range []string{"app.log.1", "cache"} {
			if _, err := os.Lstat(filepath.Join(out, "mount_0", gone)); err == nil {
				t.Errorf("%s archived", gone)
			}
		}
	}
}

func TestExtractRefusesEscapes(t *testing.T) {
	cases := []func(*tarW){
		func(w *tarW) { w.file("../evil") },
		func(w *tarW) { w.link("l", "/etc"); w.file("l/passwd") },
		func(w *tarW) { w.hard("h", "/etc/passwd") },
	}
	for i, c := range cases {
		var buf bytes.Buffer
		w := newTarW(&buf)
		c(w)
		w.Close()
		out := t.TempDir()
		if err := extract(&buf, out, func() error { return nil }); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestExtractSymlinkDoesNotCreateOutside(t *testing.T) {
	outside := t.TempDir()
	var buf bytes.Buffer
	w := newTarW(&buf)
	w.link("l", outside)
	w.file("l/pwned/x")
	w.Close()
	out := t.TempDir()
	if err := extract(&buf, out, func() error { return nil }); err == nil {
		t.Fatal("symlink escape accepted")
	}
	if _, err := os.Lstat(filepath.Join(outside, "pwned")); err == nil {
		t.Fatal("extract created a directory outside dest")
	}
	if _, err := os.Lstat(filepath.Join(out, "l")); err != nil {
		t.Fatal("the symlink itself should still be extracted")
	}
}

func TestExtractRejectsHugeHeader(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: "big", Mode: 0o644, Size: extractMaxBytes + 1}); err != nil {
		t.Fatal(err)
	}
	err := extract(&buf, t.TempDir(), func() error { return nil })
	if err == nil || !strings.Contains(err.Error(), "restore size") {
		t.Fatalf("%v", err)
	}
}

func TestExtractBudgetCaps(t *testing.T) {
	var entries int
	var used int64
	if err := checkExtractBudget(&entries, &used, extractMaxBytes); err != nil {
		t.Fatal(err)
	}
	if err := checkExtractBudget(&entries, &used, 1); err == nil {
		t.Fatal("byte cap")
	}
	entries, used = extractMaxEntries, 0
	if err := checkExtractBudget(&entries, &used, 0); err == nil {
		t.Fatal("entry cap")
	}
}
