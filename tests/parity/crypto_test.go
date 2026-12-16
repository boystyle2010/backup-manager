package parity

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/boystyle2010/backup-manager/internal/crypt"
)

// CBMENC1 files written by Python open in Go and the other way round.
func TestArchiveCryptoPythonGo(t *testing.T) {
	py := os.Getenv("PARITY_PYTHON")
	if py == "" {
		t.Skip("set PARITY_PYTHON")
	}
	dir := t.TempDir()
	plain := make([]byte, 2<<20+11)
	rand.Read(plain)
	p, pe, gd, ge, pd := filepath.Join(dir, "p"), filepath.Join(dir, "py.enc"), filepath.Join(dir, "go.dec"), filepath.Join(dir, "go.enc"), filepath.Join(dir, "py.dec")
	os.WriteFile(p, plain, 0o600)
	run := func(code string) {
		cmd := exec.Command(py, "-c", "import sys; sys.path.insert(0, sys.argv[1]); import archive_crypto as a; "+code,
			filepath.Join(repoRoot, "app"), p, pe, ge, pd)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("python: %v %s", err, out)
		}
	}
	run("a.encrypt_file(sys.argv[2], sys.argv[3], 'mật khẩu')")
	in, _ := os.Open(pe)
	out, _ := os.Create(gd)
	if err := crypt.DecryptAny(out, in, "mật khẩu", nil); err != nil {
		t.Fatal("Go decrypting Python:", err)
	}
	in.Close()
	out.Close()
	if b, _ := os.ReadFile(gd); !bytes.Equal(b, plain) {
		t.Fatal("Python -> Go: content differs")
	}
	in, _ = os.Open(p)
	out, _ = os.Create(ge)
	if err := crypt.Encrypt(out, in, "mật khẩu", nil); err != nil {
		t.Fatal(err)
	}
	in.Close()
	out.Close()
	run("a.decrypt_file(sys.argv[4], sys.argv[5], 'mật khẩu')")
	if b, _ := os.ReadFile(pd); !bytes.Equal(b, plain) {
		t.Fatal("Go -> Python: content differs")
	}
}
