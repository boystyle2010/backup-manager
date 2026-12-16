package parity

// The Python server is gone, but installs that ran it still have a BACKUP_ROOT it wrote. testdata/python-root.tar.gz
// is such a BACKUP_ROOT, made by the last Python server (v1.1.11) with TestMakePythonFixture (removed with the
// Python server; see git history, commit f7b46e2, to make it again):
//   - account admin / password1 with 2FA on, and a read API token
//   - settings (schedule, encryption password), per-app settings (excludes, pre_cmd)
//   - backup 1: gzip + AES-256-GCM (CBMENC1); backup 2: zstd, not encrypted
//   - history, signing keys, and a recovery key exported from it
// TestPythonFixture checks that the Go server takes all of it over.

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boystyle2010/backup-manager/internal/auth"
)

const fixtureData = "/tmp/cbm-pyfixture" // fixed: the manifests in the fixture name these mount paths

type pyFixture struct {
	TOTPSecret  string   `json:"totp_secret"`
	Token       string   `json:"token"`
	Versions    []string `json:"versions"`
	RecoveryKey string   `json:"recovery_key"`
}

func fixtureApp(t *testing.T) (*fakeDocker, string, string) {
	os.RemoveAll(fixtureData)
	t.Cleanup(func() { os.RemoveAll(fixtureData) })
	dir, single := appData(t, fixtureData)
	d := newFakeDocker(t)
	d.add("app1", "img", [2]string{dir, "/config"}, [2]string{single, "/c"})
	return d, dir, single
}

func untar(t *testing.T, archive, dst string) {
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dst, filepath.FromSlash(h.Name))
		if !strings.HasPrefix(p, dst+string(os.PathSeparator)) {
			t.Fatalf("bad name %q", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			os.MkdirAll(p, 0o700)
		case tar.TypeReg:
			os.MkdirAll(filepath.Dir(p), 0o700)
			w, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, h.FileInfo().Mode().Perm())
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(w, tr)
			w.Close()
		}
	}
}

func TestPythonFixture(t *testing.T) {
	var fx pyFixture
	b, err := os.ReadFile(filepath.Join(repoRoot, "tests", "parity", "testdata", "python-root.json"))
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(b, &fx)
	root := t.TempDir()
	untar(t, filepath.Join(repoRoot, "tests", "parity", "testdata", "python-root.tar.gz"), root)

	// account, 2FA and token
	g := startOn(t, root)
	if r := g.login("admin", "password1", nil); r.StatusCode != 401 || r.detail() != "totp_required" {
		t.Fatalf("login without code: %d %s", r.StatusCode, r.body)
	}
	// each 30 s step is usable once (the fixture records the last one used)
	last := int64(readJSONFile(t, filepath.Join(root, ".totp.json"))["last_step"].(float64))
	for time.Now().Unix()/30 <= last {
		time.Sleep(time.Second)
	}
	code, _ := auth.TOTPCode(fx.TOTPSecret, time.Now().Unix()/30)
	r := g.login("admin", "password1", map[string]any{"code": code})
	expect(t, r, 200, "login with the Python 2FA secret")
	c := r.sessionCookie().Value
	expect(t, g.get("/api/auth/security", cookie(c)), 200, "session")
	expect(t, g.get("/api/history", func(r *httpRequest) { r.Header.Set("Authorization", "Bearer "+fx.Token) }), 200, "Python API token")
	g.stop()

	// settings, history and both backups
	d, dir, single := fixtureApp(t)
	g = startDataOn(t, root, d, fixtureData)
	st := g.get("/api/overview").json(t)["settings"].(map[string]any)
	if st["schedule"] != "30 3 * * 0" || st["schedule_enabled"] != true || st["encryption_password_set"] != true {
		t.Fatalf("settings not kept: %v", st)
	}
	if got := g.versions("app1"); len(got) != 2 || got[0] != fx.Versions[0] || got[1] != fx.Versions[1] {
		t.Fatalf("versions %v, want %v", got, fx.Versions)
	}
	historyIs(t, g, "backup", "success")
	if s := g.run("POST", "/api/verify/run", nil); s["status"] != "completed" {
		t.Fatalf("verify Python backups: %v %v", s, g.get("/api/verify/report").json(t))
	}
	for _, v := range fx.Versions {
		mutate(t, dir, single)
		if s := g.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": v}); s["status"] != "completed" {
			t.Fatalf("restore Python backup %s: %v\n%s", v, s, g.log)
		}
		checkRestored(t, dir, single)
	}
	g.stop()

	// the Python recovery key on a fresh server
	g = startDataOn(t, t.TempDir(), d, fixtureData)
	expect(t, g.do("POST", "/api/recovery-key/import", map[string]any{"recovery_key": fx.RecoveryKey, "passphrase": "fixture passphrase"}), 200, "import Python recovery key")
	if g.get("/api/apps/app1/settings").json(t)["excludes"] == nil {
		t.Fatal("app settings not restored from the recovery key")
	}
}
