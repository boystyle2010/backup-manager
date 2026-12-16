// Package settings is settings.json: defaults, load / save, validation of what the browser sends and the
// public view (secrets replaced by "<key>_set" flags). Kept as a JSON object so keys this version does
// not know survive a save (same as the Python server).
package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/boystyle2010/backup-manager/internal/store"
)

// S is one settings object. Numbers read from JSON are float64.
type S map[string]any

func Defaults() S {
	return S{
		"ha_schedule_enabled": true, "ha_schedule": "30 3 * * 0", "ha_auto_clean": true,
		"excluded_auto_apps": []any{}, "backup_mode": "local_cloud", "schedule": "0 3 * * *",
		"schedule_enabled": false, "retention_count": 5, "max_app_size_gb": 10.0, "min_free_ssd_gb": 5.0,
		"encryption_enabled": false, "encryption_password": "", "rclone_remote": "gdrive:CasaOS_Backups",
		"last_cloud_sync": "Chưa đồng bộ", "last_cloud_error": nil,
		"retention_mode": "count", "gfs_daily": 7, "gfs_weekly": 4, "gfs_monthly": 6,
		"cloud_retention_count": 0, "compression": "gzip", "rclone_bwlimit": "", "rclone_remote_2": "",
		"last_cloud_error_2": nil,
		"verify_enabled":     false, "verify_schedule": "0 5 * * 0", "verify_cloud": true, "verify_extract": true,
		"notify_on": "errors", "notify_lang": "vi", "notify_telegram_token": "", "notify_telegram_chat": "",
		"notify_ntfy_url": "", "notify_ntfy_token": "", "notify_discord_webhook": "", "notify_webhook_url": "",
	}
}

// ---- typed getters (JSON numbers are float64; Python files may hold ints or floats) ----

func (s S) Str(k string) string {
	v, _ := s[k].(string)
	return v
}

func (s S) Bool(k string) bool {
	v, _ := s[k].(bool)
	return v
}

func (s S) Float(k string, def float64) float64 {
	switch v := s[k].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case json.Number:
		f, err := v.Float64()
		if err == nil {
			return f
		}
	}
	return def
}

func (s S) Int(k string, def int) int { return int(s.Float(k, float64(def))) }

func (s S) Strings(k string) []string {
	var out []string
	switch v := s[k].(type) {
	case []any:
		for _, x := range v {
			if str, ok := x.(string); ok {
				out = append(out, str)
			}
		}
	case []string:
		out = append(out, v...)
	}
	return out
}

// Remote returns rclone_remote (trimmed, no trailing "/").
func (s S) Remote() string { return strings.TrimRight(strings.TrimSpace(s.Str("rclone_remote")), "/") }

// Remotes = primary + optional mirror, without duplicates.
func (s S) Remotes() []string {
	var out []string
	for _, k := range []string{"rclone_remote", "rclone_remote_2"} {
		r := strings.TrimRight(strings.TrimSpace(s.Str(k)), "/")
		if r != "" && (len(out) == 0 || out[0] != r) {
			out = append(out, r)
		}
	}
	return out
}

func (s S) Copy() S {
	out := make(S, len(s))
	for k, v := range s {
		out[k] = v
	}
	return out
}

// ---- store ----

type Store struct {
	path string
	mu   sync.Mutex
}

func NewStore(backupRoot string) *Store {
	return &Store{path: filepath.Join(backupRoot, "settings.json")}
}

func (st *Store) Load() S {
	out := Defaults()
	b, err := os.ReadFile(st.path)
	if err != nil {
		return out
	}
	var data map[string]any
	if json.Unmarshal(b, &data) != nil || data == nil {
		return out
	}
	for k, v := range data {
		out[k] = v
	}
	return out
}

func (st *Store) Save(s S) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	return store.WriteJSON(st.path, map[string]any(s))
}

// Update loads, changes and saves under one lock (for server-managed keys such as last_cloud_sync).
func (st *Store) Update(fn func(S)) {
	st.mu.Lock()
	defer st.mu.Unlock()
	s := st.Load()
	fn(s)
	_ = store.WriteJSON(st.path, map[string]any(s))
}

// Change validates and saves a user edit under the same lock as Update, so a background job writing
// last_cloud_sync at the same moment cannot undo the edit (or the other way round).
func (st *Store) Change(fn func(cur S) (S, error)) (S, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	next, err := fn(st.Load())
	if err != nil {
		return nil, err
	}
	if err := store.WriteJSON(st.path, map[string]any(next)); err != nil {
		return nil, err
	}
	return next, nil
}

// ---- public view ----

var (
	secretKeys = []string{"encryption_password"}
	// NotifySecrets are never sent to the browser.
	NotifySecrets = []string{"notify_telegram_token", "notify_ntfy_token", "notify_discord_webhook", "notify_webhook_url"}
)

// Public removes secrets and adds "<key>_set" flags.
func Public(s S) S {
	out := s.Copy()
	for _, k := range append(append([]string{}, secretKeys...), NotifySecrets...) {
		delete(out, k)
		out[k+"_set"] = truthy(s[k])
	}
	return out
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case bool:
		return x
	case float64:
		return x != 0
	}
	return true
}
