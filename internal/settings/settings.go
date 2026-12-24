// Package settings is settings.json: defaults, load / save, validation of what the browser sends and the
// public view (secrets replaced by "<key>_set" flags). Kept as a JSON object so keys this version does
// not know survive a save (same as the Python server).
package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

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

// ErrDamaged means settings.json exists but cannot be trusted (unreadable, not a regular file,
// truncated, wrong JSON type, empty object, or a known key with the wrong type). It stays latched
// until the process exits: Update and Save will not replace the file with defaults.
var ErrDamaged = errors.New("settings.json damaged")

type Store struct {
	path    string
	mu      sync.Mutex
	damaged atomic.Bool
}

func NewStore(backupRoot string) *Store {
	return &Store{path: filepath.Join(backupRoot, "settings.json")}
}

// Damaged reports the latch, probing the file once if it is not latched yet.
func (st *Store) Damaged() bool {
	if st.damaged.Load() {
		return true
	}
	_, err := st.Load()
	return errors.Is(err, ErrDamaged)
}

// Load returns defaults only when the file is missing (ENOENT). Any other problem latches ErrDamaged.
// A partial object is valid only when it has at least one known key of the right type (an older file).
// A file of only unknown keys is damaged: it is not a settings document, and treating it as one would
// silently apply defaults (encryption off).
func (st *Store) Load() (S, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.loadLocked()
}

func (st *Store) loadLocked() (S, error) {
	if st.damaged.Load() {
		return nil, ErrDamaged
	}
	fi, err := os.Lstat(st.path)
	if err != nil {
		if os.IsNotExist(err) {
			return Defaults(), nil
		}
		st.damaged.Store(true)
		return nil, ErrDamaged
	}
	if !fi.Mode().IsRegular() {
		st.damaged.Store(true)
		return nil, ErrDamaged
	}
	b, err := os.ReadFile(st.path)
	if err != nil {
		st.damaged.Store(true)
		return nil, ErrDamaged
	}
	var data map[string]any
	if json.Unmarshal(b, &data) != nil || len(data) == 0 {
		st.damaged.Store(true)
		return nil, ErrDamaged
	}
	if !settingsTypesOK(data) {
		st.damaged.Store(true)
		return nil, ErrDamaged
	}
	out := Defaults()
	for k, v := range data {
		out[k] = v
	}
	return out, nil
}

// settingsTypesOK checks keys this version knows. Unknown keys are kept when at least one known key
// is present (forward compatible). A document with no known key is not a settings file.
// null is allowed only where the default is null (last_cloud_error). Numbers from JSON are float64.
func settingsTypesOK(data map[string]any) bool {
	defs := Defaults()
	known := 0
	for k, v := range data {
		def, ok := defs[k]
		if !ok {
			continue
		}
		known++
		if !settingTypeOK(def, v) {
			return false
		}
	}
	return known > 0
}

func settingTypeOK(def, v any) bool {
	if def == nil {
		_, str := v.(string)
		return v == nil || str
	}
	switch def.(type) {
	case bool:
		_, ok := v.(bool)
		return ok
	case string:
		_, ok := v.(string)
		return ok
	case int, int64, float64, json.Number:
		switch v.(type) {
		case float64, int, int64, json.Number:
			return true
		default:
			return false
		}
	case []any:
		_, ok := v.([]any)
		return ok
	default:
		return true
	}
}

func (st *Store) Save(s S) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, err := st.loadLocked(); err != nil {
		return err
	}
	return store.WriteJSON(st.path, map[string]any(s))
}

// Update loads, changes and saves under one lock (for server-managed keys such as last_cloud_sync).
// It does not write when the file is damaged.
func (st *Store) Update(fn func(S)) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	s, err := st.loadLocked()
	if err != nil {
		return err
	}
	fn(s)
	return store.WriteJSON(st.path, map[string]any(s))
}

// Change validates and saves a user edit under the same lock as Update, so a background job writing
// last_cloud_sync at the same moment cannot undo the edit (or the other way round).
func (st *Store) Change(fn func(cur S) (S, error)) (S, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	cur, err := st.loadLocked()
	if err != nil {
		return nil, err
	}
	next, err := fn(cur)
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
