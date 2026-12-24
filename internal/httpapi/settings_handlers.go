package httpapi

import (
	"errors"
	"net/http"
	"sort"
	"strconv"

	"github.com/boystyle2010/backup-manager/internal/engine"
	"github.com/boystyle2010/backup-manager/internal/notify"
	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/settings"
	"github.com/boystyle2010/backup-manager/internal/update"
)

func (s *Server) settingsRoutes() {
	m := s.mux
	m.HandleFunc("POST /api/settings", s.saveSettings)
	m.HandleFunc("GET /api/apps/{app}/settings", func(w http.ResponseWriter, r *http.Request) {
		app := r.PathValue("app")
		if !safeSeg(w, app) {
			return
		}
		st, err := s.eng.Settings.Load()
		if err != nil {
			fail(w, 503, err.Error())
			return
		}
		out := appSettingsJSON(s.eng.AppConfig(app), !contains(st.Strings("excluded_auto_apps"), app))
		image := ""
		if ct, err := s.eng.Docker.Inspect(r.Context(), app); err == nil {
			image = ct.Image()
		}
		builtin := engine.BuiltinExcludes(app, image)
		if builtin == nil {
			builtin = []string{}
		}
		out["builtin_excludes"] = builtin // always skipped for this app, on top of "excludes"
		writeJSON(w, 200, out)
	})
	m.HandleFunc("POST /api/apps/{app}/settings", s.saveAppSettings)
	m.HandleFunc("POST /api/notify/test", func(w http.ResponseWriter, _ *http.Request) {
		st, err := s.eng.Settings.Load()
		if err != nil {
			fail(w, 503, err.Error())
			return
		}
		if len(notify.Channels(st)) == 0 {
			fail(w, 400, "no_channels")
			return
		}
		writeJSON(w, 200, map[string]any{"results": notify.Send(st, notify.T(st, "test"), notify.T(st, "test_body"), "ok", "test", nil)})
	})
	m.HandleFunc("GET /api/update/check", func(w http.ResponseWriter, r *http.Request) {
		out, err := s.update.Check(queryBool(r, "force"))
		if errors.Is(err, update.ErrFailed) {
			fail(w, 502, "update_check_failed")
			return
		}
		writeJSON(w, 200, out)
	})
	m.HandleFunc("POST /api/recovery-key/export", func(w http.ResponseWriter, r *http.Request) {
		b := readBody(r)
		pass := b.str("passphrase", true, "")
		account := b.str("password", false, "")
		if b.invalid(w) {
			return
		}
		if n := len([]rune(pass)); n < 8 || n > 256 {
			fail(w, 400, "Cụm mật khẩu bảo vệ khoá cần ít nhất 8 ký tự")
			return
		}
		if !s.confirmAccount(w, r, account) {
			return
		}
		key, err := s.eng.ExportRecoveryKey(pass)
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]string{"recovery_key": key})
	})
	m.HandleFunc("POST /api/recovery-key/import", func(w http.ResponseWriter, r *http.Request) {
		b := readBody(r)
		key, pass := b.str("recovery_key", true, ""), b.str("passphrase", false, "")
		accountPass := b.str("password", false, "")
		if b.invalid(w) {
			return
		}
		// Import rewrites the signing keys. Same bar as export, except AUTH_DISABLED (no password to check).
		if !s.confirmAccount(w, r, accountPass) {
			return
		}
		if err := s.eng.ImportRecoveryKey(key, pass); err != nil {
			var ve *safety.ValidationError
			var se *settings.ValidationError
			if errors.As(err, &ve) || errors.As(err, &se) {
				fail(w, 400, "Khóa khôi phục không hợp lệ: "+err.Error())
			} else {
				fail(w, 400, "Khóa khôi phục không hợp lệ")
			}
			return
		}
		s.eng.RefreshCloudCache(r.Context())
		writeJSON(w, 200, map[string]any{"status": "restored", "remotes": s.eng.Rclone.Remotes()})
	})
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	if b.bad {
		fail(w, 400, "Dữ liệu không hợp lệ")
		return
	}
	cur, err := s.eng.Settings.Load()
	if err != nil {
		fail(w, 503, err.Error())
		return
	}
	if encryptionTouched(b.m, cur) {
		pw := ""
		if v, ok := b.m["password"]; ok && v != nil {
			s, isStr := v.(string)
			if !isStr {
				fail(w, 400, "bad_password")
				return
			}
			pw = s
		}
		if !s.confirmAccount(w, r, pw) {
			return
		}
	}
	st, err := s.eng.Settings.Change(func(cur settings.S) (settings.S, error) { return settings.Sanitize(b.m, cur) })
	var verr *settings.ValidationError
	if errors.As(err, &verr) {
		fail(w, 400, err.Error())
		return
	} else if err != nil {
		fail(w, 500, err.Error())
		return
	}
	s.eng.ReloadScheduler()
	s.eng.ScheduleRetention()
	writeJSON(w, 200, map[string]any{"status": "saved", "settings": settings.Public(st)})
}

func appSettingsJSON(a safety.AppSettings, auto bool) map[string]any {
	ex := a.Excludes
	if ex == nil {
		ex = []string{}
	}
	return map[string]any{"stop_during_backup": a.StopDuringBackup, "excludes": ex, "pre_cmd": a.PreCmd,
		"post_cmd": a.PostCmd, "retention_count": a.RetentionCount, "auto": auto}
}

func (s *Server) saveAppSettings(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app")
	if !safeSeg(w, app) {
		return
	}
	b := readBody(r)
	if b.bad {
		fail(w, 400, "Dữ liệu không hợp lệ")
		return
	}
	cfg, auto, err := safety.SanitizeAppSettings(b.m)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	all := s.eng.LoadAppsConfig()
	if cfg.IsDefault() {
		delete(all, app)
	} else {
		all[app] = cfg
	}
	if err := s.eng.SaveAppsConfig(all); err != nil {
		fail(w, 500, err.Error())
		return
	}
	if err := s.eng.Settings.Update(func(st settings.S) {
		ex := map[string]bool{}
		for _, x := range st.Strings("excluded_auto_apps") {
			ex[x] = true
		}
		if auto {
			delete(ex, app)
		} else {
			ex[app] = true
		}
		list := []any{}
		for _, x := range sorted(ex) {
			list = append(list, x)
		}
		st["excluded_auto_apps"] = list
	}); err != nil {
		fail(w, 500, err.Error())
		return
	}
	s.eng.ScheduleRetention()
	writeJSON(w, 200, map[string]any{"ok": true, "settings": appSettingsJSON(cfg, auto)})
}

func encryptionTouched(body map[string]any, cur settings.S) bool {
	if v, ok := body["encryption_enabled"]; ok {
		b, isBool := v.(bool)
		if !isBool || b != cur.Bool("encryption_enabled") {
			return true
		}
	}
	if v, ok := body["encryption_password"]; ok && v != nil {
		s, isStr := v.(string)
		if !isStr || s != cur.Str("encryption_password") {
			return true
		}
	}
	return false
}

// ---- small helpers ----

func sorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func itoa(n int) string { return strconv.Itoa(n) }

func cutStr(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func notifyChannels(st settings.S) []string { return notify.Channels(st) }
