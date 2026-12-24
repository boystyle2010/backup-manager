// Package config reads the environment variables documented in docker-compose.yml.
package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type Config struct {
	Addr          string // LISTEN_ADDR, default 0.0.0.0:8095
	Version       string // APP_VERSION
	BackupRoot    string // BACKUP_ROOT
	WebRoot       string // WEB_ROOT: serve the UI from disk instead of the embedded copy ("" = embedded)
	RcloneConfig  string // RCLONE_CONFIG
	DockerHost    string // DOCKER_HOST (default unix:///var/run/docker.sock)
	SelfContainer string // SELF_CONTAINER_NAME
	AdminUser     string // ADMIN_USER
	AdminPass     string // ADMIN_PASS
	AuthDisabled  bool   // AUTH_DISABLED
	TrustedProxy  string // TRUSTED_PROXIES (raw, parsed by auth)
	ProxyHeader   string // TRUSTED_PROXY_HEADER: the one client IP header those proxies set ("" = none)
	EmbedOrigins  string // EMBED_ORIGINS, cleaned: space separated http(s) origins
	UpdateCheck   bool   // UPDATE_CHECK
	RestoreRoots  []string
	LockSeconds   int // LOGIN_LOCK_SECONDS: how long 3 failed sign-ins lock an IP (default 300)
}

var truthy = map[string]bool{"1": true, "true": true, "yes": true, "on": true}

var originRe = regexp.MustCompile(`^https?://[A-Za-z0-9.:\-\[\]]+$`)

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

// FromEnv builds the configuration the same way app/main.py and app/auth.py do.
func FromEnv() Config {
	c := Config{
		Addr:          env("LISTEN_ADDR", "0.0.0.0:8095"),
		Version:       env("APP_VERSION", "dev"),
		BackupRoot:    env("BACKUP_ROOT", "/DATA/Backups"),
		WebRoot:       os.Getenv("WEB_ROOT"),
		RcloneConfig:  env("RCLONE_CONFIG", "/root/.config/rclone/rclone.conf"),
		DockerHost:    env("DOCKER_HOST", "unix:///var/run/docker.sock"),
		SelfContainer: env("SELF_CONTAINER_NAME", "backup-manager"),
		AdminUser:     strings.TrimSpace(env("ADMIN_USER", "admin")),
		AdminPass:     os.Getenv("ADMIN_PASS"),
		AuthDisabled:  truthy[strings.ToLower(strings.TrimSpace(os.Getenv("AUTH_DISABLED")))],
		TrustedProxy:  os.Getenv("TRUSTED_PROXIES"),
		ProxyHeader:   os.Getenv("TRUSTED_PROXY_HEADER"),
	}
	c.LockSeconds, _ = strconv.Atoi(os.Getenv("LOGIN_LOCK_SECONDS"))
	if c.AdminUser == "" {
		c.AdminUser = "admin"
	}
	switch env("UPDATE_CHECK", "1") {
	case "0", "false", "no":
	default:
		c.UpdateCheck = true
	}
	var origins []string
	for _, o := range strings.Fields(strings.ReplaceAll(os.Getenv("EMBED_ORIGINS"), ",", " ")) {
		if originRe.MatchString(o) {
			origins = append(origins, o)
		}
	}
	c.EmbedOrigins = strings.Join(origins, " ")
	for _, p := range strings.Split(env("RESTORE_ROOTS", "/DATA,/var/lib/docker/volumes"), ",") {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(p, "/") && len(p) > 1 {
			c.RestoreRoots = append(c.RestoreRoots, strings.TrimRight(p, "/"))
		}
	}
	return c
}

// AppsDir is BACKUP_ROOT/apps.
func (c Config) AppsDir() string { return filepath.Join(c.BackupRoot, "apps") }
