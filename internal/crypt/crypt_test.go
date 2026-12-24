package crypt

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func roundTrip(t *testing.T, n int) []byte {
	plain := make([]byte, n)
	rand.Read(plain)
	var enc, dec bytes.Buffer
	if err := Encrypt(&enc, bytes.NewReader(plain), "pw", nil); err != nil {
		t.Fatal(err)
	}
	chunks := max(1, (n+Chunk-1)/Chunk)
	if enc.Len() != HeaderLen+n+16*chunks {
		t.Fatalf("n=%d: size %d", n, enc.Len())
	}
	if err := DecryptAny(&dec, bytes.NewReader(enc.Bytes()), "pw", nil); err != nil || !bytes.Equal(dec.Bytes(), plain) {
		t.Fatalf("n=%d: %v", n, err)
	}
	return enc.Bytes()
}

func TestRoundTrip(t *testing.T) {
	for _, n := range []int{0, 5, Chunk, 2*Chunk + 7} {
		roundTrip(t, n)
	}
}

func TestTamper(t *testing.T) {
	enc := roundTrip(t, 2*Chunk+7)
	try := func(b []byte, pw string) error { return Decrypt(&bytes.Buffer{}, bytes.NewReader(b), pw, nil) }
	if err := try(enc, "nope"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong password: %v", err)
	}
	flipped := append([]byte(nil), enc...)
	flipped[len(flipped)-1] ^= 1
	if err := try(flipped, "pw"); !errors.Is(err, ErrDamaged) {
		t.Errorf("flipped: %v", err)
	}
	if err := try(enc[:HeaderLen+Chunk+16], "pw"); !errors.Is(err, ErrDamaged) {
		t.Errorf("truncated: %v", err)
	}
	if err := try(append(append([]byte(nil), enc...), make([]byte, 20)...), "pw"); !errors.Is(err, ErrDamaged) {
		t.Errorf("extended: %v", err)
	}
	// swap two chunks
	sw := append([]byte(nil), enc...)
	a, b := sw[HeaderLen:HeaderLen+Chunk+16], append([]byte(nil), sw[HeaderLen+Chunk+16:HeaderLen+2*(Chunk+16)]...)
	copy(sw[HeaderLen+Chunk+16:], a)
	copy(sw[HeaderLen:], b)
	if err := try(sw, "pw"); err == nil {
		t.Error("reordered chunks accepted")
	}
}

func TestRejectsOtherScryptParams(t *testing.T) {
	enc := roundTrip(t, 8)
	enc[8] = 20 // log2N outside the allow-list; must fail before scrypt.Key
	err := Decrypt(&bytes.Buffer{}, bytes.NewReader(enc), "pw", nil)
	if err == nil || err.Error() != "unsupported parameters" {
		t.Fatalf("huge N: %v", err)
	}
}

// Files written by the openssl binary (the format of backups made before CBMENC1).
func TestOpenSSLCompat(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not installed")
	}
	dir := t.TempDir()
	for _, n := range []int{0, 15, 16, 1<<20 + 3} {
		plain := make([]byte, n)
		rand.Read(plain)
		in, out := filepath.Join(dir, "p"), filepath.Join(dir, "e")
		os.WriteFile(in, plain, 0o600)
		cmd := exec.Command("openssl", "enc", "-aes-256-cbc", "-salt", "-pbkdf2", "-in", in, "-out", out, "-pass", "env:P")
		cmd.Env = append(os.Environ(), "P=secret pass")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("openssl: %v %s", err, b)
		}
		f, _ := os.Open(out)
		var dec bytes.Buffer
		err := DecryptAny(&dec, f, "secret pass", nil)
		f.Close()
		if err != nil || !bytes.Equal(dec.Bytes(), plain) {
			t.Fatalf("n=%d: %v (got %d bytes)", n, err, dec.Len())
		}
		// The OpenSSL enc format has no MAC: a wrong password is only caught by the PKCS#7 padding check, which
		// a random key still passes about 1 time in 256. What must never happen is getting the plaintext back.
		f, _ = os.Open(out)
		var bad bytes.Buffer
		if err := DecryptAny(&bad, f, "wrong", nil); err == nil && bytes.Equal(bad.Bytes(), plain) {
			t.Errorf("n=%d: wrong password returned the plaintext", n)
		}
		f.Close()
	}
}
