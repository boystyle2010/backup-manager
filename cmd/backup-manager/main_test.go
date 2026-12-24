package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/boystyle2010/backup-manager/internal/config"
)

func TestHealthcheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	if healthcheck("0.0.0.0:"+port) != 0 {
		t.Fatal("healthy server reported unhealthy")
	}
	srv.Close()
	if healthcheck("0.0.0.0:"+port) != 1 || healthcheck("no-port") != 1 {
		t.Fatal("down server reported healthy")
	}
}

func TestPrivateDirs(t *testing.T) {
	root := t.TempDir()
	cfg := config.Config{BackupRoot: filepath.Join(root, "bk"), RcloneConfig: filepath.Join(root, "rc", "rclone.conf")}
	if err := os.MkdirAll(filepath.Join(cfg.AppsDir(), "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := privateDirs(cfg); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{cfg.AppsDir(): 0o700, filepath.Join(root, "rc"): 0o700, cfg.BackupRoot: 0o755} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != want {
			t.Fatalf("%s: %v %v, want %v", p, fi.Mode(), err, want)
		}
	}
}
