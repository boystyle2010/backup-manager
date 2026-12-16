package parity

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/boystyle2010/backup-manager/internal/safety"
)

// A backup made by one server restores and verifies on the other (same BACKUP_ROOT, signing key and
// password), both ways.
func TestCrossServerBackups(t *testing.T) {
	if os.Getenv("PARITY_PYTHON") == "" {
		t.Skip("set PARITY_PYTHON")
	}
	d := newFakeDocker(t)
	data := t.TempDir()
	dir, single := appData(t, data)
	d.add("app1", "img", [2]string{dir, "/config"}, [2]string{single, "/c"})
	root := t.TempDir()
	settings := map[string]any{"encryption_enabled": true, "encryption_password": "chung một mật khẩu"}
	appCfg := map[string]any{"excludes": []string{"cache"}, "pre_cmd": "echo dump > " + filepath.Join(dir, "dump.sql")}

	for _, pair := range [][2]string{{"python", "go"}, {"go", "python"}} {
		from, to := pair[0], pair[1]
		a := startDataOn(t, from, root, d, data)
		expect(t, a.do("POST", "/api/settings", settings), 200, from+" settings")
		expect(t, a.do("POST", "/api/apps/app1/settings", appCfg), 200, from+" app settings")
		if st := a.run("POST", "/api/backup/app1", nil); st["status"] != "completed" {
			t.Fatalf("%s backup: %v\n%s", from, st, a.log)
		}
		ver := a.versions("app1")[0]
		a.stop()

		b := startDataOn(t, to, root, d, data)
		if st := b.run("POST", "/api/verify/run", nil); st["status"] != "completed" {
			t.Fatalf("%s verifying %s backups: %v %v", to, from, st, b.get("/api/verify/report").json(t))
		}
		mutate(t, dir, single)
		if st := b.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver}); st["status"] != "completed" {
			t.Fatalf("%s restoring a %s backup: %v\n%s", to, from, st, b.log)
		}
		checkRestored(t, dir, single)
		b.stop()
		settings["compression"] = "zstd" // the second round also crosses zstd
		os.Remove(filepath.Join(dir, "dump.sql"))
	}
}

// Encrypted backups of older versions are "openssl enc -aes-256-cbc -pbkdf2" files: still restored.
func TestLegacyOpenSSLArchive(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not installed")
	}
	d := newFakeDocker(t)
	data := t.TempDir()
	dir, single := appData(t, data)
	d.add("app1", "img", [2]string{dir, "/config"}, [2]string{single, "/c"})
	s := startData(t, d, data)
	expect(t, s.do("POST", "/api/apps/app1/settings", map[string]any{"excludes": []string{"cache"},
		"pre_cmd": "echo dump > " + filepath.Join(dir, "dump.sql")}), 200, "app settings")
	s.run("POST", "/api/backup/app1", nil)
	ver := s.versions("app1")[0]
	vdir := filepath.Join(s.root, "apps", "app1", ver)

	// turn it into an old-style encrypted backup
	plain, enc := filepath.Join(vdir, "appdata.tar.gz"), filepath.Join(vdir, "appdata.tar.gz.enc")
	cmd := exec.Command("openssl", "enc", "-aes-256-cbc", "-salt", "-pbkdf2", "-in", plain, "-out", enc, "-pass", "env:P")
	cmd.Env = append(os.Environ(), "P=old password")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("openssl: %v %s", err, out)
	}
	os.Remove(plain)
	mfPath := filepath.Join(vdir, "manifest.json")
	var mf map[string]any
	b, _ := os.ReadFile(mfPath)
	json.Unmarshal(b, &mf)
	f, _ := os.Open(enc)
	h := sha256.New()
	io.Copy(h, f)
	f.Close()
	mf["archive_file"], mf["encrypted"], mf["sha256"] = "appdata.tar.gz.enc", true, hex.EncodeToString(h.Sum(nil))
	delete(mf, "encryption")
	signer, err := safety.NewSigner(filepath.Join(s.root, ".manifest_keys"))
	if err != nil {
		t.Fatal(err)
	}
	mf["sig"] = signer.Sign(mf)
	b, _ = json.Marshal(mf)
	os.WriteFile(mfPath, b, 0o600)

	expect(t, s.do("POST", "/api/settings", map[string]any{"encryption_password": "wrong password"}), 200, "settings")
	if st := s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver}); st["detail"] != "Giải mã thất bại: Sai mật khẩu!" {
		t.Fatalf("legacy, wrong password: %v\n%s", st, s.log)
	}
	expect(t, s.do("POST", "/api/settings", map[string]any{"encryption_password": "old password"}), 200, "settings")
	if st := s.run("POST", "/api/verify/run", nil); st["status"] != "completed" {
		t.Fatalf("legacy verify: %v %v", st, s.get("/api/verify/report").json(t))
	}
	mutate(t, dir, single)
	if st := s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver}); st["status"] != "completed" {
		t.Fatalf("legacy restore: %v\n%s", st, s.log)
	}
	checkRestored(t, dir, single)
}
