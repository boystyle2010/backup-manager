package engine

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/boystyle2010/backup-manager/internal/crypt"
)

func TestOpenArchiveWrongPassword(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "f"), []byte("hello"), 0o644)
	for _, zst := range []bool{true, false} {
		dir := t.TempDir()
		arc := filepath.Join(dir, "a.tar.gz")
		if zst {
			arc = filepath.Join(dir, "a.tar.zst")
		}
		w, _ := newArchiveWriter(arc, zst)
		ts := &tarSource{tw: w.tw, onEntry: func(int64) error { return nil }}
		ts.addTree(src, "mount_0")
		w.Close()
		if err := encryptFile(arc, arc+".enc", "right", nil); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			r, closeArc, err := openArchive(arc+".enc", true, "wrong", func() error { return nil })
			if err != nil {
				done <- err
				return
			}
			defer closeArc()
			_, err = io.Copy(io.Discard, r)
			done <- decompressErr(err, true)
		}()
		select {
		case err := <-done:
			if !errors.Is(err, crypt.ErrWrongPassword) {
				t.Fatalf("zstd=%v: %v", zst, err)
			}
		case <-time.After(5 * time.Second):
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			t.Fatalf("zstd=%v: hangs\n%s", zst, buf[:n])
		}
	}
}
