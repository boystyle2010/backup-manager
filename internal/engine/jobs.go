package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/schedule"
	"github.com/boystyle2010/backup-manager/internal/settings"
)

// RestoreJob runs a restore task with history and notification.
func (e *Engine) RestoreJob(run *Run, req RestoreRequest) {
	defer run.Finish()
	started := time.Now()
	where := "SSD"
	if req.Source == "cloud" {
		where = "Cloud"
	}
	label := fmt.Sprintf("Khôi phục %s (%s) từ %s", req.App, req.Version, where)
	msg, err := e.Restore(run, req)
	if err == nil {
		e.Hist.Add("restore", "success", label, started, msg, "manual",
			[]map[string]any{{"app": req.App, "ok": true, "version": req.Version}}, 0)
		e.notifyEvent("ok", "restore_ok", msg, "restore", map[string]any{"app": req.App, "version": req.Version})
		return
	}
	var ue *UserError
	status := "error"
	switch {
	case errors.As(err, &ue) && ue.Status == 409:
		status = "needs_confirm"
	case run.State().Status == "cancelled":
		status = "cancelled"
	}
	e.Hist.Add("restore", status, label, started, err.Error(), "manual",
		[]map[string]any{{"app": req.App, "ok": false, "version": req.Version, "reason": err.Error()}}, 0)
	if status == "error" {
		e.notifyEvent("error", "restore_fail", label+": "+err.Error(), "restore", map[string]any{"app": req.App, "version": req.Version})
	}
}

// ReloadScheduler sets the cron jobs from the settings.
func (e *Engine) ReloadScheduler() {
	if e.Sched == nil {
		return
	}
	st, err := e.Settings.Load()
	if err != nil {
		return
	}
	var jobs []schedule.Job
	if st.Bool("schedule_enabled") && st.Str("schedule") != "" {
		jobs = append(jobs, schedule.Job{ID: "auto_backup_all", Expr: st.Str("schedule"), Run: func() {
			if run := e.Tasks.Claim("backup", "Đang chuẩn bị...", "", 5); run != nil {
				e.RunBackup(run, BackupTarget{Auto: true}, true)
			}
		}})
	}
	if st.Bool("ha_schedule_enabled") && st.Str("ha_schedule") != "" {
		jobs = append(jobs, schedule.Job{ID: "auto_backup_ha", Expr: st.Str("ha_schedule"), Run: func() {
			if run := e.Tasks.Claim("backup", "Đang chuẩn bị...", "", 5); run != nil {
				e.RunBackup(run, BackupTarget{Names: []string{"homeassistant"}}, true)
			}
		}})
	}
	if st.Bool("verify_enabled") && st.Str("verify_schedule") != "" {
		jobs = append(jobs, schedule.Job{ID: "verify", Expr: st.Str("verify_schedule"), Run: func() {
			if run := e.Tasks.Claim("verify", "Đang kiểm tra bản sao lưu...", "Đang chuẩn bị...", 2); run != nil {
				e.Verify(run, "schedule")
			}
		}})
	}
	for _, err := range e.Sched.Reload(jobs) {
		logf("Lỗi cấu hình Cron: %v", err)
	}
}

// ScheduleNext: {job id: next run}.
func (e *Engine) ScheduleNext() map[string]string {
	if e.Sched == nil {
		return map[string]string{}
	}
	return e.Sched.Next()
}

// ---- recovery key ----

// ExportRecoveryKey: rclone.conf (Google Drive token ...), settings, signing keys and app settings,
// always encrypted with the passphrase.
func (e *Engine) ExportRecoveryKey(passphrase string) (string, error) {
	conf := ""
	if b, err := os.ReadFile(e.Cfg.RcloneConfig); err == nil {
		conf = string(b)
	}
	keys := []any{}
	for _, k := range e.Signer.Keys() {
		keys = append(keys, k)
	}
	st, err := e.Settings.Load()
	if err != nil {
		return "", err
	}
	apps := map[string]any{}
	for k, v := range e.LoadAppsConfig() {
		apps[k] = v
	}
	return safety.EncryptRecoveryKey(map[string]any{
		"rclone_conf": conf, "settings": map[string]any(st), "manifest_keys": keys, "apps_config": apps,
	}, passphrase)
}

// ImportRecoveryKey restores what a recovery key holds. A ValidationError message is shown as is.
func (e *Engine) ImportRecoveryKey(raw, passphrase string) error {
	data, err := safety.DecryptRecoveryKey(raw, passphrase)
	if err != nil {
		return err
	}
	var conf string
	if v := data["rclone_conf"]; truthy(v) {
		if conf, err = safety.ValidRcloneConf(v); err != nil {
			return err
		}
	}
	var newSettings settings.S
	if s, ok := data["settings"].(map[string]any); ok {
		cur, lerr := e.Settings.Load()
		if lerr != nil {
			return lerr
		}
		if newSettings, err = settings.Sanitize(s, cur); err != nil {
			return err
		}
	}
	var newApps map[string]safety.AppSettings
	if a, ok := data["apps_config"].(map[string]any); ok {
		newApps = map[string]safety.AppSettings{}
		for k, v := range a {
			if !safety.IsSafeName(k) {
				continue
			}
			m, _ := v.(map[string]any)
			as, _, err := safety.SanitizeAppSettings(m)
			if err != nil {
				return err
			}
			newApps[k] = as
		}
	}
	if conf != "" {
		if err := writeRcloneConf(e.Cfg.RcloneConfig, conf); err != nil {
			return err
		}
	}
	if newSettings != nil {
		if err := e.Settings.Save(newSettings); err != nil {
			return err
		}
		e.ReloadScheduler()
	}
	if newApps != nil {
		if err := e.SaveAppsConfig(newApps); err != nil {
			return err
		}
	}
	return e.Signer.AddKeys(data["manifest_keys"])
}

func writeRcloneConf(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// SaveRcloneConf writes rclone.conf (0600).
func (e *Engine) SaveRcloneConf(text string) error { return writeRcloneConf(e.Cfg.RcloneConfig, text) }

// RcloneConf returns the text of rclone.conf ("" when none).
func (e *Engine) RcloneConf() string {
	b, err := os.ReadFile(e.Cfg.RcloneConfig)
	if err != nil {
		return ""
	}
	return string(b)
}
