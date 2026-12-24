package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestSanitize(t *testing.T) {
	cur := Defaults()
	cur["encryption_password"] = "old"
	ok := map[string]any{
		"retention_count": 5.0, "max_app_size_gb": 0.5, "schedule": " 30 3 * * 0 ", "backup_mode": "local_cloud",
		"excluded_auto_apps": []any{"b", "a", "a"}, "rclone_remote": "gdrive:Backups/", "rclone_bwlimit": "08:00,2M 23:00,off",
		"notify_telegram_chat": "@my_channel", "encryption_password": nil, "unknown_key": "ignored", "last_cloud_sync": 1.0,
	}
	out, err := Sanitize(ok, cur)
	if err != nil {
		t.Fatal(err)
	}
	if out["retention_count"] != 5 || out["schedule"] != "30 3 * * 0" || out["rclone_remote"] != "gdrive:Backups" {
		t.Fatalf("values: %v", out)
	}
	if l := out.Strings("excluded_auto_apps"); len(l) != 2 || l[0] != "a" || l[1] != "b" {
		t.Fatalf("excluded_auto_apps %v", l)
	}
	if out["encryption_password"] != "old" {
		t.Fatal("null must keep the stored password")
	}
	if _, set := out["unknown_key"]; set {
		t.Fatal("unknown keys must be ignored")
	}
	if _, set := out["last_cloud_sync"]; set && out["last_cloud_sync"] == 1.0 {
		t.Fatal("server-managed keys cannot be set by the client")
	}

	bad := []struct {
		body map[string]any
		msg  string
	}{
		{map[string]any{"retention_count": 0.0}, "retention_count: must be between 1 and 100"},
		{map[string]any{"max_app_size_gb": 0.05}, "max_app_size_gb: must be between 0.1 and 10000"},
		{map[string]any{"schedule": "61 * * * *"}, "schedule: invalid cron expression"},
		{map[string]any{"backup_mode": "ftp"}, "backup_mode: invalid value"},
		{map[string]any{"rclone_remote": "-x:y"}, "rclone_remote: use the form remote:folder"},
		{map[string]any{"rclone_remote": "a:\nb"}, "rclone_remote: use the form remote:folder"},
		{map[string]any{"excluded_auto_apps": []any{"../x"}}, "excluded_auto_apps: invalid list"},
		{map[string]any{"schedule_enabled": "yes"}, "schedule_enabled: expected true/false"},
		{map[string]any{"notify_telegram_token": "nope"}, "notify_telegram_token: looks wrong (123456:ABC...)"},
		{map[string]any{"notify_webhook_url": "file:///etc/passwd"}, "notify_webhook_url: must start with http:// or https://"},
		{map[string]any{"notify_ntfy_url": "javascript:alert(1)"}, "notify_ntfy_url: must start with http:// or https://"},
		{map[string]any{"rclone_bwlimit": "10M; rm -rf /"}, "rclone_bwlimit: use e.g. 10M, off, or 08:00,2M 23:00,off"},
		{map[string]any{"encryption_enabled": true, "encryption_password": ""}, "encryption_password: required when encryption is on"},
	}
	for _, c := range bad {
		_, err := Sanitize(c.body, Defaults())
		var v *ValidationError
		if !errors.As(err, &v) || err.Error() != c.msg {
			t.Errorf("%v: got %v, want %q", c.body, err, c.msg)
		}
	}
}

func TestPublicHidesSecrets(t *testing.T) {
	s := Defaults()
	s["encryption_password"] = "p"
	s["notify_telegram_token"] = "123:abc"
	p := Public(s)
	if _, ok := p["encryption_password"]; ok {
		t.Fatal("password leaked")
	}
	if _, ok := p["notify_telegram_token"]; ok {
		t.Fatal("token leaked")
	}
	if p["encryption_password_set"] != true || p["notify_telegram_token_set"] != true || p["notify_discord_webhook_set"] != false {
		t.Fatalf("flags %v", p)
	}
}

// A background job (Update) and a user edit (Change) at the same time both land.
func TestStoreConcurrentWrites(t *testing.T) {
	st := NewStore(t.TempDir())
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			st.Update(func(s S) { s["last_cloud_sync"] = fmt.Sprintf("t%d", i) })
		}(i)
		go func() {
			defer wg.Done()
			if _, err := st.Change(func(cur S) (S, error) { return Sanitize(map[string]any{"retention_count": 7.0}, cur) }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	s, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Int("retention_count", 0) != 7 || s.Str("last_cloud_sync") == "" {
		t.Fatalf("lost a write: %v", s)
	}
	if _, err := st.Change(func(cur S) (S, error) { return Sanitize(map[string]any{"retention_count": 0.0}, cur) }); err == nil {
		t.Fatal("invalid change saved")
	}
	got, err := st.Load()
	if err != nil || got.Int("retention_count", 0) != 7 {
		t.Fatal("a refused change was written", err)
	}
}

func TestMissingSettingsAreDefaults(t *testing.T) {
	st := NewStore(t.TempDir())
	s, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Bool("schedule_enabled") || !s.Bool("ha_schedule_enabled") || s.Int("retention_count", 0) != 5 || s.Bool("encryption_enabled") {
		t.Fatalf("defaults %v", s)
	}
	if st.Damaged() {
		t.Fatal("missing file is not damaged")
	}
}

func TestPartialSettingsKeepUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"retention_count":9,"username":123}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st := NewStore(dir)
	s, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Int("retention_count", 0) != 9 || !s.Bool("ha_schedule_enabled") || s.Bool("encryption_enabled") {
		t.Fatalf("partial merge %v", s)
	}
	if s["username"] != 123.0 {
		t.Fatalf("unknown key dropped: %v", s["username"])
	}
}

func TestDamagedSettingsStayLatched(t *testing.T) {
	cases := []struct {
		name string
		body string
		dir  bool
	}{
		{"truncated", "{", false},
		{"array", "[]", false},
		{"empty", "{}", false},
		{"null", "null", false},
		{"string", `"x"`, false},
		{"bad type", `{"schedule_enabled":"yes"}`, false},
		{"bad number", `{"retention_count":"5"}`, false},
		{"unknown only", `{"username":123}`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.json")
			if err := os.WriteFile(path, []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			st := NewStore(dir)
			if _, err := st.Load(); !errors.Is(err, ErrDamaged) {
				t.Fatalf("Load err %v", err)
			}
			if err := st.Update(func(s S) { s["retention_count"] = 1 }); err == nil {
				t.Fatal("Update wrote over a damaged file")
			}
			b, err := os.ReadFile(path)
			if err != nil || string(b) != c.body {
				t.Fatalf("file changed to %q (%v)", b, err)
			}
			// fixed on disk, still latched until restart
			if err := os.WriteFile(path, []byte(`{"retention_count":3}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := st.Load(); !errors.Is(err, ErrDamaged) {
				t.Fatal("latch cleared", err)
			}
		})
	}
	t.Run("directory", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "settings.json")
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
		st := NewStore(dir)
		if _, err := st.Load(); !errors.Is(err, ErrDamaged) {
			t.Fatal(err)
		}
	})
}

func TestPartialSettingsKeepDefaults(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"retention_count":9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st := NewStore(dir)
	s, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Int("retention_count", 0) != 9 || s.Str("backup_mode") != "local_cloud" || s.Bool("encryption_enabled") {
		t.Fatalf("%v", s)
	}
}
