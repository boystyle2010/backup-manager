// Package engine does the work behind the API: backup, restore, verify, retention, Cloud (rclone)
// and the catalog of snapshots. It never touches HTTP; long jobs run as one task at a time (tasks.go).
package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/boystyle2010/backup-manager/internal/config"
	"github.com/boystyle2010/backup-manager/internal/docker"
	"github.com/boystyle2010/backup-manager/internal/history"
	"github.com/boystyle2010/backup-manager/internal/notify"
	"github.com/boystyle2010/backup-manager/internal/rclone"
	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/schedule"
	"github.com/boystyle2010/backup-manager/internal/settings"
	"github.com/boystyle2010/backup-manager/internal/store"
)

// AppDataDir is where CasaOS keeps app data (used for the overview size and the mount owner rule).
const AppDataDir = "/DATA/AppData"

type Engine struct {
	Cfg      config.Config
	Settings *settings.Store
	Docker   *docker.Client
	Rclone   rclone.R
	Hist     *history.History
	Signer   *safety.Signer
	Sched    *schedule.Scheduler
	Tasks    *Tasks

	cacheMu, reportMu, appsMu sync.Mutex
	sizes                     sizeCache
	retMu                     sync.Mutex
	retDirty                  bool
	retLoop                   bool
}

func New(cfg config.Config, st *settings.Store, hist *history.History, dk *docker.Client) (*Engine, error) {
	signer, err := safety.NewSigner(filepath.Join(cfg.BackupRoot, ".manifest_keys"))
	if err != nil {
		return nil, err
	}
	e := &Engine{Cfg: cfg, Settings: st, Docker: dk, Rclone: rclone.R{ConfigPath: cfg.RcloneConfig}, Hist: hist,
		Signer: signer, Tasks: NewTasks()}
	if err := removeTree(e.stagingDir()); err != nil { // downloads that a crash or power loss cut off
		logf("[cloud] could not delete %s: %v", e.stagingDir(), err)
	}
	e.sizes.m = map[string]sizeEntry{}
	e.sizes.busy = map[string]bool{}
	return e, nil
}

func (e *Engine) appsDir() string         { return e.Cfg.AppsDir() }
func (e *Engine) file(name string) string { return filepath.Join(e.Cfg.BackupRoot, name) }
func (e *Engine) verDir(app, ver string) string {
	return filepath.Join(e.appsDir(), app, ver)
}

// ---- errors ----

// UserError is shown to the user (Python raised HTTPException with this status / detail).
type UserError struct {
	Status int
	Msg    string
}

func (u *UserError) Error() string { return u.Msg }

func userErr(status int, format string, a ...any) error {
	return &UserError{status, fmt.Sprintf(format, a...)}
}

// CancelError: the user pressed Cancel.
type CancelError struct{ Msg string }

func (c *CancelError) Error() string { return c.Msg }

const cancelMsg = "Đã hủy tiến trình theo yêu cầu người dùng"

// SkipError: the app was skipped (too big, SSD full); the batch goes on.
type SkipError struct{ Msg string }

func (s *SkipError) Error() string { return s.Msg }

func isCancel(err error) bool {
	var c *CancelError
	return errors.As(err, &c)
}

func isNoSpace(err error) bool { return errors.Is(err, syscall.ENOSPC) }

// KeysDamagedDetail is the API/task text when .manifest_keys cannot be read.
// Do not tell the user to delete it: a missing file mints a new key and old signatures stop verifying.
const KeysDamagedDetail = "keys_damaged: file .manifest_keys bị hỏng. Sửa file hoặc nhập khoá khôi phục. Đừng xoá file này — thiếu file sẽ tạo khoá mới và chữ ký cũ hết hiệu lực."

func errKeysDamaged() error { return &UserError{503, KeysDamagedDetail} }

// ---- small helpers ----

// readManifest reads a manifest.json, keeping numbers as written (json.Number).
func readManifest(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeObject(b)
}

func decodeObject(b []byte) (map[string]any, error) {
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("not an object")
	}
	return m, nil
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func num(v any) float64 {
	switch x := v.(type) {
	case json.Number:
		f, _ := x.Float64()
		return f
	case float64:
		return x
	case int:
		return float64(x)
	}
	return 0
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		return num(x) != 0
	case float64:
		return x != 0
	}
	return true
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func cutEnd(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[len(r)-n:])
	}
	return s
}

func nowStr() string { return time.Now().Format("2006-01-02 15:04:05") }

func writeJSON(path string, v any) error { return store.WriteJSON(path, v) }

func logf(format string, a ...any) { log.Printf(format, a...) }

// notifyEvent sends a notification in the background when the user's rule allows it.
func (e *Engine) notifyEvent(level, titleKey, message, event string, extra map[string]any) {
	st, err := e.Settings.Load()
	if err != nil || !notify.ShouldSend(st, level) {
		return
	}
	go notify.Send(st, notify.T(st, titleKey), message, level, event, extra)
}

// Notify is notifyEvent for other packages (the HTTP layer: blocked IPs).
func (e *Engine) Notify(level, titleKey, message, event string, extra map[string]any) {
	e.notifyEvent(level, titleKey, message, event, extra)
}

// ---- per-app settings (apps_config.json) ----

func (e *Engine) LoadAppsConfig() map[string]safety.AppSettings {
	out := map[string]safety.AppSettings{}
	var raw map[string]json.RawMessage
	if store.ReadJSON(e.file("apps_config.json"), &raw) != nil {
		return out
	}
	for k, v := range raw {
		if !safety.IsSafeName(k) {
			continue
		}
		var a safety.AppSettings
		if json.Unmarshal(v, &a) == nil {
			if a.Excludes == nil {
				a.Excludes = []string{}
			}
			out[k] = a
		}
	}
	return out
}

func (e *Engine) AppConfig(app string) safety.AppSettings {
	if a, ok := e.LoadAppsConfig()[app]; ok {
		return a
	}
	return safety.AppSettings{Excludes: []string{}}
}

// SaveAppsConfig writes apps_config.json.
func (e *Engine) SaveAppsConfig(all map[string]safety.AppSettings) error {
	e.appsMu.Lock()
	defer e.appsMu.Unlock()
	return writeJSON(e.file("apps_config.json"), all)
}
