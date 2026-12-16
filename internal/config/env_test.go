package config

import (
	"reflect"
	"testing"
)

func TestFromEnv(t *testing.T) {
	t.Setenv("RESTORE_ROOTS", " /DATA/ , relative, /, /srv/apps")
	t.Setenv("EMBED_ORIGINS", "https://home.lan, javascript:alert(1) http://10.0.0.2:8080")
	t.Setenv("ADMIN_USER", "  ")
	t.Setenv("UPDATE_CHECK", "0")
	t.Setenv("AUTH_DISABLED", " TRUE ")
	c := FromEnv()
	if !reflect.DeepEqual(c.RestoreRoots, []string{"/DATA", "/srv/apps"}) {
		t.Errorf("restore roots %v", c.RestoreRoots)
	}
	if c.EmbedOrigins != "https://home.lan http://10.0.0.2:8080" {
		t.Errorf("embed origins %q", c.EmbedOrigins)
	}
	if c.AdminUser != "admin" || c.UpdateCheck || !c.AuthDisabled {
		t.Errorf("%+v", c)
	}
	if c.BackupRoot != "/DATA/Backups" || c.AppsDir() != "/DATA/Backups/apps" || c.DockerHost != "unix:///var/run/docker.sock" {
		t.Errorf("defaults %+v", c)
	}
}
