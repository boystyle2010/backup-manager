package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteJSONPrivate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "x.json")
	if err := WriteJSON(p, map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", st.Mode().Perm())
	}
	var got map[string]int
	if err := ReadJSON(p, &got); err != nil || got["a"] != 1 {
		t.Fatalf("read back %v %v", got, err)
	}
	if _, err := os.Stat(p + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp file left behind")
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	for _, e := range ents {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatal("temp left", e.Name())
		}
	}
}

func TestWritePrivateReplacesSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "outside")
	if err := os.WriteFile(outside, []byte("safe"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "secret")
	if err := os.Symlink(outside, p); err != nil {
		t.Fatal(err)
	}
	planted := p + ".tmp"
	if err := os.Symlink(outside, planted); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(p, []byte("ok")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(outside)
	if string(b) != "safe" {
		t.Fatalf("wrote through symlink: %q", b)
	}
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatal("path still a symlink")
	}
	got, _ := os.ReadFile(p)
	if string(got) != "ok" || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file %q mode %v", got, fi.Mode())
	}
}
