package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boystyle2010/backup-manager/internal/config"
	"github.com/boystyle2010/backup-manager/internal/settings"
)

func TestMountOwnerIsExact(t *testing.T) {
	e := &Engine{Cfg: config.Config{BackupRoot: t.TempDir()}}
	const appdata = "/DATA/AppData"
	if e.ShouldBackupMount(appdata+"/backup-manager/config", "backup", nil) {
		t.Fatal("app backup must not match folder backup-manager")
	}
	if !e.ShouldBackupMount(appdata+"/immich", "immich-server", []string{"immich"}) {
		t.Fatal("compose project immich should be allowed")
	}
	if e.ShouldBackupMount(appdata+"/immich", "immich-server", nil) {
		t.Fatal("without the compose label the folder immich is someone else's")
	}
	if !e.ShouldBackupMount(appdata+"/immich-server/db", "immich-server", nil) {
		t.Fatal("exact container name")
	}
	if composeAliases(map[string]string{"com.docker.compose.project": "foo/bar"}) != nil {
		t.Fatal("a project name with a slash is not a path segment")
	}
	if e.ShouldBackupMount("/var/run/docker.sock", "app", nil) {
		t.Fatal("docker.sock")
	}
	if e.ShouldBackupMount("/DATA", "app", nil) || e.ShouldBackupMount("/var/lib/docker/volumes/x/_data", "app", nil) == false {
		t.Fatal("volume mount should still be eligible")
	}
}

func TestBackupRefusesSelfEmptyPasswordAndBadKeys(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".manifest_keys"), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := settings.NewStore(root)
	e, err := New(config.Config{BackupRoot: root, SelfContainer: "backup-manager"}, st, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Signer.Damaged() {
		t.Fatal("empty key list must not mint a new key")
	}
	b, _ := os.ReadFile(filepath.Join(root, ".manifest_keys"))
	if string(b) != "[]" {
		t.Fatalf("key file overwritten: %s", b)
	}
	run := e.Tasks.Claim("backup", "t", "", 1)
	_, err = e.BackupApp(run, "someapp", true)
	if err == nil || !strings.Contains(err.Error(), "keys_damaged") {
		t.Fatal(err)
	}
	run.Finish()

	root2 := t.TempDir()
	st2 := settings.NewStore(root2)
	e2, err := New(config.Config{BackupRoot: root2, SelfContainer: "backup-manager"}, st2, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	run = e2.Tasks.Claim("backup", "t", "", 1)
	_, err = e2.BackupApp(run, "backup-manager", true)
	if err == nil || !strings.Contains(err.Error(), "Backup Manager") {
		t.Fatal(err)
	}
	run.Finish()
	if err := st2.Update(func(s settings.S) {
		s["encryption_enabled"] = true
		s["encryption_password"] = ""
	}); err != nil {
		t.Fatal(err)
	}
	run = e2.Tasks.Claim("backup", "t", "", 1)
	_, err = e2.BackupApp(run, "someapp", true)
	var skip *SkipError
	if err == nil || errors.As(err, &skip) {
		t.Fatalf("empty password: %v", err)
	}
	run.Finish()
	if ents, _ := os.ReadDir(filepath.Join(root2, "apps")); len(ents) != 0 {
		t.Fatalf("version dir created: %v", ents)
	}
}
