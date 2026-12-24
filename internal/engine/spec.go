package engine

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/boystyle2010/backup-manager/internal/crypt"
)

const (
	specName    = "container_spec.json"
	specEncName = "container_spec.json.enc"
	maxSpecSize = 64 << 20
)

var (
	errSpecMissing  = errors.New("container_spec missing")
	errSpecMismatch = errors.New("container_spec does not match the manifest")
)

func noCheck() error { return nil }

func isRegular(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular()
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// decryptSpec decrypts container_spec.json.enc into memory; it is never written back to disk.
func decryptSpec(path, password string) ([]byte, error) {
	if strings.TrimSpace(password) == "" {
		return nil, userErr(400, "Bản sao lưu này được mã hóa. Hãy nhập mật khẩu ở tab Cài đặt!")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var buf bytes.Buffer
	if err := crypt.Decrypt(&buf, f, password, nil); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// specFromArchive reads the copy of the spec that every archive holds as its first entry.
func specFromArchive(verDir string, manifest map[string]any, password string) ([]byte, error) {
	encrypted := truthy(manifest["encrypted"])
	if encrypted && password == "" {
		return nil, userErr(400, "Bản sao lưu này được mã hóa. Hãy nhập mật khẩu ở tab Cài đặt!")
	}
	r, closeArc, err := openArchive(filepath.Join(verDir, str(manifest, "archive_file")), encrypted, password, noCheck)
	if err != nil {
		return nil, decompressErr(err, encrypted)
	}
	defer closeArc()
	tr := tar.NewReader(r)
	h, err := tr.Next()
	if err != nil {
		return nil, decompressErr(err, encrypted)
	}
	if h.Name != specName || h.Typeflag != tar.TypeReg || h.Size > maxSpecSize {
		return nil, errSpecMissing
	}
	b, err := io.ReadAll(tr)
	if err != nil {
		return nil, decompressErr(err, encrypted)
	}
	return b, nil
}

// findSignedSpec finds the spec that manifest spec_sha256 stands for. The hash covers
//   - the ciphertext of container_spec.json.enc (encrypted backups since 2.0.5), or
//   - the plaintext: container_spec.json, or an .enc added later by sealLegacySpec, so its
//     decrypted content is hashed.
//
// With no spec file at all (2.0.5 to 2.0.8 uploaded older encrypted backups that way) the copy inside
// the archive is used, when it has the signed hash. A spec file that is there but does not match is
// always refused. encPath is set, and raw is nil, when the ciphertext matched: no password was needed.
func findSignedSpec(verDir string, manifest map[string]any, password string) (raw []byte, encPath string, err error) {
	want := str(manifest, "spec_sha256")
	plain, enc := filepath.Join(verDir, specName), filepath.Join(verDir, specEncName)
	hasPlain, hasEnc := isRegular(plain), isRegular(enc)
	if hasPlain {
		b, err := os.ReadFile(plain)
		if err != nil {
			return nil, "", err
		}
		if sha256Hex(b) == want {
			return b, "", nil
		}
	}
	if hasEnc {
		sum, err := sha256File(enc, nil)
		if err != nil {
			return nil, "", err
		}
		if sum == want {
			return nil, enc, nil
		}
		b, err := decryptSpec(enc, password)
		if errors.Is(err, crypt.ErrDamaged) {
			return nil, "", errSpecMismatch
		}
		if err != nil {
			return nil, "", err
		}
		if sha256Hex(b) == want {
			return b, "", nil
		}
	}
	if hasPlain || hasEnc {
		return nil, "", errSpecMismatch
	}
	b, err := specFromArchive(verDir, manifest, password)
	if err != nil {
		return nil, "", err
	}
	if sha256Hex(b) != want {
		return nil, "", errSpecMismatch
	}
	return b, "", nil
}

// anySpec is the spec of an unsigned backup the user agreed to trust: no hash to hold it to.
func anySpec(verDir string, manifest map[string]any, password string) ([]byte, error) {
	if p := filepath.Join(verDir, specEncName); isRegular(p) {
		return decryptSpec(p, password)
	}
	if p := filepath.Join(verDir, specName); isRegular(p) {
		return os.ReadFile(p)
	}
	return specFromArchive(verDir, manifest, password)
}

// sealLegacySpec writes container_spec.json.enc next to the plaintext spec of an encrypted backup made
// before 2.0.5, so the Cloud copy has a spec and no plaintext. The password may have been changed since
// that backup: the .enc is only written when password opens this archive and the spec inside it is
// byte for byte the one on disk. One backup never needs two passwords. The plaintext stays on the SSD.
func sealLegacySpec(verDir string, manifest map[string]any, password string) error {
	plain, enc := filepath.Join(verDir, specName), filepath.Join(verDir, specEncName)
	onDisk, err := os.ReadFile(plain)
	if err != nil {
		return err
	}
	inner, err := specFromArchive(verDir, manifest, password)
	if err != nil {
		return err
	}
	if !bytes.Equal(inner, onDisk) {
		return errSpecMismatch
	}
	tmp := enc + ".tmp"
	os.Remove(tmp)
	if err := encryptFile(plain, tmp, password, noCheck); err != nil {
		return fmt.Errorf("encrypt spec: %w", err)
	}
	if err := os.Rename(tmp, enc); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
